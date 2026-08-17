package main

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func testRows() []*imageStatus {
	return []*imageStatus{
		{Image: daemonImage{ID: "sha256:aaaa000000000000", Repository: "old", Tag: "v1", Size: "10MB"}},
		{
			Image: daemonImage{ID: "sha256:bbbb000000000000", Repository: "busybox", Tag: "latest", Size: "4MB"},
			Evidence: []imageEvidence{{
				Kind: "service", Detail: "service proj/app",
				LastSeen: time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC),
			}},
		},
		{
			Image:    daemonImage{ID: "sha256:cccc000000000000", Repository: "pg", Tag: "16", Size: "300MB"},
			InUse:    true,
			Evidence: []imageEvidence{{Kind: "container", Detail: "used by container db-1"}},
		},
	}
}

func key(s string) tea.KeyMsg {
	if s == " " {
		return tea.KeyMsg{Type: tea.KeySpace}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func TestTUIViewAndSelection(t *testing.T) {
	m := newTUI("default", testRows())
	view := m.View()
	for _, want := range []string{"ORPHAN", "in-use", "old:v1", "refs:1", "context \"default\""} {
		if !strings.Contains(view, want) {
			t.Errorf("view missing %q\n%s", want, view)
		}
	}

	// Rows are sorted orphans-first, so cursor starts on old:v1.
	if got := m.cursorRow().Image.Repository; got != "old" {
		t.Fatalf("cursor on %q, want old", got)
	}
	m.Update(key(" ")) // select the orphan
	if len(m.selected) != 1 {
		t.Fatalf("selected = %d, want 1", len(m.selected))
	}
	if got := m.selectedTargets(); len(got) != 1 || got[0] != "old:v1" {
		t.Fatalf("targets = %v, want [old:v1]", got)
	}

	// In-use rows must refuse selection.
	m.selected = map[int]bool{}
	for m.cursorRow().Image.Repository != "pg" {
		m.Update(key("j"))
	}
	m.Update(key(" "))
	if len(m.selected) != 0 {
		t.Fatalf("in-use image was selected")
	}

	// Orphans-only filter leaves one visible row.
	m.Update(key("o"))
	if len(m.visible) != 1 || !m.rows[m.visible[0]].Orphan() {
		t.Fatalf("orphans-only filter wrong: %v", m.visible)
	}

	// Delete flow: a selects all orphans, d asks confirmation.
	m.Update(key("a"))
	m.Update(key("d"))
	if !m.confirm {
		t.Fatalf("expected confirm prompt")
	}
	if !strings.Contains(m.View(), "Remove 1 selected image(s)?") {
		t.Fatalf("confirm prompt not rendered")
	}
	m.Update(key("x")) // anything but y cancels
	if m.confirm {
		t.Fatalf("confirm not cancelled")
	}
}

func TestObservedConfigKey(t *testing.T) {
	a := configKey([]string{"/p/compose.yml", "/p/gpu.yml"})
	b := configKey([]string{"/p/gpu.yml", "/p/compose.yml"})
	if a != b {
		t.Errorf("key should be order-independent")
	}
	if a == configKey([]string{"/p/compose.yml"}) {
		t.Errorf("different file sets must have different keys")
	}
}

func TestNormalizeRef(t *testing.T) {
	cases := map[string]string{
		"busybox":                       "busybox:latest",
		"docker.io/library/postgres:16": "postgres:16",
		"localhost:5000/img":            "localhost:5000/img:latest",
		"ghcr.io/o/r:v1":                "ghcr.io/o/r:v1",
		"busybox@sha256:abc":            "busybox@sha256:abc",
	}
	for in, want := range cases {
		if got := normalizeRef(in); got != want {
			t.Errorf("normalizeRef(%q) = %q, want %q", in, got, want)
		}
	}
}
