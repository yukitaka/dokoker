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
)

// dockerCreatedAtLayout matches `docker image ls` CreatedAt output,
// e.g. "2026-08-17 23:26:41 +0900 JST".
const dockerCreatedAtLayout = "2006-01-02 15:04:05 -0700 MST"

// findOrphans returns daemon images with no reference evidence at all
// (no recorded project by ID or name, no container, no pin) that are
// older than minAge.
func findOrphans(minAge time.Duration) (orphans []daemonImage, ctx string, err error) {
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
		orphans = append(orphans, st.Image)
	}
	sort.Slice(orphans, func(i, j int) bool { return orphans[i].ref() < orphans[j].ref() })
	return orphans, ctx, nil
}

// parseOrphanFlags handles the flags shared by orphans and prune.
func parseOrphanFlags(cmd string, args []string) (quiet, force bool, minAge time.Duration, err error) {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; a {
		case "-q", "--quiet":
			quiet = true
		case "-f", "--force":
			force = true
		case "--min-age":
			if i+1 >= len(args) {
				return false, false, 0, fmt.Errorf("%s: --min-age needs a duration (e.g. 24h)", cmd)
			}
			i++
			minAge, err = time.ParseDuration(args[i])
			if err != nil {
				return false, false, 0, fmt.Errorf("%s: invalid --min-age %q: %v", cmd, args[i], err)
			}
		default:
			return false, false, 0, fmt.Errorf("%s: unknown flag %q", cmd, a)
		}
	}
	return quiet, force, minAge, nil
}

func cmdOrphans(args []string) error {
	quiet, _, minAge, err := parseOrphanFlags("orphans", args)
	if err != nil {
		return err
	}
	orphans, ctx, err := findOrphans(minAge)
	if err != nil {
		return err
	}
	if quiet {
		for _, im := range orphans {
			fmt.Println(im.ID)
		}
		return nil
	}
	if len(orphans) == 0 {
		fmt.Printf("No orphan images in context %q.\n", ctx)
		return nil
	}
	fmt.Printf("Orphan images in context %q (not referenced by any recorded project, not used by any container):\n\n", ctx)
	w := tabwriter.NewWriter(os.Stdout, 2, 4, 2, ' ', 0)
	fmt.Fprintln(w, "IMAGE ID\tREPOSITORY:TAG\tSIZE")
	for _, im := range orphans {
		fmt.Fprintf(w, "%s\t%s\t%s\n", shortID(im.ID), im.ref(), im.Size)
	}
	w.Flush()
	fmt.Printf("\n%d image(s). Remove them with: dokoker prune  (protect one with: dokoker pin NAME)\n", len(orphans))
	return nil
}

func cmdPrune(args []string) error {
	_, force, minAge, err := parseOrphanFlags("prune", args)
	if err != nil {
		return err
	}
	orphans, ctx, err := findOrphans(minAge)
	if err != nil {
		return err
	}
	if len(orphans) == 0 {
		fmt.Printf("No orphan images in context %q.\n", ctx)
		return nil
	}
	for _, im := range orphans {
		fmt.Printf("  %s  %s  %s\n", shortID(im.ID), im.ref(), im.Size)
	}
	if !force {
		fmt.Printf("Remove these %d image(s)? [y/N] ", len(orphans))
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if answer := strings.ToLower(strings.TrimSpace(line)); answer != "y" && answer != "yes" {
			fmt.Println("Aborted.")
			return nil
		}
	}
	failed := 0
	for _, im := range orphans {
		// Remove by repo:tag when tagged (unties the tag even if layers
		// are shared); dangling images are removed by ID.
		target := im.ID
		if im.Repository != "<none>" {
			target = im.Repository + ":" + im.Tag
		}
		cmd := exec.Command("docker", "rmi", target)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("failed to remove %d image(s)", failed)
	}
	return nil
}

func cmdRefs(args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("refs: unexpected argument %q", args[0])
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
	if c == nil || (len(c.Projects) == 0 && len(c.Builds) == 0 && len(c.Pins) == 0) {
		fmt.Printf("No recorded projects for context %q. Run e.g. 'dokoker compose up -d' first.\n", ctx)
		return nil
	}
	projects := make([]string, 0, len(c.Projects))
	for name := range c.Projects {
		projects = append(projects, name)
	}
	sort.Strings(projects)
	fmt.Printf("Recorded references for context %q:\n", ctx)
	for _, name := range projects {
		p := c.Projects[name]
		fmt.Printf("\n%s  (last seen %s)\n", name, p.LastSeen.Local().Format("2006-01-02 15:04"))
		if p.WorkingDir != "" {
			fmt.Printf("  dir: %s\n", p.WorkingDir)
		}
		services := make([]string, 0, len(p.Services))
		for svc := range p.Services {
			services = append(services, svc)
		}
		sort.Strings(services)
		for _, svc := range services {
			rec := p.Services[svc]
			fmt.Printf("  %-20s %s  %s  (last seen %s)\n",
				svc, shortID(rec.ImageID), strings.Join(rec.Names, ", "),
				rec.LastSeen.Local().Format("2006-01-02"))
		}
		keys := make([]string, 0, len(p.Configs))
		for k := range p.Configs {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			cfg := p.Configs[k]
			fmt.Printf("  config [%s]  (last seen %s)\n",
				configLabel(cfg.Files), cfg.LastSeen.Local().Format("2006-01-02"))
			fmt.Printf("    images: %s\n", strings.Join(cfg.Images, ", "))
		}
	}
	if len(c.Builds) > 0 {
		tags := make([]string, 0, len(c.Builds))
		for tag := range c.Builds {
			tags = append(tags, tag)
		}
		sort.Strings(tags)
		fmt.Printf("\nbuilds:\n")
		for _, tag := range tags {
			b := c.Builds[tag]
			fmt.Printf("  %-40s %s  (last seen %s)\n",
				tag, shortID(b.ImageID), b.LastSeen.Local().Format("2006-01-02"))
		}
	}
	if len(c.Pins) > 0 {
		pins := make([]string, 0, len(c.Pins))
		for pin := range c.Pins {
			pins = append(pins, pin)
		}
		sort.Strings(pins)
		fmt.Printf("\npinned: %s\n", strings.Join(pins, ", "))
	}
	return nil
}

func cmdForget(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: dokoker forget PROJECT")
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
		return fmt.Errorf("usage: dokoker pin IMAGE...")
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
		return fmt.Errorf("usage: dokoker unpin IMAGE...")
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
