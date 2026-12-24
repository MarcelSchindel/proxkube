package main

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// ── sub-states ────────────────────────────────────────────────────────────────

type costSubState int

const (
	costLoading costSubState = iota
	costViewing
)

// ── model ─────────────────────────────────────────────────────────────────────

type costUIModel struct {
	cfg        runtimeConfig
	sub        costSubState
	width      int
	height     int
	spinFrame  int
	data       clusterCostData
	scroll     int
	err        error
	backToMenu bool
}

func newCostUIModel(cfg runtimeConfig) costUIModel {
	return costUIModel{cfg: cfg, sub: costLoading}
}

// ── messages ──────────────────────────────────────────────────────────────────

type costDataMsg struct {
	data clusterCostData
	err  error
}

// ── commands ──────────────────────────────────────────────────────────────────

func (m costUIModel) loadCmd() tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		data, err := gatherClusterCost(cfg)
		return costDataMsg{data: data, err: err}
	}
}

// ── update ────────────────────────────────────────────────────────────────────

func (m costUIModel) update(msg tea.Msg) (costUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case costDataMsg:
		m.err = msg.err
		m.data = msg.data
		m.sub = costViewing
		m.scroll = 0

	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "q", "esc", "backspace":
			m.backToMenu = true
		case "r", "R":
			m.sub = costLoading
			return m, m.loadCmd()
		case "up", "k":
			if m.scroll > 0 {
				m.scroll--
			}
		case "down", "j":
			maxScroll := len(m.data.Rows) - m.visLines()
			if maxScroll < 0 {
				maxScroll = 0
			}
			if m.scroll < maxScroll {
				m.scroll++
			}
		}
	}
	return m, nil
}

// ── view ──────────────────────────────────────────────────────────────────────

var (
	costTitleStyle  = lipgloss.NewStyle().Foreground(clrTitle).Bold(true)
	costHeaderStyle = lipgloss.NewStyle().Foreground(clrAccent).Bold(true)
	costDimStyle    = lipgloss.NewStyle().Foreground(clrDim)
	costMutedStyle  = lipgloss.NewStyle().Foreground(clrMuted)
	costGreenStyle  = lipgloss.NewStyle().Foreground(clrGreen)
	costAmberStyle  = lipgloss.NewStyle().Foreground(clrAmber)
	costRedStyle    = lipgloss.NewStyle().Foreground(clrRed)
)

func (m costUIModel) visLines() int {
	v := m.height - 10
	if v < 1 {
		v = 1
	}
	return v
}

func (m costUIModel) view() string {
	w := m.width
	if w < 80 {
		w = 80
	}
	h := m.height
	if h < 20 {
		h = 20
	}

	var lines []string

	header := costTitleStyle.Render("  ⚡  Cluster Cost — " + m.cfg.ClusterName)
	border := costDimStyle.Render("  " + strings.Repeat("─", w-4))
	hint := costMutedStyle.Render("  r refresh    ↑↓ scroll    esc back")

	lines = append(lines, "", header, border, "")

	switch m.sub {
	case costLoading:
		spin := lipgloss.NewStyle().Foreground(clrAccent).Bold(true).Render(
			spinnerFrames[m.spinFrame%len(spinnerFrames)])
		lines = append(lines, "  "+spin+"  "+costMutedStyle.Render("Fetching Proxmox resource usage…"))

	case costViewing:
		if m.err != nil {
			lines = append(lines, "  "+costRedStyle.Render("Error: "+m.err.Error()))
		} else {
			lines = append(lines, m.renderTable(w)...)
		}
	}

	// bottom
	for len(lines) < h-2 {
		lines = append(lines, "")
	}
	lines = append(lines, border, "  "+hint)

	return strings.Join(lines, "\n")
}

// padRight pads a (possibly ANSI-styled) string to the given visible width.
func padRight(s string, width int) string {
	pad := width - visW(s)
	if pad <= 0 {
		return s
	}
	return s + strings.Repeat(" ", pad)
}

