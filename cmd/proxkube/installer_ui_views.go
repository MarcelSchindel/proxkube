package main

import (
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/core"

	installview "github.com/MarcelSchindel/proxkube/internal/views/install"
	"github.com/charmbracelet/lipgloss"
)

// installer_ui_views.go — View + celebration rendering.

func (m installerModel) View() string {
	if m.done {
		return m.celebrationView()
	}
	w := m.width
	if w < 80 {
		w = 80
	}
	h := m.height
	if h < 24 {
		h = 24
	}

	stepView := m.buildStepView(w, h)

	// Events panel below the step grid.
	stepLines := len(strings.Split(strings.TrimRight(stepView, "\n"), "\n"))
	evLines := h - stepLines - 3
	if evLines < 3 {
		evLines = 3
	}

	var sb strings.Builder
	sb.WriteString(stepView)
	m.renderEventsPanel(&sb, w, evLines)
	return sb.String()
}

// buildStepView constructs the step-grid portion of the installer view.
func (m installerModel) buildStepView(w, h int) string {
	steps := make([]installview.Step, len(m.steps))
	completed, running := 0, -1
	for i, s := range m.steps {
		emoji := stepEmoji(s.ID)
		if emoji == "  " || emoji == "" {
			emoji = "⚙ "
		}
		elStr := ""
		if s.Elapsed > 0 {
			elStr = s.Elapsed.Round(time.Second).String()
		}
		steps[i] = installview.Step{
			ID:      i + 1,
			Label:   padEmoji(emoji) + " " + s.Name,
			Timeout: elStr,
		}
		if s.Status == "done" {
			completed++
		}
		if s.Status == "running" {
			running = i
		}
	}
	elapsed := time.Duration(0)
	if !m.startedAt.IsZero() {
		elapsed = time.Since(m.startedAt).Round(time.Second)
	}
	vm := installview.New(steps)
	vm.Completed = completed
	vm.Running = running
	vm.Elapsed = elapsed.String()
	vm.Spinner.Frame = m.spinnerFrame
	if m.configPath != "" {
		vm.ClusterName = configBaseName(m.configPath)
	}
	vm.SetSize(w, h)
	return vm.View()
}

// renderEventsPanel writes the events panel (header + scrolled event lines) into sb.
func (m installerModel) renderEventsPanel(sb *strings.Builder, w, evLines int) {
	evHeader := lipgloss.NewStyle().Foreground(clrAccent).Bold(true).Render("  📋  EVENTS")
	scrollHint := lipgloss.NewStyle().Foreground(clrDim).Render("  ↑↓ scroll  G bottom")
	gap := w - visW(evHeader) - visW(scrollHint)
	if gap < 1 {
		gap = 1
	}
	sb.WriteString(evHeader + strings.Repeat(" ", gap) + scrollHint + "\n")
	sb.WriteString(lipgloss.NewStyle().Foreground(clrDim).Render(strings.Repeat("─", w)) + "\n")

	totalEv := len(m.events)
	start := m.eventOffset - evLines
	if start < 0 {
		start = 0
	}
	if start > totalEv-evLines {
		start = totalEv - evLines
	}
	if start < 0 {
		start = 0
	}
	end := start + evLines
	if end > totalEv {
		end = totalEv
	}

	shown := 0
	for i := start; i < end && shown < evLines; i++ {
		shown += m.renderOneEvent(sb, m.events[i], w, evLines-shown)
	}
	for shown < evLines {
		sb.WriteByte('\n')
		shown++
	}
}

