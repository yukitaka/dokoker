package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// composeValueFlags are docker compose global flags that take a value
// as a separate argument (i.e. "-f file" as opposed to "-f=file").
var composeValueFlags = map[string]bool{
	"-f": true, "--file": true,
	"-p": true, "--project-name": true,
	"--profile":           true,
	"--env-file":          true,
	"--project-directory": true,
	"--progress":          true,
	"--ansi":              true,
	"--parallel":          true,
}

// recordingSubcommands are compose subcommands after which the project's
// image references may have changed and should be re-recorded.
var recordingSubcommands = map[string]bool{
	"up": true, "create": true, "start": true, "restart": true, "run": true,
	"build": true, "pull": true,
}

// splitComposeArgs finds the compose subcommand, returning the global
// flags before it and the subcommand itself ("" if none found).
func splitComposeArgs(args []string) (globalFlags []string, subcommand string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			if composeValueFlags[a] && i+1 < len(args) {
				i++ // skip the flag's value
			}
			continue
		}
		return args[:i], a
	}
	return args, ""
}

// runCompose executes `docker compose args...` with inherited stdio,
// then records the project's images on success. It exits the process
// with docker compose's exit code.
func runCompose(args []string) {
	cmd := exec.Command("docker", append([]string{"compose"}, args...)...)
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
		globalFlags, sub := splitComposeArgs(args)
		if recordingSubcommands[sub] {
			if err := recordProject(globalFlags); err != nil {
				// Recording must never break the wrapped command.
				fmt.Fprintf(os.Stderr, "dokoker: warning: failed to record images: %v\n", err)
			}
		}
	}
	os.Exit(code)
}

// recordProject records the project's image references two ways and
// cross-references them in the store:
//   - inspect of the project's containers -> image IDs actually in use,
//     replacing records per service
//   - `compose config --images` with every profile enabled -> image names
//     the compose model resolves to, including profile-only and build-only
//     services that have no container yet
//
// Both run right after the user's command, in the same environment, so
// variable interpolation resolves exactly as it did for the command.
func recordProject(globalFlags []string) error {
	ctx, err := currentContext()
	if err != nil {
		return err
	}
	store, err := loadStore()
	if err != nil {
		return err
	}

	// Inspect-based recording.
	psArgs := append([]string{"compose"}, globalFlags...)
	psArgs = append(psArgs, "ps", "-aq")
	out, err := dockerOut(psArgs...)
	if err != nil {
		return err
	}
	var infos []containerInfo
	if ids := strings.Fields(string(out)); len(ids) > 0 {
		infos, err = inspectContainers(ids)
		if err != nil {
			return err
		}
	}
	touched := store.recordContainers(ctx, infos)

	// Compose-model sweep (all profiles), recorded under the observed
	// configuration (the compose file set this invocation used).
	project, images, sweepErr := sweepConfig(globalFlags)
	if sweepErr != nil {
		fmt.Fprintf(os.Stderr, "dokoker: warning: compose config sweep failed: %v\n", sweepErr)
	} else if project != "" {
		wd, _ := os.Getwd()
		store.setConfigImages(ctx, project, observedConfigFiles(globalFlags), images, wd)
		touched = addUnique(touched, project)
	}

	if len(touched) == 0 {
		return nil
	}
	if err := saveStore(store); err != nil {
		return err
	}
	for _, name := range touched {
		p := store.Contexts[ctx].Projects[name]
		names := map[string]bool{}
		for _, cfg := range p.Configs {
			for _, n := range cfg.Images {
				names[n] = true
			}
		}
		fmt.Fprintf(os.Stderr,
			"dokoker: recorded project %q: %d service(s), %d config(s) referencing %d image name(s) (context %q)\n",
			name, len(p.Services), len(p.Configs), len(names), ctx)
	}
	return nil
}

// observedConfigFiles determines which compose files this invocation
// used: -f flags, then COMPOSE_FILE, then the standard file names in
// the working directory. Container labels are deliberately not used —
// they reflect each container's creation-time configuration, not this
// invocation's.
func observedConfigFiles(globalFlags []string) []string {
	var files []string
	for i := 0; i < len(globalFlags); i++ {
		switch a := globalFlags[i]; {
		case (a == "-f" || a == "--file") && i+1 < len(globalFlags):
			i++
			files = append(files, absPath(globalFlags[i]))
		case strings.HasPrefix(a, "--file="):
			files = append(files, absPath(strings.TrimPrefix(a, "--file=")))
		case strings.HasPrefix(a, "-f="):
			files = append(files, absPath(strings.TrimPrefix(a, "-f=")))
		}
	}
	if len(files) > 0 {
		return files
	}
	if env := os.Getenv("COMPOSE_FILE"); env != "" {
		sep := os.Getenv("COMPOSE_PATH_SEPARATOR")
		if sep == "" {
			sep = string(os.PathListSeparator)
		}
		for _, f := range strings.Split(env, sep) {
			if f != "" {
				files = append(files, absPath(f))
			}
		}
		return files
	}
	// Mirror compose's default discovery: the first existing primary
	// file plus the first existing override file.
	for _, group := range [][]string{
		{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml"},
		{"compose.override.yaml", "compose.override.yml",
			"docker-compose.override.yaml", "docker-compose.override.yml"},
	} {
		for _, name := range group {
			if _, err := os.Stat(name); err == nil {
				files = append(files, absPath(name))
				break
			}
		}
	}
	if len(files) == 0 {
		wd, _ := os.Getwd()
		files = []string{filepath.Join(wd, "(unknown)")}
	}
	return files
}

func absPath(p string) string {
	if a, err := filepath.Abs(p); err == nil {
		return a
	}
	return p
}

// sweepConfig resolves the compose model with every profile enabled and
// returns the project name and the image names it uses.
func sweepConfig(globalFlags []string) (project string, images []string, err error) {
	// Enumerate all profiles defined in the compose file(s).
	profArgs := append([]string{"compose"}, globalFlags...)
	profArgs = append(profArgs, "config", "--profiles")
	flags := append([]string{}, globalFlags...)
	if out, err := dockerOut(profArgs...); err == nil {
		for _, p := range strings.Fields(string(out)) {
			flags = append(flags, "--profile", p)
		}
	}
	// else: proceed with the user's flags only.

	nameArgs := append([]string{"compose"}, flags...)
	nameArgs = append(nameArgs, "config", "--format", "json")
	out, err := dockerOut(nameArgs...)
	if err != nil {
		return "", nil, err
	}
	var model struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(out, &model); err != nil {
		return "", nil, fmt.Errorf("parsing compose config output: %v", err)
	}

	imgArgs := append([]string{"compose"}, flags...)
	imgArgs = append(imgArgs, "config", "--images")
	out, err = dockerOut(imgArgs...)
	if err != nil {
		return "", nil, err
	}
	for _, line := range strings.Fields(string(out)) {
		images = addUnique(images, line)
	}
	return model.Name, images, nil
}
