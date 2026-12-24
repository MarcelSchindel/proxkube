package main

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// ── model ─────────────────────────────────────────────────────────────────────

type upgPreflightSubState int

const (
	upgPreLoading upgPreflightSubState = iota
	upgPreViewing
)

type upgPreflightUIModel struct {
	cfg        runtimeConfig
	sub        upgPreflightSubState
	width      int
	height     int
	spinFrame  int
	data       upgradePreflightData
	scroll     int
	err        error
	backToMenu bool
}

func newUpgPreflightUIModel(cfg runtimeConfig) upgPreflightUIModel {
	return upgPreflightUIModel{cfg: cfg, sub: upgPreLoading}
}

// ── messages ──────────────────────────────────────────────────────────────────

type upgPreflightDataMsg struct {
	data upgradePreflightData
	err  error
}

func (m upgPreflightUIModel) loadCmd() tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		data, err := gatherUpgradePreflight(cfg)
		return upgPreflightDataMsg{data: data, err: err}
	}
}

// ── update ────────────────────────────────────────────────────────────────────

func (m upgPreflightUIModel) update(msg tea.Msg) (upgPreflightUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case upgPreflightDataMsg:
		m.data = msg.data
		m.err = msg.err
		m.sub = upgPreViewing
		m.scroll = 0
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "q", "esc", "backspace":
			m.backToMenu = true
			return m, nil
		}
		if m.sub == upgPreLoading {
			return m, nil
		}
		if msg.String() == "r" || msg.String() == "R" {
			m.sub = upgPreLoading
			m.scroll = 0
			return m, m.loadCmd()
		}
		lines := m.buildLines(m.innerWidth())
		m.scroll = applyScrollKey(msg.String(), m.scroll, len(lines), m.visLines())
	}
	return m, nil
}

// ── view ──────────────────────────────────────────────────────────────────────

func (m upgPreflightUIModel) innerWidth() int {
	w := m.width - 4
	if w < 60 {
		w = 60
	}
	return w
}

func (m upgPreflightUIModel) visLines() int {
	h := m.height
	if h < 10 {
		h = 10
	}
	v := h - 5
	if v < 1 {
		v = 1
	}
	return v
}

func (m upgPreflightUIModel) buildLines(inner int) []string {
	var lines []string
	div := hlDivSt.Render(strings.Repeat("─", inner))

	titleR := hlTitleSt.Render("Upgrade Preflight")
	clusterR := hlMutedSt.Render(m.data.ClusterName)

	var badge string
	switch {
	case m.data.FailCount > 0:
		badge = hlFailSt.Bold(true).Render(fmt.Sprintf("✗  %d fail  %d warn", m.data.FailCount, m.data.WarnCount))
	case m.data.WarnCount > 0:
		badge = hlWarnSt.Bold(true).Render(fmt.Sprintf("⚠  %d warn", m.data.WarnCount))
	default:
		badge = hlOKSt.Bold(true).Render(fmt.Sprintf("✓  %d pass", m.data.PassCount))
	}
	gap := inner - visW(titleR) - visW(clusterR) - visW(badge) - 4
	if gap < 1 {
		gap = 1
	}
	lines = append(lines, "")
	lines = append(lines, "  "+titleR+"  "+clusterR+strings.Repeat(" ", gap)+badge)
	lines = append(lines, "  "+div)
	lines = append(lines, "")
	lines = append(lines, "  "+hlMutedSt.Render(
		"Scans the cluster for deprecated/removed APIs, node readiness and kubelet skew before an upgrade."))

	for _, sec := range m.data.Sections {
		lines = append(lines, "")
		lines = append(lines, hlSectionHeader(sec.Title, sec.Summary, inner))
		for _, item := range sec.Items {
			st := hlStatusStyle(hStatus(item.Status))
			icon := st.Render(hlStatusIcon(hStatus(item.Status)))
			indent := "    "
			var row string
			if item.Value != "" {
				lbl := hlLblSt.Render(fmt.Sprintf("%-40s", item.Label))
				val := hlValSt.Render(item.Value)
				row = indent + icon + "  " + lbl + "  " + val
			} else {
				row = indent + icon + "  " + hlLblSt.Render(item.Label)
			}
			lines = append(lines, row)
		}
	}

	if m.err != nil {
		lines = append(lines, "")
		lines = append(lines, "  "+hlFailSt.Render("error: "+m.err.Error()))
	}

	lines = append(lines, "")
	return lines
}

func (m upgPreflightUIModel) view() string {
	h := m.height
	if h < 10 {
		h = 10
	}

	if m.sub == upgPreLoading {
		frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
		spin := hlOKSt.Render(frames[m.spinFrame%len(frames)])
		line := spin + "  " + hlLblSt.Render("Scanning cluster for deprecated APIs…")
		var sb strings.Builder
		for i := 0; i < h/2-1; i++ {
			sb.WriteByte('\n')
		}
		sb.WriteString("  " + line)
		return sb.String()
	}

	inner := m.innerWidth()
	lines := m.buildLines(inner)
	total := len(lines)
	vis := m.visLines()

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

	var sb strings.Builder
	sb.WriteByte('\n')
	for _, line := range lines[scroll:end] {
		sb.WriteString(line + "\n")
	}
	for i := end - scroll; i < vis; i++ {
		sb.WriteByte('\n')
	}

	scrollInfo := hlMutedSt.Render(fmt.Sprintf("[%d/%d]", scroll+1, total))
	hint := hlHintSt.Render("↑↓ / j k  scroll    g G  top/end    r  rescan    esc  back")
	hintGap := inner - visW(hint) - visW(scrollInfo) + 2
	if hintGap < 1 {
		hintGap = 1
	}
	sb.WriteString("\n")
	sb.WriteString("  " + hint + strings.Repeat(" ", hintGap) + scrollInfo + "\n")

	return sb.String()
}
