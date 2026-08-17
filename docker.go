package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
)

// dockerOut runs a docker command and returns its stdout.
func dockerOut(args ...string) ([]byte, error) {
	cmd := exec.Command("docker", args...)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("docker %s: %v: %s",
			strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return out.Bytes(), nil
}

// currentContext returns the active docker context name.
func currentContext() (string, error) {
	out, err := dockerOut("context", "show")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// containerInfo is the subset of `docker inspect` output dokoker needs.
type containerInfo struct {
	ID     string `json:"Id"`
	Name   string `json:"Name"`  // "/name"
	Image  string `json:"Image"` // full sha256 image ID
	Config struct {
		Image  string            `json:"Image"` // image name as referenced
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
}

const (
	labelProject     = "com.docker.compose.project"
	labelService     = "com.docker.compose.service"
	labelConfigFiles = "com.docker.compose.project.config_files"
	labelWorkingDir  = "com.docker.compose.project.working_dir"
)

// inspectContainers inspects the given container IDs.
func inspectContainers(ids []string) ([]containerInfo, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	out, err := dockerOut(append([]string{"inspect"}, ids...)...)
	if err != nil {
		return nil, err
	}
	var infos []containerInfo
	if err := json.Unmarshal(out, &infos); err != nil {
		return nil, fmt.Errorf("parsing docker inspect output: %v", err)
	}
	return infos, nil
}

// daemonImage is one line of `docker image ls --format json`.
type daemonImage struct {
	ID         string `json:"ID"` // full sha256 with --no-trunc
	Repository string `json:"Repository"`
	Tag        string `json:"Tag"`
	Size       string `json:"Size"`
	CreatedAt  string `json:"CreatedAt"`
}

// tagged reports whether the image carries a usable repository:tag. With the
// containerd image store an image can keep its repository but lose its tag
// ("repo:<none>"), and that name cannot be passed to `docker rmi`.
func (im daemonImage) tagged() bool {
	return im.Repository != "<none>" && im.Tag != "<none>"
}

func (im daemonImage) ref() string {
	if im.Repository == "<none>" {
		return "<dangling>"
	}
	return im.Repository + ":" + im.Tag
}

// listDaemonImages returns all top-level images on the daemon. Untagged
// (dangling) images are listed explicitly and merged in, because with the
// containerd image store a plain `image ls` hides them.
func listDaemonImages() ([]daemonImage, error) {
	images, err := imageLs()
	if err != nil {
		return nil, err
	}
	dangling, err := imageLs("-f", "dangling=true")
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, im := range images {
		seen[im.ID+" "+im.Repository+":"+im.Tag] = true
	}
	for _, im := range dangling {
		if !seen[im.ID+" "+im.Repository+":"+im.Tag] {
			images = append(images, im)
		}
	}
	return images, nil
}

func imageLs(extra ...string) ([]daemonImage, error) {
	args := append([]string{"image", "ls", "--no-trunc", "--format", "{{json .}}"}, extra...)
	out, err := dockerOut(args...)
	if err != nil {
		return nil, err
	}
	var images []daemonImage
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		var im daemonImage
		if err := json.Unmarshal([]byte(line), &im); err != nil {
			return nil, fmt.Errorf("parsing docker image ls output: %v", err)
		}
		images = append(images, im)
	}
	return images, nil
}

// containersByImage returns, for every container (running or stopped),
// its name grouped under the image ID it uses.
func containersByImage() (map[string][]string, error) {
	out, err := dockerOut("ps", "-aq", "--no-trunc")
	if err != nil {
		return nil, err
	}
	ids := strings.Fields(string(out))
	used := map[string][]string{}
	if len(ids) == 0 {
		return used, nil
	}
	infos, err := inspectContainers(ids)
	if err != nil {
		return nil, err
	}
	for _, c := range infos {
		used[c.Image] = append(used[c.Image], strings.TrimPrefix(c.Name, "/"))
	}
	return used, nil
}

func shortID(id string) string {
	id = strings.TrimPrefix(id, "sha256:")
	if len(id) > 12 {
		id = id[:12]
	}
	return id
}
