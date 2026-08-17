// dokoker wraps docker compose and records which images each compose
// project uses, so that unreferenced (orphan) images can be detected.
package main

import (
	"errors"
	"fmt"
	"os"
)

// version is overridden at release build time via -ldflags -X.
var version = "dev"

const usage = `dokoker - docker compose wrapper with image reference tracking

Usage:
  dokoker compose [ARGS...]   Run 'docker compose ARGS...' and record image
                              references after up, create, start, restart,
                              run, build, and pull: container inspect gives
                              the image IDs actually used (replaced per
                              service), and 'compose config --images' with
                              every profile enabled gives the image names
                              the project uses, including profile-only and
                              not-yet-started services.
  dokoker build [ARGS...]     Run 'docker build ARGS...' (or 'docker buildx
  dokoker buildx [ARGS...]    ARGS...') and record each -t/--tag with the
                              image ID it produced. The record protects
                              exactly that image, and only while the tag
                              still points at it: rebuilding or removing
                              the tag lets the old image become an orphan.
  dokoker tui                 Interactive browser: every image with its
                              reference evidence (which project/config/
                              container/pin references it, last seen when),
                              with multi-select deletion and pinning.
  dokoker images [--json]     Same view as the TUI, non-interactively: every
                              image with its reference evidence.
  dokoker refs [--json]       Show recorded project -> image references
                              for the current docker context.
  dokoker orphans [-q|--json] [--min-age DUR] [--exit-code]
                              List images on the daemon that no recorded
                              project references (by ID or name), no
                              container uses, and no pin protects.
                              -q prints only image IDs; --min-age 24h
                              skips recently created images; --exit-code
                              exits 3 when orphans were found.
  dokoker prune [-f] [--json] [--min-age DUR]
                              Remove orphan images (asks unless -f; -f is
                              required when stdin is not a terminal).
  dokoker pin IMAGE...        Protect images that references can't observe
                              (e.g. build-only base images).
  dokoker unpin IMAGE...      Remove pins.
  dokoker forget PROJECT      Drop recorded references for PROJECT.
  dokoker skill [--install]   Print an agent skill (SKILL.md) describing
                              these commands; --install writes it to
                              .claude/skills/dokoker/SKILL.md.
  dokoker version             Show version.
  dokoker help                Show this help.

Exit codes:
  0 success   1 error   2 usage error   3 orphans found (--exit-code only)

Data is stored in $DOKOKER_DATA_DIR, or $XDG_DATA_HOME/dokoker,
or ~/.local/share/dokoker (records.json).
`

// exitError makes a command exit with a specific status code. An empty msg
// exits silently, which is what --exit-code style signalling needs.
type exitError struct {
	code int
	msg  string
}

func (e *exitError) Error() string { return e.msg }

// usageErrorf reports a bad invocation (exit 2), keeping it distinguishable
// from a runtime failure (exit 1) for scripts and agents.
func usageErrorf(format string, args ...any) error {
	return &exitError{code: 2, msg: fmt.Sprintf(format, args...)}
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "compose":
		// runCompose exits with the docker compose exit code itself.
		runCompose(os.Args[2:])
	case "build", "buildx":
		// runBuild exits with the docker exit code itself.
		runBuild(os.Args[1:])
	case "tui":
		err = cmdTUI(os.Args[2:])
	case "images":
		err = cmdImages(os.Args[2:])
	case "refs":
		err = cmdRefs(os.Args[2:])
	case "orphans":
		err = cmdOrphans(os.Args[2:])
	case "prune":
		err = cmdPrune(os.Args[2:])
	case "pin":
		err = cmdPin(os.Args[2:])
	case "unpin":
		err = cmdUnpin(os.Args[2:])
	case "forget":
		err = cmdForget(os.Args[2:])
	case "skill":
		err = cmdSkill(os.Args[2:])
	case "version", "-v", "--version":
		fmt.Println("dokoker " + version)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "dokoker: unknown command %q\n\n%s", os.Args[1], usage)
		os.Exit(2)
	}
	if err != nil {
		var ee *exitError
		if errors.As(err, &ee) {
			if ee.msg != "" {
				fmt.Fprintf(os.Stderr, "dokoker: %v\n", ee)
			}
			os.Exit(ee.code)
		}
		fmt.Fprintf(os.Stderr, "dokoker: %v\n", err)
		os.Exit(1)
	}
}
