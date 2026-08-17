package main

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"time"
)

// jsonSchemaVersion identifies the shape of every --json payload. It is
// bumped only on incompatible changes; additive fields keep the version.
const jsonSchemaVersion = 1

// jsonEvidence is one reason an image is considered referenced.
type jsonEvidence struct {
	Kind     string `json:"kind"` // container | service | config | build | pin
	Detail   string `json:"detail"`
	LastSeen string `json:"last_seen,omitempty"` // RFC3339 UTC
}

// jsonImage is a daemon image with everything dokoker knows about it.
type jsonImage struct {
	ID             string         `json:"id"`
	ShortID        string         `json:"short_id"`
	Repository     string         `json:"repository,omitempty"` // absent when dangling
	Tag            string         `json:"tag,omitempty"`
	Ref            string         `json:"ref"`        // "repo:tag", or "<dangling>"
	RmiTarget      string         `json:"rmi_target"` // what `docker rmi` should be given
	Size           string         `json:"size"`
	Created        string         `json:"created,omitempty"`         // RFC3339 UTC
	LastReferenced string         `json:"last_referenced,omitempty"` // RFC3339 UTC
	Dangling       bool           `json:"dangling"`
	Orphan         bool           `json:"orphan"`
	InUse          bool           `json:"in_use"`
	Pinned         bool           `json:"pinned"`
	Evidence       []jsonEvidence `json:"evidence"`
}

type jsonImagesOut struct {
	SchemaVersion int         `json:"schema_version"`
	Context       string      `json:"context"`
	Images        []jsonImage `json:"images"`
}

type jsonOrphansOut struct {
	SchemaVersion int         `json:"schema_version"`
	Context       string      `json:"context"`
	MinAge        string      `json:"min_age,omitempty"`
	Orphans       []jsonImage `json:"orphans"`
}

type jsonPruneOut struct {
	SchemaVersion int           `json:"schema_version"`
	Context       string        `json:"context"`
	Removed       []jsonRemoved `json:"removed"`
	Failed        []jsonRemoved `json:"failed"`
}

type jsonRemoved struct {
	ID     string `json:"id"`
	Ref    string `json:"ref"`
	Target string `json:"target"` // what was passed to `docker rmi`
	Output string `json:"output,omitempty"`
	Error  string `json:"error,omitempty"`
}

type jsonRefsOut struct {
	SchemaVersion int           `json:"schema_version"`
	Context       string        `json:"context"`
	Projects      []jsonProject `json:"projects"`
	Builds        []jsonBuild   `json:"builds"`
	Pins          []jsonPin     `json:"pins"`
}

type jsonProject struct {
	Name       string        `json:"name"`
	WorkingDir string        `json:"working_dir,omitempty"`
	FirstSeen  string        `json:"first_seen,omitempty"`
	LastSeen   string        `json:"last_seen,omitempty"`
	Services   []jsonService `json:"services"`
	Configs    []jsonConfig  `json:"configs"`
}

type jsonService struct {
	Name     string   `json:"name"`
	ImageID  string   `json:"image_id"`
	Names    []string `json:"names"`
	LastSeen string   `json:"last_seen,omitempty"`
}

type jsonConfig struct {
	Label     string   `json:"label"` // compose file base names, joined
	Files     []string `json:"files"`
	Images    []string `json:"images"`
	FirstSeen string   `json:"first_seen,omitempty"`
	LastSeen  string   `json:"last_seen,omitempty"`
}

type jsonBuild struct {
	Tag      string `json:"tag"`
	ImageID  string `json:"image_id"`
	LastSeen string `json:"last_seen,omitempty"`
}

type jsonPin struct {
	Ref      string `json:"ref"`
	PinnedAt string `json:"pinned_at,omitempty"`
}

// jsonTime renders a timestamp for --json output; zero times become "".
func jsonTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// printJSON writes an indented payload to stdout. Nothing else may be
// written to stdout by a --json command, so the whole stream stays parseable.
func printJSON(v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(os.Stdout, "%s\n", data)
	return err
}

func toJSONImage(st *imageStatus) jsonImage {
	im := st.Image
	ji := jsonImage{
		ID:             im.ID,
		ShortID:        shortID(im.ID),
		Ref:            im.ref(),
		RmiTarget:      rmiTarget(im),
		Size:           im.Size,
		Created:        jsonTime(st.Created),
		LastReferenced: jsonTime(st.LastReferenced()),
		// Untagged either way: rmi_target is the ID, not a name.
		Dangling: !im.tagged(),
		Orphan:   st.Orphan(),
		InUse:    st.InUse,
		Pinned:   st.Pinned,
		Evidence: []jsonEvidence{},
	}
	if im.Repository != "<none>" {
		ji.Repository = im.Repository
	}
	if im.Tag != "<none>" {
		ji.Tag = im.Tag
	}
	for _, ev := range st.Evidence {
		ji.Evidence = append(ji.Evidence, jsonEvidence{
			Kind: ev.Kind, Detail: ev.Detail, LastSeen: jsonTime(ev.LastSeen),
		})
	}
	return ji
}

func toJSONImages(rows []*imageStatus) []jsonImage {
	images := make([]jsonImage, 0, len(rows))
	for _, st := range rows {
		images = append(images, toJSONImage(st))
	}
	return images
}

// toJSONRefs flattens the recorded graph into sorted slices, so the payload
// is deterministic (Go map order is not).
func toJSONRefs(c *ContextRec, ctx string) jsonRefsOut {
	out := jsonRefsOut{
		SchemaVersion: jsonSchemaVersion,
		Context:       ctx,
		Projects:      []jsonProject{},
		Builds:        []jsonBuild{},
		Pins:          []jsonPin{},
	}
	if c == nil {
		return out
	}
	for _, name := range sortedKeys(c.Projects) {
		p := c.Projects[name]
		jp := jsonProject{
			Name:       name,
			WorkingDir: p.WorkingDir,
			FirstSeen:  jsonTime(p.FirstSeen),
			LastSeen:   jsonTime(p.LastSeen),
			Services:   []jsonService{},
			Configs:    []jsonConfig{},
		}
		for _, svc := range sortedKeys(p.Services) {
			rec := p.Services[svc]
			names := rec.Names
			if names == nil {
				names = []string{}
			}
			jp.Services = append(jp.Services, jsonService{
				Name:     svc,
				ImageID:  rec.ImageID,
				Names:    names,
				LastSeen: jsonTime(rec.LastSeen),
			})
		}
		for _, key := range sortedKeys(p.Configs) {
			cfg := p.Configs[key]
			jp.Configs = append(jp.Configs, jsonConfig{
				Label:     configLabel(cfg.Files),
				Files:     cfg.Files,
				Images:    cfg.Images,
				FirstSeen: jsonTime(cfg.FirstSeen),
				LastSeen:  jsonTime(cfg.LastSeen),
			})
		}
		out.Projects = append(out.Projects, jp)
	}
	for _, tag := range sortedKeys(c.Builds) {
		b := c.Builds[tag]
		out.Builds = append(out.Builds, jsonBuild{
			Tag: tag, ImageID: b.ImageID, LastSeen: jsonTime(b.LastSeen),
		})
	}
	for _, pin := range sortedKeys(c.Pins) {
		out.Pins = append(out.Pins, jsonPin{Ref: pin, PinnedAt: jsonTime(c.Pins[pin])})
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
