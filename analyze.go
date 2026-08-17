package main

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// imageEvidence is one reason an image is considered referenced.
type imageEvidence struct {
	Kind     string // "container" | "service" | "config" | "pin"
	Detail   string
	LastSeen time.Time // zero when not applicable
}

// imageStatus is a daemon image together with everything dokoker knows
// about why it is (or is not) referenced.
type imageStatus struct {
	Image    daemonImage
	Created  time.Time // zero if unparseable
	InUse    bool      // some container uses it (rmi would fail)
	Pinned   bool
	Evidence []imageEvidence
}

func (st *imageStatus) Orphan() bool { return len(st.Evidence) == 0 }

// LastReferenced returns the newest evidence timestamp.
func (st *imageStatus) LastReferenced() time.Time {
	var t time.Time
	for _, ev := range st.Evidence {
		if ev.LastSeen.After(t) {
			t = ev.LastSeen
		}
	}
	return t
}

// analyzeImages builds the evidence-annotated view of every image on the
// current daemon for the given context.
func analyzeImages(store *Store, ctx string) ([]*imageStatus, error) {
	inUse, err := containersByImage()
	if err != nil {
		return nil, err
	}
	images, err := listDaemonImages()
	if err != nil {
		return nil, err
	}
	tagToID := map[string]string{}
	for _, im := range images {
		if im.Repository != "<none>" {
			tagToID[normalizeRef(im.Repository+":"+im.Tag)] = im.ID
		}
	}

	idEv := map[string][]imageEvidence{}
	nameEv := map[string][]imageEvidence{}

	if c := store.Contexts[ctx]; c != nil {
		projects := make([]string, 0, len(c.Projects))
		for name := range c.Projects {
			projects = append(projects, name)
		}
		sort.Strings(projects)
		for _, project := range projects {
			p := c.Projects[project]
			services := make([]string, 0, len(p.Services))
			for svc := range p.Services {
				services = append(services, svc)
			}
			sort.Strings(services)
			for _, svc := range services {
				rec := p.Services[svc]
				ev := imageEvidence{
					Kind:     "service",
					Detail:   fmt.Sprintf("service %s/%s", project, svc),
					LastSeen: rec.LastSeen,
				}
				idEv[rec.ImageID] = append(idEv[rec.ImageID], ev)
				for _, n := range rec.Names {
					nameEv[normalizeRef(n)] = append(nameEv[normalizeRef(n)], ev)
				}
			}
			for _, cfg := range p.Configs {
				ev := imageEvidence{
					Kind:     "config",
					Detail:   fmt.Sprintf("config %s [%s]", project, configLabel(cfg.Files)),
					LastSeen: cfg.LastSeen,
				}
				for _, n := range cfg.Images {
					nameEv[normalizeRef(n)] = append(nameEv[normalizeRef(n)], ev)
				}
			}
		}
		builds := make([]string, 0, len(c.Builds))
		for tag := range c.Builds {
			builds = append(builds, tag)
		}
		sort.Strings(builds)
		for _, tag := range builds {
			b := c.Builds[tag]
			// A build is evidence only while the tag still points at the
			// image it produced; a rebuild or untag elsewhere makes the
			// record stale.
			if tagToID[tag] != b.ImageID {
				continue
			}
			idEv[b.ImageID] = append(idEv[b.ImageID], imageEvidence{
				Kind: "build", Detail: "built " + tag, LastSeen: b.LastSeen,
			})
		}
		for pin, when := range c.Pins {
			ev := imageEvidence{Kind: "pin", Detail: "pinned " + pin, LastSeen: when}
			if strings.HasPrefix(pin, "sha256:") {
				idEv[pin] = append(idEv[pin], ev)
			} else {
				nameEv[normalizeRef(pin)] = append(nameEv[normalizeRef(pin)], ev)
			}
		}
	}

	var result []*imageStatus
	for _, im := range images {
		st := &imageStatus{Image: im}
		if created, err := time.Parse(dockerCreatedAtLayout, im.CreatedAt); err == nil {
			st.Created = created
		}
		if names := inUse[im.ID]; len(names) > 0 {
			st.InUse = true
			st.Evidence = append(st.Evidence, imageEvidence{
				Kind:   "container",
				Detail: "used by container " + strings.Join(names, ", "),
			})
		}
		st.Evidence = append(st.Evidence, idEv[im.ID]...)
		if im.Repository != "<none>" {
			st.Evidence = append(st.Evidence, nameEv[normalizeRef(im.Repository+":"+im.Tag)]...)
		}
		for _, ev := range st.Evidence {
			if ev.Kind == "pin" {
				st.Pinned = true
			}
		}
		result = append(result, st)
	}
	// Orphans first, then by name, so the actionable rows lead.
	sort.Slice(result, func(i, j int) bool {
		if result[i].Orphan() != result[j].Orphan() {
			return result[i].Orphan()
		}
		return result[i].Image.ref() < result[j].Image.ref()
	})
	return result, nil
}

// configLabel renders a compose file set compactly (base names joined).
func configLabel(files []string) string {
	bases := make([]string, len(files))
	for i, f := range files {
		bases[i] = filepath.Base(f)
	}
	return strings.Join(bases, "+")
}
