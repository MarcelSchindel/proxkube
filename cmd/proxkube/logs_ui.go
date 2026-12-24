package main

import (
	"fmt"
	"strings"

	"github.com/MarcelSchindel/proxkube/internal/tui"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// ─── sub-states ───────────────────────────────────────────────────────────────

type logsSubState int

const (
	logsSubLoading  logsSubState = iota // fetching installed addon list from cluster
	logsSubList                         // addon picker
	logsSubFetching                     // fetching log lines
	logsSubOutput                       // scrollable log view
)

// ─── messages ─────────────────────────────────────────────────────────────────

type logsListReadyMsg struct {
	addons []string
	err    error
}

type logsFetchedMsg struct {
	addon string
	lines []string
	err   error
}

// ─── model ────────────────────────────────────────────────────────────────────

type logsUIModel struct {
	cfg       runtimeConfig
	width     int
	height    int
	spinFrame int

	backToMenu bool
	sub        logsSubState

	// list sub-state
	addons []string
	cursor int
	scroll int

	// output sub-state
	selected  string
	outLines  []string
	outScroll int
	outErr    error
}

func newLogsUIModel(cfg runtimeConfig) logsUIModel {
	return logsUIModel{cfg: cfg, sub: logsSubLoading}
}

// loadCmd fetches the list of installed addons that have a log selector.
func (l logsUIModel) loadCmd() tea.Cmd {
	cfg := l.cfg
	return func() tea.Msg {
		rows, err := fetchAddonStatus(cfg)
		if err != nil {
			return logsListReadyMsg{err: err}
		}
		var addons []string
		for _, r := range rows {
			if r.Status == "installed" {
				if _, ok := addonLogSelector(r.Name); ok {
					addons = append(addons, r.Name)
				}
			}
		}
		return logsListReadyMsg{addons: addons}
	}
}

// fetchCmd captures the last N log lines for the given addon.
func (l logsUIModel) fetchCmd(addon string) tea.Cmd {
	cfg := l.cfg
	return func() tea.Msg {
		lines, err := runLogsCapture(cfg, addon, 200)
		return logsFetchedMsg{addon: addon, lines: lines, err: err}
	}
}

// ─── update ───────────────────────────────────────────────────────────────────

func (l logsUIModel) update(msg tea.Msg) (logsUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case logsListReadyMsg:
		if msg.err != nil {
			l.outLines = []string{"error loading addon list: " + msg.err.Error()}
			l.selected = "error"
			l.outScroll = 0
			l.sub = logsSubOutput
			return l, nil
		}
		l.addons = msg.addons
		l.cursor = 0
		l.scroll = 0
		l.sub = logsSubList
		return l, nil

	case logsFetchedMsg:
		l.selected = msg.addon
		l.outLines = msg.lines
		l.outErr = msg.err
		// Start scrolled to the bottom so the most recent lines are visible.
		l.outScroll = len(msg.lines)
		l.sub = logsSubOutput
		return l, nil

	case tea.KeyMsg:
		switch l.sub {
		case logsSubList:
			return l.updateList(msg)
		case logsSubOutput:
			return l.updateOutput(msg)
		}
	}
	return l, nil
}

func (l logsUIModel) updateList(msg tea.KeyMsg) (logsUIModel, tea.Cmd) {
	n := len(l.addons)
	vis := l.listVisLines()
	switch msg.String() {
	case "ctrl+c", "q", "esc":
		l.backToMenu = true
		return l, nil
	case "up", "k":
		if l.cursor > 0 {
			l.cursor--
		}
		if l.cursor < l.scroll {
			l.scroll = l.cursor
		}
	case "down", "j":
		if l.cursor < n-1 {
			l.cursor++
		}
		if l.cursor >= l.scroll+vis {
			l.scroll = l.cursor - vis + 1
		}
	case "enter", " ":
		if n == 0 {
			break
		}
		addon := l.addons[l.cursor]
		l.selected = addon
		l.sub = logsSubFetching
		return l, l.fetchCmd(addon)
	}
	return l, nil
}

