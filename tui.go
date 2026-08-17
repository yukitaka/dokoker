package main

import (
	"fmt"
	"os/exec"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

const (
	ansiReset   = "\x1b[0m"
	ansiDim     = "\x1b[2m"
	ansiReverse = "\x1b[7m"
	ansiYellow  = "\x1b[33m"
	ansiGreen   = "\x1b[32m"
	ansiCyan    = "\x1b[36m"
	ansiRed     = "\x1b[31m"
)

type refreshMsg struct {
	rows []*imageStatus
	err  error
}

type deleteDoneMsg struct {
	removed int
	failed  []string
}

type tuiModel struct {
	ctx         string
	rows        []*imageStatus
	visible     []int // indices into rows after filtering
	cursor      int   // index into visible
	selected    map[int]bool
	orphansOnly bool
	confirm     bool
	busy        bool
	status      string
	width       int
	height      int
}

func newTUI(ctx string, rows []*imageStatus) *tuiModel {
	m := &tuiModel{ctx: ctx, rows: rows, selected: map[int]bool{}, width: 100, height: 30}
	m.refilter()
	return m
}

func (m *tuiModel) refilter() {
	m.visible = m.visible[:0]
	for i, st := range m.rows {
		if m.orphansOnly && !st.Orphan() {
			continue
		}
		m.visible = append(m.visible, i)
	}
	if m.cursor >= len(m.visible) {
		m.cursor = len(m.visible) - 1
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
}

func (m *tuiModel) cursorRow() *imageStatus {
	if len(m.visible) == 0 {
		return nil
	}
	return m.rows[m.visible[m.cursor]]
}

func (m *tuiModel) Init() tea.Cmd { return nil }

func refreshCmd(ctx string) tea.Cmd {
	return func() tea.Msg {
		store, err := loadStore()
		if err != nil {
			return refreshMsg{err: err}
		}
		rows, err := analyzeImages(store, ctx)
		return refreshMsg{rows: rows, err: err}
	}
}

// rmiTarget removes by repo:tag when tagged (unties just that tag) and
// by ID for dangling images.
func rmiTarget(im daemonImage) string {
	if im.Repository != "<none>" {
		return im.Repository + ":" + im.Tag
	}
	return im.ID
}

func deleteCmd(targets []string) tea.Cmd {
	return func() tea.Msg {
		var failed []string
		removed := 0
		for _, t := range targets {
			if err := exec.Command("docker", "rmi", t).Run(); err != nil {
				failed = append(failed, t)
			} else {
				removed++
			}
		}
		return deleteDoneMsg{removed: removed, failed: failed}
	}
}

func togglePinCmd(ctx string, im daemonImage) tea.Cmd {
	return func() tea.Msg {
		store, err := loadStore()
		if err != nil {
			return refreshMsg{err: err}
		}
		c := store.context(ctx)
		if c.Pins == nil {
			c.Pins = map[string]time.Time{}
		}
		key := rmiTarget(im)
		if _, ok := c.Pins[key]; ok {
			delete(c.Pins, key)
		} else {
			c.Pins[key] = time.Now().UTC().Truncate(time.Second)
		}
		if err := saveStore(store); err != nil {
			return refreshMsg{err: err}
		}
		rows, err := analyzeImages(store, ctx)
		return refreshMsg{rows: rows, err: err}
	}
}

func (m *tuiModel) selectedTargets() []string {
	var targets []string
	for i := range m.selected {
		targets = append(targets, rmiTarget(m.rows[i].Image))
	}
	return targets
}

func (m *tuiModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil

	case refreshMsg:
		m.busy = false
		if msg.err != nil {
			m.status = "error: " + msg.err.Error()
			return m, nil
		}
		m.rows = msg.rows
		m.selected = map[int]bool{}
		m.refilter()
		return m, nil

	case deleteDoneMsg:
		m.status = fmt.Sprintf("removed %d image(s)", msg.removed)
		if len(msg.failed) > 0 {
			m.status += fmt.Sprintf(", %sfailed: %s%s",
				ansiRed, strings.Join(msg.failed, ", "), ansiReset)
		}
		return m, refreshCmd(m.ctx)

	case tea.KeyMsg:
		if m.busy {
			return m, nil
		}
		key := msg.String()
		if m.confirm {
			switch key {
			case "y", "Y":
				m.confirm = false
				m.busy = true
				m.status = "removing..."
				return m, deleteCmd(m.selectedTargets())
			default:
				m.confirm = false
				m.status = "cancelled"
			}
			return m, nil
		}
		switch key {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "up", "k":
			if m.cursor > 0 {
				m.cursor--
			}
		case "down", "j":
			if m.cursor < len(m.visible)-1 {
				m.cursor++
			}
		case " ":
			if st := m.cursorRow(); st != nil {
				i := m.visible[m.cursor]
				if st.InUse {
					m.status = "in-use images cannot be selected"
				} else if m.selected[i] {
					delete(m.selected, i)
				} else {
					m.selected[i] = true
				}
				if m.cursor < len(m.visible)-1 {
					m.cursor++
				}
			}
		case "a":
			for _, i := range m.visible {
				if m.rows[i].Orphan() {
					m.selected[i] = true
				}
			}
			m.status = fmt.Sprintf("selected all visible orphans (%d)", len(m.selected))
		case "n":
			m.selected = map[int]bool{}
			m.status = "selection cleared"
		case "o":
			m.orphansOnly = !m.orphansOnly
			m.refilter()
		case "p":
			if st := m.cursorRow(); st != nil {
				m.busy = true
				return m, togglePinCmd(m.ctx, st.Image)
			}
		case "r":
			m.busy = true
			m.status = "refreshing..."
			return m, refreshCmd(m.ctx)
		case "d", "enter":
			if len(m.selected) == 0 {
				m.status = "nothing selected (space to select, a for all orphans)"
			} else {
				m.confirm = true
			}
		}
	}
	return m, nil
}

func (m *tuiModel) View() string {
	var b strings.Builder
	filter := ""
	if m.orphansOnly {
		filter = "  [orphans only]"
	}
	fmt.Fprintf(&b, "dokoker — context %q — %d images, %d selected%s\n",
		m.ctx, len(m.visible), len(m.selected), filter)

	nameWidth := m.width - 50
	if nameWidth < 20 {
		nameWidth = 20
	}
	fmt.Fprintf(&b, "%s    %-12s  %-*s  %-10s %-10s %s%s\n",
		ansiDim, "IMAGE ID", nameWidth, "REPOSITORY:TAG", "SIZE", "LAST REF", "STATUS", ansiReset)

	listHeight := m.height - 12
	if listHeight < 5 {
		listHeight = 5
	}
	start := 0
	if m.cursor >= listHeight {
		start = m.cursor - listHeight + 1
	}
	for vi := start; vi < len(m.visible) && vi < start+listHeight; vi++ {
		i := m.visible[vi]
		st := m.rows[i]
		mark := "[ ]"
		if m.selected[i] {
			mark = "[x]"
		}
		lastRef := "-"
		if t := st.LastReferenced(); !t.IsZero() {
			lastRef = t.Local().Format("2006-01-02")
		}
		status := fmt.Sprintf("refs:%d", len(st.Evidence))
		switch {
		case st.InUse:
			status = ansiGreen + "in-use" + ansiReset
			mark = " - "
		case st.Pinned:
			status = ansiCyan + "pinned" + ansiReset
		case st.Orphan():
			status = ansiYellow + "ORPHAN" + ansiReset
		}
		name := st.Image.ref()
		if len(name) > nameWidth {
			name = name[:nameWidth-1] + "…"
		}
		line := fmt.Sprintf("%s %-12s  %-*s  %-10s %-10s %s",
			mark, shortID(st.Image.ID), nameWidth, name, st.Image.Size, lastRef, status)
		if vi == m.cursor {
			line = ansiReverse + line + ansiReset
		}
		fmt.Fprintln(&b, line)
	}
	for i := len(m.visible) - start; i < listHeight; i++ {
		fmt.Fprintln(&b)
	}

	b.WriteString(ansiDim + strings.Repeat("─", max(10, m.width-2)) + ansiReset + "\n")
	if st := m.cursorRow(); st != nil {
		if st.Orphan() {
			fmt.Fprintf(&b, "%s%s%s — no reference evidence\n", ansiYellow, st.Image.ref(), ansiReset)
		} else {
			fmt.Fprintf(&b, "%s — referenced by:\n", st.Image.ref())
		}
		shown := 0
		for _, ev := range st.Evidence {
			if shown == 4 {
				fmt.Fprintf(&b, "  … and %d more\n", len(st.Evidence)-shown)
				break
			}
			when := ""
			if !ev.LastSeen.IsZero() {
				when = "  (last seen " + ev.LastSeen.Local().Format("2006-01-02") + ")"
			}
			fmt.Fprintf(&b, "  %s%s\n", ev.Detail, when)
			shown++
		}
		for i := max(shown, 1); i < 5; i++ {
			fmt.Fprintln(&b)
		}
	} else {
		fmt.Fprint(&b, strings.Repeat("\n", 5))
	}

	if m.confirm {
		fmt.Fprintf(&b, "%sRemove %d selected image(s)? [y/N]%s ", ansiRed, len(m.selected), ansiReset)
	} else {
		fmt.Fprintf(&b, "%s↑/↓ move · space select · a all-orphans · n none · o orphans-only · p pin · d delete · r refresh · q quit%s\n",
			ansiDim, ansiReset)
		fmt.Fprint(&b, m.status)
	}
	return b.String()
}

func cmdTUI(args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("tui: unexpected argument %q", args[0])
	}
	ctx, err := currentContext()
	if err != nil {
		return err
	}
	store, err := loadStore()
	if err != nil {
		return err
	}
	rows, err := analyzeImages(store, ctx)
	if err != nil {
		return err
	}
	p := tea.NewProgram(newTUI(ctx, rows), tea.WithAltScreen())
	_, err = p.Run()
	return err
}
