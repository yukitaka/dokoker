package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/mattn/go-isatty"
)

// dockerCreatedAtLayout matches `docker image ls` CreatedAt output,
// e.g. "2026-08-17 23:26:41 +0900 JST".
const dockerCreatedAtLayout = "2006-01-02 15:04:05 -0700 MST"

// findOrphans returns daemon images with no reference evidence at all
// (no recorded project by ID or name, no container, no pin) that are
// older than minAge.
func findOrphans(minAge time.Duration) (orphans []*imageStatus, ctx string, err error) {
	ctx, err = currentContext()
	if err != nil {
		return nil, "", err
	}
	store, err := loadStore()
	if err != nil {
		return nil, "", err
	}
	statuses, err := analyzeImages(store, ctx)
	if err != nil {
		return nil, "", err
	}
	for _, st := range statuses {
		if !st.Orphan() {
			continue
		}
		// Unparseable timestamps are treated as old (still listed).
		if minAge > 0 && !st.Created.IsZero() && time.Since(st.Created) < minAge {
			continue
		}
		orphans = append(orphans, st)
	}
	sort.Slice(orphans, func(i, j int) bool {
		return orphans[i].Image.ref() < orphans[j].Image.ref()
	})
	return orphans, ctx, nil
}

// orphanFlags are the flags shared by orphans and prune.
type orphanFlags struct {
	quiet    bool
	force    bool
	jsonOut  bool
	exitCode bool
	minAge   time.Duration
}

func parseOrphanFlags(cmd string, args []string) (f orphanFlags, err error) {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; a {
		case "-q", "--quiet":
			f.quiet = true
		case "-f", "--force":
			f.force = true
		case "--json":
			f.jsonOut = true
		case "--exit-code":
			f.exitCode = true
		case "--min-age":
			if i+1 >= len(args) {
				return f, usageErrorf("%s: --min-age needs a duration (e.g. 24h)", cmd)
			}
			i++
			f.minAge, err = time.ParseDuration(args[i])
			if err != nil {
				return f, usageErrorf("%s: invalid --min-age %q: %v", cmd, args[i], err)
			}
		default:
			return f, usageErrorf("%s: unknown flag %q", cmd, a)
		}
	}
	if f.quiet && f.jsonOut {
		return f, usageErrorf("%s: -q and --json are mutually exclusive", cmd)
	}
	return f, nil
}

// stdinIsTTY reports whether a human could answer a prompt. A plain
// ModeCharDevice check is not enough: /dev/null is a character device too.
func stdinIsTTY() bool {
	fd := os.Stdin.Fd()
	return isatty.IsTerminal(fd) || isatty.IsCygwinTerminal(fd)
}

func cmdOrphans(args []string) error {
	f, err := parseOrphanFlags("orphans", args)
	if err != nil {
		return err
	}
	orphans, ctx, err := findOrphans(f.minAge)
	if err != nil {
		return err
	}
	// found signals "orphans exist" via exit code 3, so that a caller can
	// branch on it without parsing output (errors stay 1, usage stays 2).
	found := func() error {
		if f.exitCode && len(orphans) > 0 {
			return &exitError{code: 3}
		}
		return nil
	}

	if f.jsonOut {
		out := jsonOrphansOut{
			SchemaVersion: jsonSchemaVersion,
			Context:       ctx,
			Orphans:       toJSONImages(orphans),
		}
		if f.minAge > 0 {
			out.MinAge = f.minAge.String()
		}
		if err := printJSON(out); err != nil {
			return err
		}
		return found()
	}
	if f.quiet {
		for _, st := range orphans {
			fmt.Println(st.Image.ID)
		}
		return found()
	}
	if len(orphans) == 0 {
		fmt.Printf("No orphan images in context %q.\n", ctx)
		return nil
	}
	fmt.Printf("Orphan images in context %q (not referenced by any recorded project, not used by any container):\n\n", ctx)
	w := tabwriter.NewWriter(os.Stdout, 2, 4, 2, ' ', 0)
	fmt.Fprintln(w, "IMAGE ID\tREPOSITORY:TAG\tSIZE")
	for _, st := range orphans {
		fmt.Fprintf(w, "%s\t%s\t%s\n", shortID(st.Image.ID), st.Image.ref(), st.Image.Size)
	}
	w.Flush()
	fmt.Printf("\n%d image(s). Remove them with: dokoker prune  (protect one with: dokoker pin NAME)\n", len(orphans))
	return found()
}

