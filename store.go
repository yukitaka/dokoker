package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

const storeVersion = 3

type Store struct {
	Version  int                    `json:"version"`
	Contexts map[string]*ContextRec `json:"contexts"`
}

type ContextRec struct {
	Projects map[string]*ProjectRec `json:"projects"`
	// Builds records tags built via `dokoker build`/`dokoker buildx`,
	// keyed by normalized tag: the image ID that build produced. A
	// rebuild of the same tag replaces the entry, so the superseded
	// image ID loses its evidence.
	Builds map[string]*BuildRec `json:"builds,omitempty"`
	// Pins are image names (or sha256: IDs) the user explicitly protects,
	// e.g. build-only base images. Value is when the pin was added.
	Pins map[string]time.Time `json:"pins,omitempty"`
}

type BuildRec struct {
	ImageID  string    `json:"image_id"` // full sha256 image ID
	LastSeen time.Time `json:"last_seen"`
}

type ProjectRec struct {
	WorkingDir string    `json:"working_dir,omitempty"`
	FirstSeen  time.Time `json:"first_seen"`
	LastSeen   time.Time `json:"last_seen"`
	// Services records what each service actually ran (from container
	// inspect). A recording run replaces only the services it observed,
	// so profile-only services recorded earlier are preserved.
	Services map[string]*ServiceRec `json:"services"`
	// Configs records each observed configuration — a distinct set of
	// compose files the project was invoked with — and the image names
	// its model resolves to with every profile enabled. A sweep replaces
	// only the configuration it observed; the project's declared
	// references are the union across all observed configurations.
	Configs map[string]*ConfigRec `json:"configs,omitempty"`
}

