package main

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The skill is what an agent reads instead of the README, so the frontmatter
// (which decides whether the skill is loaded at all) must be intact and the
// commands it names must actually exist.
func TestSkillDoc(t *testing.T) {
	if !strings.HasPrefix(skillDoc, "---\nname: dokoker\ndescription: ") {
		t.Fatalf("skill frontmatter malformed:\n%.120s", skillDoc)
	}
	if _, rest, ok := strings.Cut(skillDoc[4:], "\n---\n"); !ok || strings.TrimSpace(rest) == "" {
		t.Fatal("skill frontmatter not closed, or body empty")
	}
	for _, want := range []string{
		"dokoker images --json",
		"dokoker orphans --json",
		"dokoker refs --json",
		"dokoker prune -f --json",
		"schema_version",
	} {
		if !strings.Contains(skillDoc, want) {
			t.Errorf("skill does not mention %q", want)
		}
	}
	// The exit codes documented in the skill must match the real ones. The
	// patterns tolerate a Markdown formatter padding the table columns.
	for _, want := range []string{
		`(?m)^\|\s*2\s*\|\s*usage error`,
		`(?m)^\|\s*3\s*\|\s*` + "`orphans --exit-code`",
	} {
		if !regexp.MustCompile(want).MatchString(skillDoc) {
			t.Errorf("skill exit-code table missing a row matching %s", want)
		}
	}
}

func TestSkillInstall(t *testing.T) {
	dir := t.TempDir()
	if err := cmdSkill([]string{"--install", "--dir", dir}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, skillInstallPath)
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("skill not written: %v", err)
	}
	if string(got) != skillDoc {
		t.Error("installed skill differs from the embedded one")
	}

	// An existing skill is not clobbered without --force.
	err = cmdSkill([]string{"--install", "--dir", dir})
	var ee *exitError
	if !errors.As(err, &ee) || ee.code != 2 {
		t.Fatalf("overwrite err = %v, want usage error (exit 2)", err)
	}
	if err := cmdSkill([]string{"--install", "--dir", dir, "--force"}); err != nil {
		t.Fatalf("--force: %v", err)
	}
}
