package main

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// ── sub-states ────────────────────────────────────────────────────────────────

type osUpgradeSubState int

const (
	osUpgradeLoading osUpgradeSubState = iota
	osUpgradeConfirm
	osUpgradeRunning
	osUpgradeOutput
)

// ── model ─────────────────────────────────────────────────────────────────────

type osUpgradeUIModel struct {
	cfg          runtimeConfig
	sub          osUpgradeSubState
	width        int
	height       int
	spinFrame    int
	nodes        []osUpgradeNodeInfo
	loadErr      error
	snapBefore   bool // toggle: create VM snapshot before upgrading each node
	liveLines    []string
	streamReader tea.Cmd
	outTitle     string
	outErr       error
	scroll       int
	backToMenu   bool
}

func newOSUpgradeUIModel(cfg runtimeConfig) osUpgradeUIModel {
	return osUpgradeUIModel{cfg: cfg, sub: osUpgradeLoading, snapBefore: true}
}

// ── messages ──────────────────────────────────────────────────────────────────

type osUpgradeNodesMsg struct {
	nodes []osUpgradeNodeInfo
	err   error
}

type osUpgradeLiveLineMsg string

type osUpgradeDoneMsg struct {
	err error
}

// ── commands ──────────────────────────────────────────────────────────────────

func (m osUpgradeUIModel) loadCmd() tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		nodes, err := gatherOSUpgradeNodes(cfg)
		return osUpgradeNodesMsg{nodes: nodes, err: err}
	}
}

func osUpgradeRunCmd(cfg runtimeConfig, snapBefore bool) tea.Cmd {
	lineCh := make(chan string, 128)
	doneCh := make(chan error, 1)
	go func() {
		err := rollingOSUpgrade(cfg, snapBefore, func(l string) { lineCh <- l })
		close(lineCh)
		doneCh <- err
	}()
	return func() tea.Msg {
		if l, ok := <-lineCh; ok {
			return osUpgradeLiveLineMsg(l)
		}
		return osUpgradeDoneMsg{err: <-doneCh}
	}
}

// ── update ────────────────────────────────────────────────────────────────────

func (m osUpgradeUIModel) update(msg tea.Msg) (osUpgradeUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case osUpgradeNodesMsg:
		m.nodes = msg.nodes
		m.loadErr = msg.err
		m.sub = osUpgradeConfirm

	case osUpgradeLiveLineMsg:
		m.liveLines = append(m.liveLines, string(msg))
		if m.streamReader != nil {
			return m, m.streamReader
		}

	case osUpgradeDoneMsg:
		m.streamReader = nil
		m.outErr = msg.err
		if msg.err != nil {
			m.outTitle = "OS Upgrade Failed"
		} else {
			m.outTitle = "OS Upgrade Complete"
		}
		m.scroll = 0
		m.sub = osUpgradeOutput

	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m osUpgradeUIModel) handleKey(msg tea.KeyMsg) (osUpgradeUIModel, tea.Cmd) {
	switch m.sub {
	case osUpgradeLoading:
		if msg.String() == "ctrl+c" || msg.String() == "esc" {
			m.backToMenu = true
		}
	case osUpgradeConfirm:
		return m.handleKeyConfirm(msg)
	case osUpgradeRunning:
		// no-op: cannot safely cancel mid-upgrade
	case osUpgradeOutput:
		return m.handleKeyOutput(msg)
	}
	return m, nil
}

func (m osUpgradeUIModel) handleKeyConfirm(msg tea.KeyMsg) (osUpgradeUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q", "esc", "backspace", "n", "N":
		m.backToMenu = true
	case "s", "S":
		m.snapBefore = !m.snapBefore
	case "y", "Y", "enter":
		m.sub = osUpgradeRunning
		m.liveLines = nil
		m.outTitle = "Rolling OS upgrade in progress…"
		m.streamReader = osUpgradeRunCmd(m.cfg, m.snapBefore)
		return m, m.streamReader
	}
	return m, nil
}

func (m osUpgradeUIModel) handleKeyOutput(msg tea.KeyMsg) (osUpgradeUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q", "esc", "backspace", "enter":
		m.backToMenu = true
		return m, nil
	}
	vis := m.visLines()
	total := len(m.buildOutputLines(m.innerWidth()))
	maxScroll := total - vis
	if maxScroll < 0 {
		maxScroll = 0
	}
	switch msg.String() {
	case "up", "k":
		if m.scroll > 0 {
			m.scroll--
		}
	case "down", "j":
		if m.scroll < maxScroll {
			m.scroll++
		}
	case "g", "home":
		m.scroll = 0
	case "G", "end":
		m.scroll = maxScroll
	case "pgup":
		m.scroll -= vis
		if m.scroll < 0 {
			m.scroll = 0
		}
	case "pgdown":
		m.scroll += vis
		if m.scroll > maxScroll {
			m.scroll = maxScroll
		}
	}
	return m, nil
}

// ── view ──────────────────────────────────────────────────────────────────────

func (m osUpgradeUIModel) innerWidth() int {
	w := m.width - 4
	if w < 60 {
		w = 60
	}
	return w
}

func (m osUpgradeUIModel) visLines() int {
	h := m.height
	if h < 12 {
		h = 12
	}
	v := h - 6
	if v < 1 {
		v = 1
	}
	return v
}

func (m osUpgradeUIModel) buildOutputLines(inner int) []string {
	var lines []string
	if m.outErr != nil {
		lines = append(lines, "  "+etcdRedStyle.Render("✗  "+m.outTitle))
		for _, wl := range wrapToWidth(m.outErr.Error(), inner) {
			lines = append(lines, "  "+etcdDimStyle.Render(wl))
		}
		lines = append(lines, "")
	} else {
		lines = append(lines, "  "+etcdGreenStyle.Render("✓  "+m.outTitle))
		lines = append(lines, "")
	}
	for _, l := range m.liveLines {
		for _, wl := range wrapToWidth(l, inner) {
			lines = append(lines, "  "+etcdMutedStyle.Render(wl))
		}
	}
	return lines
}

