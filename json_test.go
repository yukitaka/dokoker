package main

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestToJSONImage(t *testing.T) {
	st := &imageStatus{
		Image:   daemonImage{ID: "sha256:aaaa000000000000000", Repository: "busybox", Tag: "latest", Size: "4MB"},
		Created: time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC),
		Evidence: []imageEvidence{{
			Kind: "service", Detail: "service proj/app",
			LastSeen: time.Date(2026, 8, 2, 9, 30, 0, 0, time.UTC),
		}},
	}
	ji := toJSONImage(st)
	if ji.Orphan || ji.Dangling {
		t.Errorf("tagged image with evidence marked orphan/dangling: %+v", ji)
	}
	if ji.Ref != "busybox:latest" || ji.RmiTarget != "busybox:latest" {
		t.Errorf("ref/rmi_target = %q/%q", ji.Ref, ji.RmiTarget)
	}
	if ji.ShortID != "aaaa00000000" {
		t.Errorf("short_id = %q", ji.ShortID)
	}
	if ji.Created != "2026-08-01T12:00:00Z" || ji.LastReferenced != "2026-08-02T09:30:00Z" {
		t.Errorf("timestamps = %q / %q", ji.Created, ji.LastReferenced)
	}
	if len(ji.Evidence) != 1 || ji.Evidence[0].Kind != "service" {
		t.Errorf("evidence = %+v", ji.Evidence)
	}
}

// An untagged image must be removable: rmi_target has to be the ID, never a
// name containing "<none>", which `docker rmi` cannot resolve.
func TestToJSONImageUntagged(t *testing.T) {
	cases := []daemonImage{
		{ID: "sha256:bbbb", Repository: "<none>", Tag: "<none>"},
		{ID: "sha256:cccc", Repository: "reg.example.com/app", Tag: "<none>"},
	}
	for _, im := range cases {
		ji := toJSONImage(&imageStatus{Image: im})
		if !ji.Dangling {
			t.Errorf("%v: dangling = false", im)
		}
		if ji.RmiTarget != im.ID {
			t.Errorf("%v: rmi_target = %q, want the image ID", im, ji.RmiTarget)
		}
		if strings.Contains(ji.Tag, "<none>") || strings.Contains(ji.Repository, "<none>") {
			t.Errorf("%v: <none> leaked into repository/tag: %+v", im, ji)
		}
	}
}

// Orphans carry an empty (never null) evidence array, so a consumer can
// iterate it unconditionally.
func TestJSONEmptyCollectionsAreArrays(t *testing.T) {
	data, err := json.Marshal(jsonOrphansOut{
		SchemaVersion: jsonSchemaVersion,
		Context:       "default",
		Orphans:       toJSONImages([]*imageStatus{{Image: daemonImage{ID: "sha256:d", Repository: "<none>", Tag: "<none>"}}}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"evidence":[]`) {
		t.Errorf("evidence not an empty array: %s", data)
	}

	data, err = json.Marshal(toJSONRefs(nil, "default"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"projects":[]`, `"builds":[]`, `"pins":[]`, `"schema_version":1`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("missing %s in %s", want, data)
		}
	}
}

func TestToJSONRefsIsSorted(t *testing.T) {
	now := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	c := &ContextRec{
		Projects: map[string]*ProjectRec{
			"zeta": {LastSeen: now, Services: map[string]*ServiceRec{
				"web": {ImageID: "sha256:1", Names: []string{"nginx:1"}, LastSeen: now},
				"api": {ImageID: "sha256:2", LastSeen: now},
			}},
			"alpha": {LastSeen: now, Configs: map[string]*ConfigRec{
				configKey([]string{"/p/compose.yml"}): {
					Files: []string{"/p/compose.yml"}, Images: []string{"redis:7"}, LastSeen: now,
				},
			}},
		},
		Builds: map[string]*BuildRec{"b:latest": {ImageID: "sha256:3", LastSeen: now}},
		Pins:   map[string]time.Time{"golang:1.26": now},
	}
	out := toJSONRefs(c, "default")
	if len(out.Projects) != 2 || out.Projects[0].Name != "alpha" || out.Projects[1].Name != "zeta" {
		t.Fatalf("projects not sorted: %+v", out.Projects)
	}
	if got := out.Projects[1].Services; len(got) != 2 || got[0].Name != "api" || got[1].Name != "web" {
		t.Fatalf("services not sorted: %+v", got)
	}
	// A service with no recorded names still marshals as [], not null.
	if out.Projects[1].Services[0].Names == nil {
		t.Errorf("nil names slice")
	}
	if got := out.Projects[0].Configs; len(got) != 1 || got[0].Label != "compose.yml" {
		t.Fatalf("configs = %+v", got)
	}
	if len(out.Builds) != 1 || out.Builds[0].Tag != "b:latest" {
		t.Fatalf("builds = %+v", out.Builds)
	}
	if len(out.Pins) != 1 || out.Pins[0].Ref != "golang:1.26" || out.Pins[0].PinnedAt == "" {
		t.Fatalf("pins = %+v", out.Pins)
	}
}

func TestParseOrphanFlags(t *testing.T) {
	f, err := parseOrphanFlags("orphans", []string{"--json", "--min-age", "24h", "--exit-code"})
	if err != nil {
		t.Fatal(err)
	}
	if !f.jsonOut || !f.exitCode || f.minAge != 24*time.Hour {
		t.Errorf("flags = %+v", f)
	}

	for _, args := range [][]string{
		{"-q", "--json"},      // conflicting output formats
		{"--min-age"},         // missing value
		{"--min-age", "soon"}, // unparseable duration
		{"--nope"},            // unknown flag
	} {
		_, err := parseOrphanFlags("orphans", args)
		var ee *exitError
		if !errors.As(err, &ee) || ee.code != 2 {
			t.Errorf("parseOrphanFlags(%v) err = %v, want usage error (exit 2)", args, err)
		}
	}
}