func (m costUIModel) renderTable(w int) []string {
	const barW = 8

	// column widths (visible characters only)
	colRole := 8
	colName := 22
	colStatus := 11
	colCPU := 13
	colMem := 24

	hdrRow := "  " +
		costHeaderStyle.Render(padRight("ROLE", colRole)) +
		costHeaderStyle.Render(padRight("NAME", colName)) +
		costHeaderStyle.Render(padRight("STATUS", colStatus)) +
		costHeaderStyle.Render(padRight("CPU", colCPU)) +
		costHeaderStyle.Render(padRight("MEMORY", colMem)) +
		costHeaderStyle.Render("DISK")

	var rows []string
	rows = append(rows, hdrRow)
	rows = append(rows, "  "+costDimStyle.Render(strings.Repeat("─", w-4)))

	var totalMemUsed, totalMemMax, totalDiskUsed, totalDiskMax uint64
	var anyDiskKnown bool
	for _, r := range m.data.Rows {
		totalMemUsed += r.MemUsed
		totalMemMax += r.MemMax
		totalDiskMax += r.DiskMax
		if r.DiskKnown {
			totalDiskUsed += r.DiskUsed
			anyDiskKnown = true
		}
	}

	vis := m.visLines()
	start := m.scroll
	end := start + vis
	if end > len(m.data.Rows) {
		end = len(m.data.Rows)
	}

	for _, r := range m.data.Rows[start:end] {
		rows = append(rows, renderCostRow(r, colRole, colName, colStatus, colCPU, colMem, barW))
	}

	// totals
	rows = append(rows, "  "+costDimStyle.Render(strings.Repeat("─", w-4)))

	totalMem := "—"
	if totalMemMax > 0 {
		totalMem = fmt.Sprintf("%s / %s", fmtBytes(totalMemUsed), fmtBytes(totalMemMax))
	}
	totalDisk := "—"
	if anyDiskKnown && totalDiskMax > 0 {
		totalDisk = fmt.Sprintf("%s / %s", fmtBytes(totalDiskUsed), fmtBytes(totalDiskMax))
	} else if totalDiskMax > 0 {
		totalDisk = fmtBytes(totalDiskMax)
	}

	totalsRow := "  " +
		padRight("", colRole) +
		padRight(costHeaderStyle.Render("TOTAL"), colName) +
		padRight("", colStatus) +
		padRight("", colCPU) +
		padRight(costHeaderStyle.Render(totalMem), colMem) +
		costHeaderStyle.Render(totalDisk)
	rows = append(rows, totalsRow)

	if len(m.data.Rows) > vis {
		rows = append(rows, costDimStyle.Render(fmt.Sprintf("  [%d–%d of %d]", start+1, end, len(m.data.Rows))))
	}

	return rows
}

// renderCostRow renders a single cost-table data row including role, name,
// status, CPU, memory, and disk cells.
func renderCostRow(r vmCostRow, colRole, colName, colStatus, colCPU, colMem, barW int) string {
	roleStyle := costMutedStyle
	switch r.Role {
	case "CP":
		roleStyle = lipgloss.NewStyle().Foreground(clrAccent)
	case "Worker":
		roleStyle = lipgloss.NewStyle().Foreground(clrBlue)
	case "LB":
		roleStyle = lipgloss.NewStyle().Foreground(clrAmber)
	}

	roleCell := padRight(roleStyle.Render(r.Role), colRole)
	nameCell := padRight(costMutedStyle.Render(strTrunc(r.Name, colName-2)), colName)

	var statusCell string
	switch r.Status {
	case "running":
		statusCell = padRight(costGreenStyle.Render("● running"), colStatus)
	case "stopped":
		statusCell = padRight(costAmberStyle.Render("○ stopped"), colStatus)
	case "error":
		statusCell = padRight(costRedStyle.Render("✗ error"), colStatus)
	default:
		statusCell = padRight(costMutedStyle.Render(r.Status), colStatus)
	}

	if r.Err != nil {
		return "  " + roleCell + nameCell + statusCell + costRedStyle.Render(r.Err.Error())
	}

	cpuText := fmt.Sprintf("%5.1f%%", r.CPUPct)
	cpuBar := "  " + renderColorBar(r.CPUPct/100, barW)
	cpuCell := padRight(costMutedStyle.Render(cpuText)+cpuBar, colCPU)

	memCell := padRight(costDimStyle.Render("—"), colMem)
	if r.MemMax > 0 {
		ratio := float64(r.MemUsed) / float64(r.MemMax)
		memText := fmt.Sprintf("%s/%s", fmtBytes(r.MemUsed), fmtBytes(r.MemMax))
		memCell = padRight(costMutedStyle.Render(memText)+"  "+renderColorBar(ratio, barW), colMem)
	}

	diskCell := costDimStyle.Render("—")
	if r.DiskKnown {
		ratio := float64(r.DiskUsed) / float64(r.DiskMax)
		diskText := fmt.Sprintf("%s/%s", fmtBytes(r.DiskUsed), fmtBytes(r.DiskMax))
		diskCell = costMutedStyle.Render(diskText) + "  " + renderColorBar(ratio, barW)
	} else if r.DiskMax > 0 {
		diskCell = costDimStyle.Render(fmtBytes(r.DiskMax))
	}

	return "  " + roleCell + nameCell + statusCell + cpuCell + memCell + diskCell
}

func renderColorBar(ratio float64, width int) string {
	if ratio < 0 {
		ratio = 0
	}
	if ratio > 1 {
		ratio = 1
	}
	filled := int(ratio * float64(width))
	var clr lipgloss.Color
	switch {
	case ratio >= 0.85:
		clr = clrRed
	case ratio >= 0.65:
		clr = clrAmber
	default:
		clr = clrGreen
	}
	bar := lipgloss.NewStyle().Foreground(clr).Render(strings.Repeat("█", filled)) +
		costDimStyle.Render(strings.Repeat("░", width-filled))
	return bar
}
