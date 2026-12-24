package main

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// ── model ─────────────────────────────────────────────────────────────────────

type doctorSubState int

const (
	doctorLoading doctorSubState = iota
	doctorViewing
)

type doctorUIModel struct {
	cfg        runtimeConfig
	sub        doctorSubState
	width      int
	height     int
	spinFrame  int
	data       doctorData
	scroll     int
	err        error
	backToMenu bool
}

func newDoctorUIModel(cfg runtimeConfig) doctorUIModel {
	return doctorUIModel{cfg: cfg, sub: doctorLoading}
}

// ── messages ──────────────────────────────────────────────────────────────────

type doctorDataMsg struct {
	data doctorData
	err  error
}

func (m doctorUIModel) loadCmd() tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		data, err := gatherDoctorData(cfg)
		return doctorDataMsg{data: data, err: err}
	}
}

// ── update ────────────────────────────────────────────────────────────────────

func (m doctorUIModel) update(msg tea.Msg) (doctorUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case menuTickMsg:
		m.spinFrame++
	case doctorDataMsg:
		m.data = msg.data
		m.err = msg.err
		m.sub = doctorViewing
		m.scroll = 0
	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m doctorUIModel) handleKey(msg tea.KeyMsg) (doctorUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q", "esc", "backspace":
		m.backToMenu = true
		return m, nil
	}
	if m.sub == doctorLoading {
		return m, nil
	}
	inner := m.innerWidth()
	lines := m.buildLines(inner)
	total := len(lines)
	vis := m.visLines()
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
	case "r":
		m.sub = doctorLoading
		m.scroll = 0
		return m, m.loadCmd()
	}
	return m, nil
}

// ── view ──────────────────────────────────────────────────────────────────────

func (m doctorUIModel) innerWidth() int {
	w := m.width - 4
	if w < 60 {
		w = 60
	}
	return w
}

func (m doctorUIModel) visLines() int {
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

func (m doctorUIModel) buildLines(inner int) []string {
	var lines []string
	div := hlDivSt.Render(strings.Repeat("─", inner))

	titleR := hlTitleSt.Render("Pre-flight Doctor")
	clusterR := hlMutedSt.Render(m.data.clusterName)

	var badge string
	switch {
	case m.data.failCount > 0:
		badge = hlFailSt.Bold(true).Render(fmt.Sprintf("✗  %d fail  %d warn", m.data.failCount, m.data.warnCount))
	case m.data.warnCount > 0:
		badge = hlWarnSt.Bold(true).Render(fmt.Sprintf("⚠  %d warn", m.data.warnCount))
	default:
		badge = hlOKSt.Bold(true).Render(fmt.Sprintf("✓  %d pass", m.data.passCount))
	}
	gap := inner - visW(titleR) - visW(clusterR) - visW(badge) - 4
	if gap < 1 {
		gap = 1
	}
	lines = append(lines, "")
	lines = append(lines, "  "+titleR+"  "+clusterR+strings.Repeat(" ", gap)+badge)
	lines = append(lines, "  "+div)
	lines = append(lines, "")
	lines = append(lines, "  "+hlMutedSt.Render("Checks run before install or when diagnosing Proxmox / network issues."))

	for _, sec := range m.data.sections {
		lines = append(lines, "")
		lines = append(lines, hlSectionHeader(sec.title, sec.summary, inner))
		for _, item := range sec.items {
			st := hlStatusStyle(item.status)
			icon := st.Render(hlStatusIcon(item.status))
			indent := "    "
			if item.sub {
				indent = "        "
			}
			var row string
			if item.value != "" {
				lbl := hlLblSt.Render(fmt.Sprintf("%-36s", item.label))
				val := hlValSt.Render(item.value)
				row = indent + icon + "  " + lbl + "  " + val
			} else {
				row = indent + icon + "  " + hlLblSt.Render(item.label)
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

func (m doctorUIModel) view() string {
	h := m.height
	if h < 10 {
		h = 10
	}

	if m.sub == doctorLoading {
		frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
		spin := hlOKSt.Render(frames[m.spinFrame%len(frames)])
		line := spin + "  " + hlLblSt.Render("Running pre-flight checks…")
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
	hint := hlHintSt.Render("↑↓ / j k  scroll    g G  top/end    r  refresh    esc  back")
	hintGap := inner - visW(hint) - visW(scrollInfo) + 2
	if hintGap < 1 {
		hintGap = 1
	}
	sb.WriteString("\n")
	sb.WriteString("  " + hint + strings.Repeat(" ", hintGap) + scrollInfo + "\n")

	return sb.String()
}
