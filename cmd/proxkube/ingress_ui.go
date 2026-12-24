package main

import (
	"fmt"
	"strings"

	"github.com/MarcelSchindel/proxkube/internal/tui"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type ingressSubState int

const (
	ingressLoading ingressSubState = iota
	ingressList
)

type ingressUIModel struct {
	cfg        runtimeConfig
	sub        ingressSubState
	width      int
	height     int
	spinFrame  int
	data       ingressData
	cursor     int
	scroll     int
	err        error
	backToMenu bool
}

func newIngressUIModel(cfg runtimeConfig) ingressUIModel {
	return ingressUIModel{cfg: cfg, sub: ingressLoading}
}

type ingressDataMsg struct {
	data ingressData
	err  error
}

func (m ingressUIModel) loadCmd() tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		data, err := gatherIngresses(cfg)
		return ingressDataMsg{data: data, err: err}
	}
}

func (m ingressUIModel) update(msg tea.Msg) (ingressUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case ingressDataMsg:
		m.err = msg.err
		m.data = msg.data
		m.cursor = 0
		m.scroll = 0
		m.sub = ingressList

	case tea.KeyMsg:
		if m.sub == ingressList {
			return m.handleListKey(msg)
		}
	}
	return m, nil
}

func (m ingressUIModel) handleListKey(msg tea.KeyMsg) (ingressUIModel, tea.Cmd) {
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
		m.sub = ingressLoading
		return m, m.loadCmd()
	}
	return m, nil
}

func (m ingressUIModel) visLines() int {
	v := m.height - 9
	if v < 1 {
		v = 1
	}
	return v
}

var (
	ingTitleStyle  = lipgloss.NewStyle().Foreground(clrTitle).Bold(true)
	ingHeaderStyle = lipgloss.NewStyle().Foreground(clrAccent).Bold(true)
	ingDimStyle    = lipgloss.NewStyle().Foreground(clrDim)
	ingMutedStyle  = lipgloss.NewStyle().Foreground(clrMuted)
	ingGreenStyle  = lipgloss.NewStyle().Foreground(clrGreen)
	ingAmberStyle  = lipgloss.NewStyle().Foreground(clrAmber)
	ingRedStyle    = lipgloss.NewStyle().Foreground(clrRed)
	ingBlueStyle   = lipgloss.NewStyle().Foreground(clrBlue)
	ingCursorStyle = lipgloss.NewStyle().Foreground(clrAccent).Bold(true)
	ingSelStyle    = lipgloss.NewStyle().Foreground(tui.ColorSelect)
)

func (m ingressUIModel) view() string {
	w := m.width
	if w < 80 {
		w = 80
	}

	title := ingTitleStyle.Render("  🌐  Ingress Overview — " + m.cfg.ClusterName)
	border := ingDimStyle.Render("  " + strings.Repeat("─", w-4))

	var lines []string
	lines = append(lines, "", title, border, "")

	switch m.sub {
	case ingressLoading:
		spin := lipgloss.NewStyle().Foreground(clrAccent).Bold(true).Render(
			spinnerFrames[m.spinFrame%len(spinnerFrames)])
		lines = append(lines, "  "+spin+"  "+ingMutedStyle.Render("Loading Ingresses…"))

	case ingressList:
		if m.err != nil {
			lines = append(lines, "  "+ingRedStyle.Render("Error: "+m.err.Error()))
			break
		}
		if len(m.data.Rows) == 0 {
			lines = append(lines, "  "+ingMutedStyle.Render("No Ingresses found."))
			break
		}
		lines = append(lines, m.renderTable(w)...)
	}

	for len(lines) < m.height-3 {
		lines = append(lines, "")
	}
	hint := ingDimStyle.Render("  ↑↓ / j k  navigate    r refresh    esc back")
	if len(m.data.Rows) > m.visLines() {
		pct := 100 * m.cursor / len(m.data.Rows)
		hint += ingDimStyle.Render(fmt.Sprintf("    [%d%%]", pct))
	}
	lines = append(lines, border, hint)
	return strings.Join(lines, "\n")
}

func (m ingressUIModel) renderTable(w int) []string {
	const (
		colNS     = 16
		colName   = 22
		colHost   = 32
		colTLS    = 5
		colExpiry = 20
		// Row prefix is "  " + 3-char cursor slot, so headers need the same
		// 5-char indent to line up with the data columns beneath them.
		rowIndent = "     "
	)

	hdr := rowIndent +
		ingHeaderStyle.Render(fmt.Sprintf("%-*s", colNS, "NAMESPACE")) +
		ingHeaderStyle.Render(fmt.Sprintf("%-*s", colName, "NAME")) +
		ingHeaderStyle.Render(fmt.Sprintf("%-*s", colHost, "HOST")) +
		ingHeaderStyle.Render(fmt.Sprintf("%-*s", colTLS, "TLS")) +
		ingHeaderStyle.Render(fmt.Sprintf("%-*s", colExpiry, "CERT EXPIRY")) +
		ingHeaderStyle.Render("ISSUER")

	var rows []string
	rows = append(rows, hdr)
	rows = append(rows, "  "+ingDimStyle.Render(strings.Repeat("─", w-4)))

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
			cursor = ingCursorStyle.Render("▶  ")
		}

		st := ingMutedStyle
		if isCursor {
			st = ingSelStyle
		}

		ns := strTrunc(r.Namespace, colNS-1)
		name := strTrunc(r.Name, colName-1)
		host := strTrunc(r.Host, colHost-1)

		// Use narrow ASCII glyphs — ✓ / — are East-Asian-Ambiguous and render
		// as 2 cells in some terminals, shifting every column after TLS.
		tlsCell := ingDimStyle.Render("  -  ")
		if r.TLS {
			tlsCell = ingGreenStyle.Render("  Y  ")
		}

		expiryCell := ingDimStyle.Render(fmt.Sprintf("%-*s", colExpiry, "-"))
		issuerCell := ingDimStyle.Render("-")
		if r.CertKnown {
			expStr := r.CertExpiry.Local().Format("2006-01-02")
			expStyle := ingGreenStyle
			switch {
			case r.DaysLeft < 0:
				expStyle = ingRedStyle
				expStr = "EXPIRED"
			case r.DaysLeft < 10:
				expStyle = ingRedStyle
			case r.DaysLeft < 30:
				expStyle = ingAmberStyle
			}
			daysStr := fmt.Sprintf("(%dd)", r.DaysLeft)
			if r.DaysLeft < 0 {
				daysStr = ""
			}
			expiryCell = expStyle.Render(fmt.Sprintf("%-*s", colExpiry, expStr+" "+daysStr))
			issuerCell = ingBlueStyle.Render(strTrunc(r.Issuer, 24))
		}

		row := "  " + cursor +
			st.Render(fmt.Sprintf("%-*s", colNS, ns)) +
			st.Render(fmt.Sprintf("%-*s", colName, name)) +
			st.Render(fmt.Sprintf("%-*s", colHost, host)) +
			tlsCell +
			expiryCell +
			issuerCell

		rows = append(rows, row)
	}

	if len(m.data.Rows) > vis {
		rows = append(rows, ingDimStyle.Render(fmt.Sprintf("  [%d–%d of %d]", start+1, end, len(m.data.Rows))))
	}
	return rows
}
