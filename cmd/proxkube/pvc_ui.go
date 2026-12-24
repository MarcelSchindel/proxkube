package main

import (
	"fmt"
	"strings"

	"github.com/MarcelSchindel/proxkube/internal/tui"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type pvcSubState int

const (
	pvcLoading pvcSubState = iota
	pvcList
)

type pvcUIModel struct {
	cfg        runtimeConfig
	sub        pvcSubState
	width      int
	height     int
	spinFrame  int
	data       pvcData
	cursor     int
	scroll     int
	err        error
	backToMenu bool
}

func newPVCUIModel(cfg runtimeConfig) pvcUIModel {
	return pvcUIModel{cfg: cfg, sub: pvcLoading}
}

type pvcDataMsg struct {
	data pvcData
	err  error
}

func (m pvcUIModel) loadCmd() tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		data, err := gatherPVCs(cfg)
		return pvcDataMsg{data: data, err: err}
	}
}

func (m pvcUIModel) update(msg tea.Msg) (pvcUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case pvcDataMsg:
		m.err = msg.err
		m.data = msg.data
		m.cursor = 0
		m.scroll = 0
		m.sub = pvcList

	case tea.KeyMsg:
		if m.sub != pvcList {
			break
		}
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
		case "r", "R":
			m.sub = pvcLoading
			return m, m.loadCmd()
		}
	}
	return m, nil
}

func (m pvcUIModel) visLines() int {
	v := m.height - 9
	if v < 1 {
		v = 1
	}
	return v
}

var (
	pvcTitleStyle  = lipgloss.NewStyle().Foreground(clrTitle).Bold(true)
	pvcHeaderStyle = lipgloss.NewStyle().Foreground(clrAccent).Bold(true)
	pvcDimStyle    = lipgloss.NewStyle().Foreground(clrDim)
	pvcMutedStyle  = lipgloss.NewStyle().Foreground(clrMuted)
	pvcGreenStyle  = lipgloss.NewStyle().Foreground(clrGreen)
	pvcAmberStyle  = lipgloss.NewStyle().Foreground(clrAmber)
	pvcRedStyle    = lipgloss.NewStyle().Foreground(clrRed)
	pvcBlueStyle   = lipgloss.NewStyle().Foreground(clrBlue)
	pvcCursorStyle = lipgloss.NewStyle().Foreground(clrAccent).Bold(true)
	pvcSelStyle    = lipgloss.NewStyle().Foreground(tui.ColorSelect)
)

func (m pvcUIModel) view() string {
	w := m.width
	if w < 80 {
		w = 80
	}

	// summary counts
	bound, pending, other := 0, 0, 0
	for _, r := range m.data.Rows {
		switch r.Status {
		case "Bound":
			bound++
		case "Pending":
			pending++
		default:
			other++
		}
	}

	title := pvcTitleStyle.Render("  💾  PVC Overview — " + m.cfg.ClusterName)
	border := pvcDimStyle.Render("  " + strings.Repeat("─", w-4))

	var lines []string
	lines = append(lines, "", title, border, "")

	switch m.sub {
	case pvcLoading:
		spin := lipgloss.NewStyle().Foreground(clrAccent).Bold(true).Render(
			spinnerFrames[m.spinFrame%len(spinnerFrames)])
		lines = append(lines, "  "+spin+"  "+pvcMutedStyle.Render("Loading PersistentVolumeClaims…"))

	case pvcList:
		if m.err != nil {
			lines = append(lines, "  "+pvcRedStyle.Render("Error: "+m.err.Error()))
			break
		}
		summary := pvcMutedStyle.Render(fmt.Sprintf("  %d PVCs  ·  ", len(m.data.Rows))) +
			pvcGreenStyle.Render(fmt.Sprintf("%d Bound", bound))
		if pending > 0 {
			summary += pvcMutedStyle.Render("  ·  ") + pvcAmberStyle.Render(fmt.Sprintf("%d Pending", pending))
		}
		if other > 0 {
			summary += pvcMutedStyle.Render("  ·  ") + pvcRedStyle.Render(fmt.Sprintf("%d other", other))
		}
		lines = append(lines, summary, "")
		if len(m.data.Rows) == 0 {
			lines = append(lines, "  "+pvcMutedStyle.Render("No PersistentVolumeClaims found."))
			break
		}
		lines = append(lines, m.renderTable(w)...)
	}

	for len(lines) < m.height-3 {
		lines = append(lines, "")
	}
	hint := pvcDimStyle.Render("  ↑↓ / j k  navigate    r refresh    esc back")
	lines = append(lines, border, hint)
	return strings.Join(lines, "\n")
}

func (m pvcUIModel) renderTable(w int) []string {
	const (
		colNS    = 16
		colName  = 26
		colSt    = 10
		colClass = 14
		colCap   = 10
		colMode  = 8
	)

	hdr := "  " +
		pvcHeaderStyle.Render(fmt.Sprintf("   %-*s", colNS, "NAMESPACE")) +
		pvcHeaderStyle.Render(fmt.Sprintf("%-*s", colName, "NAME")) +
		pvcHeaderStyle.Render(fmt.Sprintf("%-*s", colSt, "STATUS")) +
		pvcHeaderStyle.Render(fmt.Sprintf("%-*s", colClass, "STORAGECLASS")) +
		pvcHeaderStyle.Render(fmt.Sprintf("%-*s", colCap, "CAPACITY")) +
		pvcHeaderStyle.Render(fmt.Sprintf("%-*s", colMode, "MODE")) +
		pvcHeaderStyle.Render("VOLUME")

	var rows []string
	rows = append(rows, hdr)
	rows = append(rows, "  "+pvcDimStyle.Render(strings.Repeat("─", w-4)))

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
			cursor = pvcCursorStyle.Render("▶  ")
		}

		st := pvcMutedStyle
		if isCursor {
			st = pvcSelStyle
		}

		var statusCell string
		switch r.Status {
		case "Bound":
			statusCell = pvcGreenStyle.Render(fmt.Sprintf("%-*s", colSt, "● Bound"))
		case "Pending":
			statusCell = pvcAmberStyle.Render(fmt.Sprintf("%-*s", colSt, "○ Pending"))
		case "Released":
			statusCell = pvcAmberStyle.Render(fmt.Sprintf("%-*s", colSt, "◌ Released"))
		case "Lost":
			statusCell = pvcRedStyle.Render(fmt.Sprintf("%-*s", colSt, "✗ Lost"))
		default:
			statusCell = pvcDimStyle.Render(fmt.Sprintf("%-*s", colSt, r.Status))
		}

		pvName := strTrunc(r.PVName, 28)
		if pvName == "" {
			pvName = "—"
		}

		row := "  " + cursor +
			st.Render(fmt.Sprintf("%-*s", colNS, strTrunc(r.Namespace, colNS-1))) +
			st.Render(fmt.Sprintf("%-*s", colName, strTrunc(r.Name, colName-1))) +
			statusCell +
			pvcBlueStyle.Render(fmt.Sprintf("%-*s", colClass, strTrunc(r.StorageClass, colClass-1))) +
			st.Render(fmt.Sprintf("%-*s", colCap, r.Capacity)) +
			pvcDimStyle.Render(fmt.Sprintf("%-*s", colMode, r.AccessModes)) +
			pvcDimStyle.Render(pvName)

		rows = append(rows, row)
	}

	if len(m.data.Rows) > vis {
		rows = append(rows, pvcDimStyle.Render(fmt.Sprintf("  [%d–%d of %d]", start+1, end, len(m.data.Rows))))
	}
	return rows
}