func (l logsUIModel) updateOutput(msg tea.KeyMsg) (logsUIModel, tea.Cmd) {
	vis := l.outputVisLines()
	total := len(l.outLines)
	maxScroll := total - vis
	if maxScroll < 0 {
		maxScroll = 0
	}
	switch msg.String() {
	case "ctrl+c", "q", "esc":
		l.sub = logsSubList
		l.outLines = nil
		l.outScroll = 0
		l.outErr = nil
	case "r":
		if l.selected != "" && l.selected != "error" {
			l.sub = logsSubFetching
			return l, l.fetchCmd(l.selected)
		}
	case "up", "k":
		if l.outScroll > 0 {
			l.outScroll--
		}
	case "down", "j":
		if l.outScroll < maxScroll {
			l.outScroll++
		}
	case "g", "home":
		l.outScroll = 0
	case "G", "end":
		l.outScroll = maxScroll
	case "pgup":
		l.outScroll -= vis
		if l.outScroll < 0 {
			l.outScroll = 0
		}
	case "pgdown":
		l.outScroll += vis
		if l.outScroll > maxScroll {
			l.outScroll = maxScroll
		}
	}
	return l, nil
}

// ─── helpers ──────────────────────────────────────────────────────────────────

func (l logsUIModel) listVisLines() int {
	h := l.height
	if h < 10 {
		h = 10
	}
	v := h - 6 // 3 header rows + 2 footer rows + 1 spacer
	if v < 1 {
		v = 1
	}
	return v
}

func (l logsUIModel) outputVisLines() int {
	h := l.height
	if h < 10 {
		h = 10
	}
	v := h - 5 // 2 header + 1 blank + 1 blank + 1 footer
	if v < 1 {
		v = 1
	}
	return v
}

// ─── styles ───────────────────────────────────────────────────────────────────

var (
	logsHeaderStyle = lipgloss.NewStyle().Foreground(tui.ColorAccent).Bold(true)
	logsBorderStyle = lipgloss.NewStyle().Foreground(tui.ColorBorder)
	logsCursorStyle = lipgloss.NewStyle().Foreground(tui.ColorAccent).Bold(true)
	logsItemStyle   = lipgloss.NewStyle().Foreground(tui.ColorTextSoft)
	logsHintStyle   = lipgloss.NewStyle().Foreground(tui.ColorHint)
	logsLineStyle   = lipgloss.NewStyle().Foreground(tui.ColorText)
	logsScrollStyle = lipgloss.NewStyle().Foreground(tui.ColorDim)
	logsErrStyle    = lipgloss.NewStyle().Foreground(tui.ColorDanger)
	logsSpinStyle   = lipgloss.NewStyle().Foreground(tui.ColorAccent).Bold(true)
)

// ─── view ─────────────────────────────────────────────────────────────────────

func (l logsUIModel) view() string {
	switch l.sub {
	case logsSubLoading:
		return l.viewLoading("Loading installed addons…")
	case logsSubList:
		return l.viewList()
	case logsSubFetching:
		return l.viewLoading("Fetching logs for " + l.selected + "…")
	case logsSubOutput:
		return l.viewOutput()
	}
	return ""
}

func (l logsUIModel) viewLoading(label string) string {
	w := l.width
	if w < 80 {
		w = 80
	}
	h := l.height
	if h < 10 {
		h = 10
	}
	frame := logsSpinStyle.Render(spinnerFrames[l.spinFrame%len(spinnerFrames)])
	text := logsItemStyle.Render("  " + label)
	line := frame + text
	pad := (w - visW(line)) / 2
	if pad < 0 {
		pad = 0
	}
	centered := strings.Repeat(" ", pad) + line
	topPad := (h - 1) / 2
	var sb strings.Builder
	for i := 0; i < topPad; i++ {
		sb.WriteByte('\n')
	}
	sb.WriteString(centered)
	return sb.String()
}

