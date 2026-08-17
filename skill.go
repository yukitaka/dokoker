package main

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
)

// skillDoc is the agent-facing description of dokoker's commands, JSON
// payloads and exit codes. It is written for Claude Code's skill format
// (frontmatter + Markdown), which other agent harnesses also read fine.
//
//go:embed skill_template.md
var skillDoc string

// skillInstallPath is where `dokoker skill --install` writes, relative to
// the target directory.
var skillInstallPath = filepath.Join(".claude", "skills", "dokoker", "SKILL.md")

func cmdSkill(args []string) error {
	var install, force bool
	dir := "."
	for i := 0; i < len(args); i++ {
		switch a := args[i]; a {
		case "--install":
			install = true
		case "--force":
			force = true
		case "--dir":
			if i+1 >= len(args) {
				return usageErrorf("skill: --dir needs a directory")
			}
			i++
			dir = args[i]
		default:
			return usageErrorf("skill: unknown flag %q", a)
		}
	}
	if !install {
		if force || dir != "." {
			return usageErrorf("skill: --force and --dir only apply with --install")
		}
		fmt.Print(skillDoc)
		return nil
	}

	path := filepath.Join(dir, skillInstallPath)
	if _, err := os.Stat(path); err == nil && !force {
		return usageErrorf("skill: %s already exists (pass --force to overwrite)", path)
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(skillDoc), 0o644); err != nil {
		return err
	}
	fmt.Printf("Wrote %s\n", path)
	return nil
}