func (m osUpgradeUIModel) view() string {
	w := m.width
	if w < 80 {
		w = 80
	}
	inner := w - 4
	title := etcdTitleStyle.Render("  🔄  Rolling OS Upgrade — " + m.cfg.ClusterName)
	border := etcdDimStyle.Render("  " + strings.Repeat("─", inner))

	var lines []string
	lines = append(lines, "", title, border, "")
	lines = append(lines, m.viewBody(inner)...)

	hint := m.viewHint(inner)
	if hint != "" {
		for len(lines) < m.height-3 {
			lines = append(lines, "")
		}
		lines = append(lines, border, "  "+etcdDimStyle.Render(hint))
	}
	return strings.Join(lines, "\n")
}

// viewBody returns the content lines for the current sub-state.
func (m osUpgradeUIModel) viewBody(inner int) []string {
	switch m.sub {
	case osUpgradeLoading:
		spin := spinnerFrames[m.spinFrame%len(spinnerFrames)]
		return []string{"  " + etcdAmberStyle.Render(spin) + "  " +
			etcdMutedStyle.Render("Gathering cluster nodes…")}

	case osUpgradeConfirm:
		return m.viewConfirm(inner)

	case osUpgradeRunning:
		return m.viewRunning(inner)

	case osUpgradeOutput:
		return m.viewOutput(inner)
	}
	return nil
}

// viewRunning renders the live-log tail during an active upgrade.
func (m osUpgradeUIModel) viewRunning(inner int) []string {
	spin := spinnerFrames[m.spinFrame%len(spinnerFrames)]
	vis := m.visLines() - 2
	if vis < 1 {
		vis = 1
	}
	var rendered []string
	for _, l := range m.liveLines {
		for _, wl := range wrapToWidth(l, inner) {
			rendered = append(rendered, "  "+etcdMutedStyle.Render(wl))
		}
	}
	start := 0
	if len(rendered) > vis {
		start = len(rendered) - vis
	}
	lines := make([]string, 0, 2+(len(rendered)-start))
	lines = append(lines,
		"  "+etcdAmberStyle.Render(spin)+"  "+etcdAmberStyle.Render(m.outTitle),
		"",
	)
	return append(lines, rendered[start:]...)
}

// viewOutput renders the scrolled output panel after an upgrade completes.
func (m osUpgradeUIModel) viewOutput(inner int) []string {
	outLines := m.buildOutputLines(inner)
	vis := m.visLines()
	total := len(outLines)
	maxScroll := total - vis
	if maxScroll < 0 {
		maxScroll = 0
	}
	scroll := m.scroll
	if scroll > maxScroll {
		scroll = maxScroll
	}
	end := scroll + vis
	if end > total {
		end = total
	}
	return outLines[scroll:end]
}

// viewHint returns the key-hint string for the current sub-state (empty = no footer).
func (m osUpgradeUIModel) viewHint(inner int) string {
	switch m.sub {
	case osUpgradeConfirm:
		snapState := "ON"
		if !m.snapBefore {
			snapState = "OFF"
		}
		return fmt.Sprintf("y  start upgrade    s  toggle snapshot [%s]    n / esc  cancel", snapState)
	case osUpgradeOutput:
		total := len(m.buildOutputLines(inner))
		vis := m.visLines()
		maxScroll := total - vis
		if maxScroll < 0 {
			maxScroll = 0
		}
		scroll := m.scroll
		if scroll > maxScroll {
			scroll = maxScroll
		}
		scrollInfo := ""
		if total > vis {
			scrollInfo = fmt.Sprintf("    [%d/%d]", scroll+1, total)
		}
		return "↑↓ / j k  scroll    g G  top/end    enter / esc  back" + scrollInfo
	}
	return ""
}

func (m osUpgradeUIModel) viewConfirm(inner int) []string {
	var lines []string

	if m.loadErr != nil {
		lines = append(lines,
			"  "+etcdRedStyle.Render("✗  Could not gather nodes: "+m.loadErr.Error()),
			"",
			"  "+etcdMutedStyle.Render("Press esc to go back."),
		)
		return lines
	}

	lines = append(lines,
		"  "+etcdHeaderStyle.Render("Nodes to upgrade"),
		"",
	)
	for _, n := range m.nodes {
		roleStr := etcdDimStyle.Render(n.Role)
		lines = append(lines, fmt.Sprintf("  %-36s  %s", etcdMutedStyle.Render(n.Name), roleStr))
	}
	lines = append(lines, "")

	snapMark := etcdGreenStyle.Render("✓")
	snapDesc := "VM snapshot before upgrading each node"
	if !m.snapBefore {
		snapMark = etcdDimStyle.Render("○")
		snapDesc = etcdDimStyle.Render("VM snapshot before upgrading each node")
	}
	lines = append(lines,
		"  "+snapMark+"  "+snapDesc+"  "+etcdDimStyle.Render("(press s to toggle)"),
		"",
	)

	lines = append(lines,
		"  "+etcdAmberStyle.Render("Per node:  drain/cordon → apt dist-upgrade → reboot → wait → uncordon"),
		"  "+etcdAmberStyle.Render("⚠  Control planes are rebooted one at a time (brief API downtime expected)."),
		"",
		"  "+etcdAmberStyle.Render("Press y to confirm, n or esc to cancel."),
	)
	_ = wrapToWidth("", inner) // keep import
	return lines
}