func (l logsUIModel) viewList() string {
	w := l.width
	if w < 80 {
		w = 80
	}
	h := l.height
	if h < 10 {
		h = 10
	}
	inner := w - 4
	vis := l.listVisLines()
	n := len(l.addons)

	var sb strings.Builder
	sb.WriteString("  " + logsHeaderStyle.Render("Logs — select an addon") + "\n")
	sb.WriteString(logsBorderStyle.Render("  "+strings.Repeat("─", inner)) + "\n")
	sb.WriteByte('\n')

	if n == 0 {
		sb.WriteString("  " + logsItemStyle.Render("No installed addons with log support found.") + "\n")
		for i := 1; i < vis; i++ {
			sb.WriteByte('\n')
		}
	} else {
		end := l.scroll + vis
		if end > n {
			end = n
		}
		shown := 0
		for i := l.scroll; i < end; i++ {
			addon := l.addons[i]
			if i == l.cursor {
				sb.WriteString("  " + logsCursorStyle.Render("▶  "+addon) + "\n")
			} else {
				sb.WriteString("  " + logsItemStyle.Render("   "+addon) + "\n")
			}
			shown++
		}
		for shown < vis {
			sb.WriteByte('\n')
			shown++
		}
	}

	sb.WriteByte('\n')
	sb.WriteString("  " + logsHintStyle.Render("↑ ↓  navigate    enter  view logs    q / esc  back") + "\n")

	// Vertically center the block.
	content := sb.String()
	lines := strings.Count(content, "\n")
	topPad := (h - lines) / 2
	if topPad < 1 {
		topPad = 1
	}
	var out strings.Builder
	for i := 0; i < topPad; i++ {
		out.WriteByte('\n')
	}
	out.WriteString(content)
	return out.String()
}

func (l logsUIModel) viewOutput() string {
	w := l.width
	if w < 80 {
		w = 80
	}
	h := l.height
	if h < 10 {
		h = 10
	}
	inner := w - 4
	vis := l.outputVisLines()
	total := len(l.outLines)

	maxScroll := total - vis
	if maxScroll < 0 {
		maxScroll = 0
	}
	scroll := l.outScroll
	if scroll > maxScroll {
		scroll = maxScroll
	}

	scrollInfo := fmt.Sprintf("[%d/%d]", scroll+1, total)
	titleText := logsHeaderStyle.Render("Logs: " + l.selected)
	infoText := logsScrollStyle.Render(scrollInfo)
	gap := inner - visW(titleText) - visW(infoText) - 2
	if gap < 1 {
		gap = 1
	}
	header := "  " + titleText + strings.Repeat(" ", gap) + infoText
	divider := logsBorderStyle.Render("  " + strings.Repeat("─", inner))

	end := scroll + vis
	if end > total {
		end = total
	}
	visibleLines := l.outLines[scroll:end]

	var errBadge string
	if l.outErr != nil {
		errBadge = "\n  " + logsErrStyle.Render("error: "+l.outErr.Error())
	}

	hint := logsHintStyle.Render("esc  back    ↑↓ / j k  scroll    g G  top/bottom    PgUp PgDn  page    r  refresh")

	contentRows := 3 + vis + 2
	topPad := (h - contentRows) / 2
	if topPad < 1 {
		topPad = 1
	}
	var sb strings.Builder
	for i := 0; i < topPad; i++ {
		sb.WriteByte('\n')
	}
	sb.WriteString(header + "\n")
	sb.WriteString(divider + "\n")
	sb.WriteByte('\n')
	for _, line := range visibleLines {
		line = strings.TrimRight(line, "\r")
		sb.WriteString("  " + logsLineStyle.Render(line) + "\n")
	}
	for i := len(visibleLines); i < vis; i++ {
		sb.WriteByte('\n')
	}
	if errBadge != "" {
		sb.WriteString(errBadge + "\n")
	} else {
		sb.WriteByte('\n')
	}
	sb.WriteString("  " + hint + "\n")
	return sb.String()
}