func cmdPrune(args []string) error {
	f, err := parseOrphanFlags("prune", args)
	if err != nil {
		return err
	}
	if f.jsonOut && !f.force {
		return usageErrorf("prune: --json requires -f (the confirmation prompt would break the JSON output)")
	}
	orphans, ctx, err := findOrphans(f.minAge)
	if err != nil {
		return err
	}
	if len(orphans) == 0 {
		if f.jsonOut {
			return printJSON(jsonPruneOut{
				SchemaVersion: jsonSchemaVersion,
				Context:       ctx,
				Removed:       []jsonRemoved{},
				Failed:        []jsonRemoved{},
			})
		}
		fmt.Printf("No orphan images in context %q.\n", ctx)
		return nil
	}
	if !f.force {
		for _, st := range orphans {
			fmt.Printf("  %s  %s  %s\n", shortID(st.Image.ID), st.Image.ref(), st.Image.Size)
		}
		// Without a terminal the prompt could never be answered, and a
		// silent "Aborted." reads as success to a caller. Say so instead.
		if !stdinIsTTY() {
			return &exitError{code: 2,
				msg: "prune: stdin is not a terminal; pass -f to remove without confirmation"}
		}
		fmt.Printf("Remove these %d image(s)? [y/N] ", len(orphans))
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if answer := strings.ToLower(strings.TrimSpace(line)); answer != "y" && answer != "yes" {
			fmt.Println("Aborted.")
			return nil
		}
	}

	out := jsonPruneOut{
		SchemaVersion: jsonSchemaVersion,
		Context:       ctx,
		Removed:       []jsonRemoved{},
		Failed:        []jsonRemoved{},
	}
	for _, st := range orphans {
		// Remove by repo:tag when tagged (unties the tag even if layers
		// are shared); dangling images are removed by ID.
		target := rmiTarget(st.Image)
		rec := jsonRemoved{ID: st.Image.ID, Ref: st.Image.ref(), Target: target}
		// Output is captured rather than streamed so that --json owns stdout.
		raw, err := exec.Command("docker", "rmi", target).CombinedOutput()
		rec.Output = strings.TrimSpace(string(raw))
		if err != nil {
			rec.Error = err.Error()
			out.Failed = append(out.Failed, rec)
		} else {
			out.Removed = append(out.Removed, rec)
		}
	}
	if f.jsonOut {
		if err := printJSON(out); err != nil {
			return err
		}
		// The payload is on stdout either way; a failure still has to show
		// up in the exit code.
		if len(out.Failed) > 0 {
			return fmt.Errorf("failed to remove %d image(s)", len(out.Failed))
		}
		return nil
	}
	for _, rec := range out.Removed {
		if rec.Output != "" {
			fmt.Println(rec.Output)
		}
	}
	for _, rec := range out.Failed {
		fmt.Fprintf(os.Stderr, "dokoker: rmi %s: %s\n", rec.Target, firstLine(rec.Output))
	}
	if len(out.Failed) > 0 {
		return fmt.Errorf("failed to remove %d image(s)", len(out.Failed))
	}
	return nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func cmdRefs(args []string) error {
	var jsonOut bool
	for _, a := range args {
		switch a {
		case "--json":
			jsonOut = true
		default:
			return usageErrorf("refs: unexpected argument %q", a)
		}
	}
	ctx, err := currentContext()
	if err != nil {
		return err
	}
	store, err := loadStore()
	if err != nil {
		return err
	}
	c := store.Contexts[ctx]
	if jsonOut {
		return printJSON(toJSONRefs(c, ctx))
	}
	if c == nil || (len(c.Projects) == 0 && len(c.Builds) == 0 && len(c.Pins) == 0) {
		fmt.Printf("No recorded projects for context %q. Run e.g. 'dokoker compose up -d' first.\n", ctx)
		return nil
	}
	fmt.Printf("Recorded references for context %q:\n", ctx)
	for _, name := range sortedKeys(c.Projects) {
		p := c.Projects[name]
		fmt.Printf("\n%s  (last seen %s)\n", name, p.LastSeen.Local().Format("2006-01-02 15:04"))
		if p.WorkingDir != "" {
			fmt.Printf("  dir: %s\n", p.WorkingDir)
		}
		for _, svc := range sortedKeys(p.Services) {
			rec := p.Services[svc]
			fmt.Printf("  %-20s %s  %s  (last seen %s)\n",
				svc, shortID(rec.ImageID), strings.Join(rec.Names, ", "),
				rec.LastSeen.Local().Format("2006-01-02"))
		}
		for _, k := range sortedKeys(p.Configs) {
			cfg := p.Configs[k]
			fmt.Printf("  config [%s]  (last seen %s)\n",
				configLabel(cfg.Files), cfg.LastSeen.Local().Format("2006-01-02"))
			fmt.Printf("    images: %s\n", strings.Join(cfg.Images, ", "))
		}
	}
	if len(c.Builds) > 0 {
		fmt.Printf("\nbuilds:\n")
		for _, tag := range sortedKeys(c.Builds) {
			b := c.Builds[tag]
			fmt.Printf("  %-40s %s  (last seen %s)\n",
				tag, shortID(b.ImageID), b.LastSeen.Local().Format("2006-01-02"))
		}
	}
	if len(c.Pins) > 0 {
		fmt.Printf("\npinned: %s\n", strings.Join(sortedKeys(c.Pins), ", "))
	}
	return nil
}

func cmdForget(args []string) error {
	if len(args) != 1 {
		return usageErrorf("usage: dokoker forget PROJECT")
	}
	project := args[0]
	ctx, err := currentContext()
	if err != nil {
		return err
	}
	store, err := loadStore()
	if err != nil {
		return err
	}
	c := store.Contexts[ctx]
	if c == nil || c.Projects[project] == nil {
		return fmt.Errorf("no recorded project %q in context %q", project, ctx)
	}
	delete(c.Projects, project)
	if err := saveStore(store); err != nil {
		return err
	}
	fmt.Printf("Forgot project %q (context %q).\n", project, ctx)
	return nil
}

func cmdPin(args []string) error {
	if len(args) == 0 {
		return usageErrorf("usage: dokoker pin IMAGE...")
	}
	ctx, err := currentContext()
	if err != nil {
		return err
	}
	store, err := loadStore()
	if err != nil {
		return err
	}
	c := store.context(ctx)
	if c.Pins == nil {
		c.Pins = map[string]time.Time{}
	}
	now := time.Now().UTC().Truncate(time.Second)
	for _, img := range args {
		c.Pins[img] = now
	}
	if err := saveStore(store); err != nil {
		return err
	}
	fmt.Printf("Pinned in context %q: %s\n", ctx, strings.Join(args, ", "))
	return nil
}

func cmdUnpin(args []string) error {
	if len(args) == 0 {
		return usageErrorf("usage: dokoker unpin IMAGE...")
	}
	ctx, err := currentContext()
	if err != nil {
		return err
	}
	store, err := loadStore()
	if err != nil {
		return err
	}
	c := store.Contexts[ctx]
	for _, img := range args {
		if c == nil || c.Pins == nil {
			return fmt.Errorf("no pin %q in context %q", img, ctx)
		}
		if _, ok := c.Pins[img]; !ok {
			return fmt.Errorf("no pin %q in context %q", img, ctx)
		}
		delete(c.Pins, img)
	}
	if err := saveStore(store); err != nil {
		return err
	}
	fmt.Printf("Unpinned in context %q: %s\n", ctx, strings.Join(args, ", "))
	return nil
}