type ConfigRec struct {
	Files     []string  `json:"files"`
	Images    []string  `json:"images"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
}

// configKey identifies an observed configuration by its compose file set.
func configKey(files []string) string {
	sorted := append([]string{}, files...)
	sort.Strings(sorted)
	return strings.Join(sorted, "\n")
}

type ServiceRec struct {
	ImageID  string    `json:"image_id"` // full sha256 image ID
	Names    []string  `json:"names,omitempty"`
	LastSeen time.Time `json:"last_seen"`
}

// dataDir resolves the storage directory: $DOKOKER_DATA_DIR >
// $XDG_DATA_HOME/dokoker > the platform's user data directory.
func dataDir() (string, error) {
	if d := os.Getenv("DOKOKER_DATA_DIR"); d != "" {
		return d, nil
	}
	if x := os.Getenv("XDG_DATA_HOME"); x != "" {
		return filepath.Join(x, "dokoker"), nil
	}
	switch runtime.GOOS {
	case "windows":
		if d := os.Getenv("LOCALAPPDATA"); d != "" {
			return filepath.Join(d, "dokoker"), nil
		}
	case "darwin":
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, "Library", "Application Support", "dokoker"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "dokoker"), nil
}

func storePath() (string, error) {
	dir, err := dataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "records.json"), nil
}

func newStore() *Store {
	return &Store{Version: storeVersion, Contexts: map[string]*ContextRec{}}
}

func loadStore() (*Store, error) {
	path, err := storePath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return newStore(), nil
	}
	if err != nil {
		return nil, err
	}
	var s Store
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("parsing %s: %v", path, err)
	}
	if s.Version != storeVersion {
		fmt.Fprintf(os.Stderr,
			"dokoker: warning: %s has incompatible format version %d; starting fresh\n",
			path, s.Version)
		return newStore(), nil
	}
	if s.Contexts == nil {
		s.Contexts = map[string]*ContextRec{}
	}
	return &s, nil
}

// saveStore writes the store atomically (tmp file + rename).
func saveStore(s *Store) error {
	path, err := storePath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (s *Store) context(name string) *ContextRec {
	c := s.Contexts[name]
	if c == nil {
		c = &ContextRec{}
		s.Contexts[name] = c
	}
	if c.Projects == nil {
		c.Projects = map[string]*ProjectRec{}
	}
	return c
}

func (c *ContextRec) project(name string, now time.Time) *ProjectRec {
	p := c.Projects[name]
	if p == nil {
		p = &ProjectRec{FirstSeen: now}
		c.Projects[name] = p
	}
	if p.Services == nil {
		p.Services = map[string]*ServiceRec{}
	}
	return p
}

// recordContainers merges container inspect results into the store under
// the given context. Within each project, only the services observed in
// this batch are replaced; services from other profiles keep their records.
func (s *Store) recordContainers(ctx string, infos []containerInfo) (touched []string) {
	now := time.Now().UTC().Truncate(time.Second)
	// Group the batch first: project -> service -> record.
	batch := map[string]map[string]*ServiceRec{}
	meta := map[string]containerInfo{}
	for _, info := range infos {
		project := info.Config.Labels[labelProject]
		service := info.Config.Labels[labelService]
		if project == "" || service == "" {
			continue // not a compose-managed container
		}
		if batch[project] == nil {
			batch[project] = map[string]*ServiceRec{}
			meta[project] = info
		}
		rec := batch[project][service]
		if rec == nil || rec.ImageID != info.Image {
			rec = &ServiceRec{ImageID: info.Image, LastSeen: now}
			batch[project][service] = rec
		}
		rec.Names = addUnique(rec.Names, info.Config.Image)
	}

	c := s.context(ctx)
	for project, services := range batch {
		p := c.project(project, now)
		p.LastSeen = now
		if wd := meta[project].Config.Labels[labelWorkingDir]; wd != "" {
			p.WorkingDir = wd
		}
		for service, rec := range services {
			p.Services[service] = rec
		}
		touched = append(touched, project)
	}
	sort.Strings(touched)
	return touched
}

// setConfigImages records one observed configuration (a compose file set)
// and the image names its model resolves to with all profiles enabled.
// Only that configuration is replaced; others keep their records.
func (s *Store) setConfigImages(ctx, project string, files, images []string, workingDir string) {
	now := time.Now().UTC().Truncate(time.Second)
	p := s.context(ctx).project(project, now)
	p.LastSeen = now
	if p.WorkingDir == "" {
		p.WorkingDir = workingDir
	}
	if p.Configs == nil {
		p.Configs = map[string]*ConfigRec{}
	}
	key := configKey(files)
	rec := p.Configs[key]
	if rec == nil {
		rec = &ConfigRec{FirstSeen: now}
		p.Configs[key] = rec
	}
	sort.Strings(files)
	sort.Strings(images)
	rec.Files = files
	rec.Images = images
	rec.LastSeen = now
}

// referencedImageIDs returns every image ID referenced by any recorded
// service in the given context, plus pinned sha256: entries.
func (s *Store) referencedImageIDs(ctx string) map[string]bool {
	refs := map[string]bool{}
	c := s.Contexts[ctx]
	if c == nil {
		return refs
	}
	for _, p := range c.Projects {
		for _, svc := range p.Services {
			refs[svc.ImageID] = true
		}
	}
	for pin := range c.Pins {
		if strings.HasPrefix(pin, "sha256:") {
			refs[pin] = true
		}
	}
	return refs
}

// referencedNames returns every normalized image name referenced by
// recorded services, config sweeps, or pins in the given context.
func (s *Store) referencedNames(ctx string) map[string]bool {
	refs := map[string]bool{}
	c := s.Contexts[ctx]
	if c == nil {
		return refs
	}
	for _, p := range c.Projects {
		for _, svc := range p.Services {
			for _, n := range svc.Names {
				refs[normalizeRef(n)] = true
			}
		}
		for _, cfg := range p.Configs {
			for _, n := range cfg.Images {
				refs[normalizeRef(n)] = true
			}
		}
	}
	for pin := range c.Pins {
		if !strings.HasPrefix(pin, "sha256:") {
			refs[normalizeRef(pin)] = true
		}
	}
	return refs
}

// normalizeRef canonicalizes an image reference for name comparison:
// default-registry prefixes are stripped and a missing tag becomes
// ":latest". Digest references are left as-is apart from the prefix.
func normalizeRef(ref string) string {
	for _, p := range []string{
		"docker.io/library/", "docker.io/",
		"index.docker.io/library/", "index.docker.io/",
	} {
		if strings.HasPrefix(ref, p) {
			ref = strings.TrimPrefix(ref, p)
			break
		}
	}
	if strings.Contains(ref, "@") {
		return ref
	}
	// The tag separator is a ':' after the last '/'; a ':' before that
	// belongs to a registry host:port.
	if !strings.Contains(ref[strings.LastIndex(ref, "/")+1:], ":") {
		ref += ":latest"
	}
	return ref
}

func addUnique(list []string, v string) []string {
	if v == "" {
		return list
	}
	for _, e := range list {
		if e == v {
			return list
		}
	}
	return append(list, v)
}
