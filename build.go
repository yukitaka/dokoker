package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// buildxValueFlags are docker buildx global flags that take a value as a
// separate argument and may appear before the subcommand.
var buildxValueFlags = map[string]bool{
	"--builder": true,
}

// buildxSubcommand returns the buildx subcommand ("" if none found).
func buildxSubcommand(args []string) string {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			if buildxValueFlags[a] && i+1 < len(args) {
				i++ // skip the flag's value
			}
			continue
		}
		return a
	}
	return ""
}

// extractBuildTags returns the values of every -t/--tag flag.
func extractBuildTags(args []string) []string {
	var tags []string
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case (a == "-t" || a == "--tag") && i+1 < len(args):
			i++
			tags = append(tags, args[i])
		case strings.HasPrefix(a, "--tag="):
			tags = append(tags, strings.TrimPrefix(a, "--tag="))
		case strings.HasPrefix(a, "-t="):
			tags = append(tags, strings.TrimPrefix(a, "-t="))
		}
	}
	return tags
}

// buildTagsOf returns the -t/--tag values when args is a build invocation
// (`build ...` or `buildx build ...`), nil otherwise.
func buildTagsOf(args []string) []string {
	switch args[0] {
	case "build":
		return extractBuildTags(args[1:])
	case "buildx":
		if buildxSubcommand(args[1:]) != "build" {
			return nil
		}
		return extractBuildTags(args[1:])
	}
	return nil
}

// runBuild executes `docker args...` (args[0] is "build" or "buildx") with
// inherited stdio, then records the built tags on success. It exits the
// process with docker's exit code.
func runBuild(args []string) {
	cmd := exec.Command("docker", args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		code = 1
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			fmt.Fprintf(os.Stderr, "dokoker: %v\n", err)
		}
	}

	if code == 0 {
		if tags := buildTagsOf(args); len(tags) > 0 {
			if err := recordBuild(tags); err != nil {
				// Recording must never break the wrapped command.
				fmt.Fprintf(os.Stderr, "dokoker: warning: failed to record build: %v\n", err)
			}
		}
	}
	os.Exit(code)
}

// recordBuild resolves each built tag to its image ID and records it,
// replacing any previous build of the same tag. A tag that does not
// resolve locally (e.g. buildx --push without --load) is skipped.
func recordBuild(tags []string) error {
	ctx, err := currentContext()
	if err != nil {
		return err
	}
	store, err := loadStore()
	if err != nil {
		return err
	}
	c := store.context(ctx)
	if c.Builds == nil {
		c.Builds = map[string]*BuildRec{}
	}
	now := time.Now().UTC().Truncate(time.Second)
	recorded := 0
	for _, tag := range tags {
		out, err := dockerOut("image", "inspect", "--format", "{{.Id}}", tag)
		if err != nil {
			fmt.Fprintf(os.Stderr,
				"dokoker: warning: built tag %q not present locally; not recorded\n", tag)
			continue
		}
		c.Builds[normalizeRef(tag)] = &BuildRec{
			ImageID:  strings.TrimSpace(string(out)),
			LastSeen: now,
		}
		recorded++
	}
	if recorded == 0 {
		return nil
	}
	if err := saveStore(store); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "dokoker: recorded %d built tag(s) (context %q)\n", recorded, ctx)
	return nil
}