// renderOneEvent writes a single event line (possibly multi-line for errors) and returns lines consumed.
func (m installerModel) renderOneEvent(sb *strings.Builder, ev string, w, remaining int) int {
	switch {
	case strings.HasPrefix(ev, "✗"):
		wrapped := strWrapLines(ev, w-3)
		shown := 0
		for j, wline := range wrapped {
			if shown >= remaining {
				break
			}
			prefix := "  "
			if j > 0 {
				prefix = "    "
			}
			sb.WriteString(prefix + lipgloss.NewStyle().Foreground(clrEvRed).Bold(true).Render(wline) + "\n")
			shown++
		}
		return shown
	case strings.HasPrefix(ev, "✓"):
		sb.WriteString("  " + lipgloss.NewStyle().Foreground(clrEvGreen).Render(strTrunc(ev, w-3)) + "\n")
	case strings.HasPrefix(ev, "▶"):
		sb.WriteString("  " + lipgloss.NewStyle().Foreground(clrEvAmber).Bold(true).Render(strTrunc(ev, w-3)) + "\n")
	case strings.HasPrefix(ev, "🎉"):
		sb.WriteString("  " + lipgloss.NewStyle().Foreground(clrGreen).Bold(true).Render(strTrunc(ev, w-3)) + "\n")
	default:
		sb.WriteString("  " + lipgloss.NewStyle().Foreground(clrGray).Render(strTrunc(ev, w-3)) + "\n")
	}
	return 1
}

// ── celebration view ──────────────────────────────────────────────────────────

func (m installerModel) celebrationView() string {
	w := m.width
	if w < 60 {
		w = 60
	}
	h := m.height
	if h < 20 {
		h = 20
	}

	// center a pre-rendered (possibly ANSI-coloured) string on screen width w.
	center := func(s string) string {
		pad := (w - visW(s)) / 2
		if pad < 0 {
			pad = 0
		}
		return strings.Repeat(" ", pad) + s
	}

	sty := func(clr lipgloss.Color, bold bool, s string) string {
		ls := lipgloss.NewStyle().Foreground(clr)
		if bold {
			ls = ls.Bold(true)
		}
		return ls.Render(s)
	}

	rev := m.celebrationReveal

	// ── build content rows (placeholders keep the block height constant) ──────
	var content []string

	// Logo: one line revealed per tick
	for i, line := range proxkubeLogoLines {
		if i >= rev {
			content = append(content, "") // placeholder — keeps layout stable
			continue
		}
		// colour wave: each line gets a different hue offset from the frame
		clr := celebrationPalette[(i+m.spinnerFrame/3)%len(celebrationPalette)]
		content = append(content, center(sty(clr, true, line)))
	}

	logoRows := len(proxkubeLogoLines)
	reveal := func(threshold int, rendered string) string {
		if rev > logoRows+threshold {
			return rendered
		}
		return ""
	}

	content = append(content, "") // blank spacer

	// ✅ Cluster Successfully Created!
	successLine := sty(clrGreen, true, "✅   Cluster Successfully Created!")
	content = append(content, center(reveal(1, successLine)))

	// cluster name · elapsed
	elapsed := time.Duration(0)
	if !m.startedAt.IsZero() {
		elapsed = time.Since(m.startedAt).Round(time.Second)
	}
	infoLine := sty(clrGray, false,
		fmt.Sprintf("cluster: %s   ·   ⏱  %s", configBaseName(m.configPath), elapsed))
	content = append(content, center(reveal(2, infoLine)))

	content = append(content, "") // blank spacer

	// export KUBECONFIG hint
	if m.kubeconfigPath != "" {
		exportLine := sty(clrGray, false, "run in your shell:  ") +
			sty(clrAccent, true, core.KubeconfigCommand(runtime.GOOS, m.kubeconfigPath))
		content = append(content, center(reveal(3, exportLine)))
	}

	content = append(content, "") // blank spacer

	// GitHub link
	ghLine := sty(clrAccent, false, "github.com/MarcelSchindel")
	content = append(content, center(reveal(4, ghLine)))

	content = append(content, "") // blank spacer

	// press any key
	exitLine := sty(clrDim, false, "— press any key to exit —")
	content = append(content, center(reveal(6, exitLine)))

	// ── vertical centering ────────────────────────────────────────────────────
	topPad := (h - len(content)) / 2
	if topPad < 0 {
		topPad = 0
	}
	var lines []string
	for range topPad {
		lines = append(lines, "")
	}
	return strings.Join(append(lines, content...), "\n")
}
