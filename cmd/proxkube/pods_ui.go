package main

import (
	"fmt"
	"strings"

	"github.com/MarcelSchindel/proxkube/internal/tui"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type podHealthSubState int

const (
	podHealthLoading podHealthSubState = iota
	podHealthList
	podHealthDescribe
	podHealthConfirmRestart
	podHealthRestarting
)

type podHealthUIModel struct {
	cfg        runtimeConfig
	sub        podHealthSubState
	width      int
	height     int
	spinFrame  int
	data       podHealthData
	cursor     int
	scroll     int
	err        error
	descLines  []string
	descScroll int
	backToMenu bool
}

func newPodHealthUIModel(cfg runtimeConfig) podHealthUIModel {
	return podHealthUIModel{cfg: cfg, sub: podHealthLoading}
}

type podHealthDataMsg struct {
	data podHealthData
	err  error
}

type podHealthDescribeMsg struct {
	lines []string
	err   error
}

type podHealthRestartDoneMsg struct {
	name string
	err  error
}

func (m podHealthUIModel) loadCmd() tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		data, err := gatherPodHealth(cfg)
		return podHealthDataMsg{data: data, err: err}
	}
}

func (m podHealthUIModel) describeCmd() tea.Cmd {
	if m.cursor >= len(m.data.Rows) {
		return nil
	}
	r := m.data.Rows[m.cursor]
	cfg := m.cfg
	return func() tea.Msg {
		lines, err := describePod(cfg, r.Namespace, r.Name)
		return podHealthDescribeMsg{lines: lines, err: err}
	}
}

func (m podHealthUIModel) restartCmd() tea.Cmd {
	if m.cursor >= len(m.data.Rows) {
		return nil
	}
	r := m.data.Rows[m.cursor]
	cfg := m.cfg
	return func() tea.Msg {
		err := restartPod(cfg, r.Namespace, r.Name)
		return podHealthRestartDoneMsg{name: r.Name, err: err}
	}
}

func (m podHealthUIModel) update(msg tea.Msg) (podHealthUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case podHealthDataMsg:
		m.err = msg.err
		m.data = msg.data
		m.cursor = 0
		m.scroll = 0
		m.sub = podHealthList

	case podHealthDescribeMsg:
		m.descLines = msg.lines
		m.descScroll = 0
		m.sub = podHealthDescribe

	case podHealthRestartDoneMsg:
		m.sub = podHealthLoading
		return m, m.loadCmd()

	case tea.KeyMsg:
		switch m.sub {
		case podHealthList:
			return m.handleListKey(msg)
		case podHealthDescribe:
			return m.handleDescribeKey(msg)
		case podHealthConfirmRestart:
			return m.handleConfirmKey(msg)
		case podHealthRestarting:
			// no-op
		}
	}
	return m, nil
}

func (m podHealthUIModel) handleListKey(msg tea.KeyMsg) (podHealthUIModel, tea.Cmd) {
	n := len(m.data.Rows)
	vis := m.visLines()
	switch msg.String() {
	case "ctrl+c", "q", "esc", "backspace":
		m.backToMenu = true
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
			if m.cursor < m.scroll {
				m.scroll = m.cursor
			}
		}
	case "down", "j":
		if m.cursor < n-1 {
			m.cursor++
			if m.cursor >= m.scroll+vis {
				m.scroll = m.cursor - vis + 1
			}
		}
	case "d":
		if n > 0 {
			m.sub = podHealthLoading
			return m, m.describeCmd()
		}
	case "r":
		if n > 0 {
			m.sub = podHealthConfirmRestart
		}
	case "R":
		m.sub = podHealthLoading
		return m, m.loadCmd()
	}
	return m, nil
}

func (m podHealthUIModel) handleDescribeKey(msg tea.KeyMsg) (podHealthUIModel, tea.Cmd) {
	vis := m.height - 8
	maxScroll := len(m.descLines) - vis
	if maxScroll < 0 {
		maxScroll = 0
	}
	switch msg.String() {
	case "ctrl+c", "q", "esc", "backspace":
		m.sub = podHealthList
	case "up", "k":
		if m.descScroll > 0 {
			m.descScroll--
		}
	case "down", "j":
		if m.descScroll < maxScroll {
			m.descScroll++
		}
	case "pgup":
		m.descScroll -= vis
		if m.descScroll < 0 {
			m.descScroll = 0
		}
	case "pgdown":
		m.descScroll += vis
		if m.descScroll > maxScroll {
			m.descScroll = maxScroll
		}
	}
	return m, nil
}

func (m podHealthUIModel) handleConfirmKey(msg tea.KeyMsg) (podHealthUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "esc", "n", "N", "backspace":
		m.sub = podHealthList
	case "y", "Y", "enter":
		m.sub = podHealthRestarting
		return m, m.restartCmd()
	}
	return m, nil
}

func (m podHealthUIModel) visLines() int {
	v := m.height - 10
	if v < 1 {
		v = 1
	}
	return v
}

var (
	phTitleStyle  = lipgloss.NewStyle().Foreground(clrTitle).Bold(true)
	phHeaderStyle = lipgloss.NewStyle().Foreground(clrAccent).Bold(true)
	phDimStyle    = lipgloss.NewStyle().Foreground(clrDim)
	phMutedStyle  = lipgloss.NewStyle().Foreground(clrMuted)
	phGreenStyle  = lipgloss.NewStyle().Foreground(clrGreen)
	phAmberStyle  = lipgloss.NewStyle().Foreground(clrAmber)
	phRedStyle    = lipgloss.NewStyle().Foreground(clrRed)
	phCursorStyle = lipgloss.NewStyle().Foreground(clrAccent).Bold(true)
	phSelStyle    = lipgloss.NewStyle().Foreground(tui.ColorSelect)
)

func (m podHealthUIModel) view() string {
	w := m.width
	if w < 80 {
		w = 80
	}
	title := phTitleStyle.Render("  🩺  Pod Health — " + m.cfg.ClusterName)
	border := phDimStyle.Render("  " + strings.Repeat("─", w-4))

	var lines []string
	lines = append(lines, "", title, border, "")

	switch m.sub {
	case podHealthLoading, podHealthRestarting:
		label := "Loading pod status…"
		if m.sub == podHealthRestarting {
			label = "Restarting pod…"
		}
		spin := lipgloss.NewStyle().Foreground(clrAccent).Bold(true).Render(
			spinnerFrames[m.spinFrame%len(spinnerFrames)])
		lines = append(lines, "  "+spin+"  "+phMutedStyle.Render(label))

	case podHealthList:
		if m.err != nil {
			lines = append(lines, "  "+phRedStyle.Render("Error: "+m.err.Error()))
			break
		}
		summary := phMutedStyle.Render(fmt.Sprintf("  %d pods with issues  ·  %d total pods", len(m.data.Rows), m.data.Total))
		lines = append(lines, summary, "")
		if len(m.data.Rows) == 0 {
			lines = append(lines, "  "+phGreenStyle.Render("✓  All pods healthy"))
			break
		}
		lines = append(lines, m.renderList(w)...)

	case podHealthDescribe:
		if m.cursor < len(m.data.Rows) {
			r := m.data.Rows[m.cursor]
			lines = append(lines, "  "+phHeaderStyle.Render("describe: "+r.Namespace+"/"+r.Name), "")
		}
		vis := m.height - 8
		start := m.descScroll
		end := start + vis
		if end > len(m.descLines) {
			end = len(m.descLines)
		}
		for _, l := range m.descLines[start:end] {
			lines = append(lines, "  "+phMutedStyle.Render(l))
		}

	case podHealthConfirmRestart:
		if m.cursor < len(m.data.Rows) {
			r := m.data.Rows[m.cursor]
			lines = append(lines,
				"  "+phAmberStyle.Render("⚠  Restart pod?"),
				"",
				"  "+phMutedStyle.Render(r.Namespace+"/"+r.Name),
				"  "+phDimStyle.Render("This deletes the pod immediately — it will be recreated by its controller."),
				"",
				"  "+phAmberStyle.Render("Press y to confirm, n or esc to cancel."),
			)
		}
	}

	hint := ""
	switch m.sub {
	case podHealthList:
		hint = "↑↓ / j k  navigate    d describe    r restart    R refresh    esc back"
	case podHealthDescribe:
		hint = "↑↓ / j k / pgup / pgdn  scroll    esc back"
	case podHealthConfirmRestart:
		hint = "y confirm    n / esc cancel"
	}

	for len(lines) < m.height-3 {
		lines = append(lines, "")
	}
	if hint != "" {
		lines = append(lines, border, "  "+phDimStyle.Render(hint))
	}
	return strings.Join(lines, "\n")
}

func (m podHealthUIModel) renderList(w int) []string {
	const (
		colNS       = 16
		colName     = 26
		colReason   = 20
		colRestarts = 10
	)

	hdr := "  " +
		phHeaderStyle.Render(fmt.Sprintf("   %-*s", colNS, "NAMESPACE")) +
		phHeaderStyle.Render(fmt.Sprintf("%-*s", colName, "POD")) +
		phHeaderStyle.Render(fmt.Sprintf("%-*s", colReason, "REASON")) +
		phHeaderStyle.Render(fmt.Sprintf("%-*s", colRestarts, "RESTARTS")) +
		phHeaderStyle.Render("AGE")

	var rows []string
	rows = append(rows, hdr)
	rows = append(rows, "  "+phDimStyle.Render(strings.Repeat("─", w-4)))

	vis := m.visLines()
	start := m.scroll
	end := start + vis
	if end > len(m.data.Rows) {
		end = len(m.data.Rows)
	}

	for i := start; i < end; i++ {
		r := m.data.Rows[i]
		isCursor := i == m.cursor

		cursor := "   "
		if isCursor {
			cursor = phCursorStyle.Render("▶  ")
		}

		st := phMutedStyle
		if isCursor {
			st = phSelStyle
		}

		reasonStyle := phAmberStyle
		switch {
		case strings.Contains(r.Reason, "CrashLoop"), strings.Contains(r.Reason, "OOMKilled"),
			strings.Contains(r.Reason, "Error"), r.Phase == "Failed":
			reasonStyle = phRedStyle
		case strings.Contains(r.Reason, "Pending"), strings.Contains(r.Reason, "Init"):
			reasonStyle = phAmberStyle
		}

		age := formatAge(r.Age)
		restartStr := fmt.Sprintf("%d", r.Restarts)

		row := "  " + cursor +
			st.Render(fmt.Sprintf("%-*s", colNS, strTrunc(r.Namespace, colNS-1))) +
			st.Render(fmt.Sprintf("%-*s", colName, strTrunc(r.Name, colName-1))) +
			reasonStyle.Render(fmt.Sprintf("%-*s", colReason, strTrunc(r.Reason, colReason-1))) +
			st.Render(fmt.Sprintf("%-*s", colRestarts, restartStr)) +
			phDimStyle.Render(age)

		rows = append(rows, row)
	}

	if len(m.data.Rows) > vis {
		rows = append(rows, phDimStyle.Render(fmt.Sprintf("  [%d–%d of %d]", start+1, end, len(m.data.Rows))))
	}
	return rows
}
