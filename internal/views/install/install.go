// Package installview renders the install pipeline — steps with spinner,
// checkmarks, and an overall progress bar.
// Callers (cmd/proxkube) drive the Completed / Running index as steps execute.
package installview

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/MarcelSchindel/proxkube/internal/components/progress"
	"github.com/MarcelSchindel/proxkube/internal/components/spinner"
	"github.com/MarcelSchindel/proxkube/internal/theme"
)

// Step is one install step shown in the pipeline grid.
type Step struct {
	ID      int
	Label   string
	Timeout string // human-readable, e.g. "15m"
}

// Model is the self-contained Bubbletea sub-model for the install pipeline view.
type Model struct {
	Steps       []Step
	Completed   int // number of steps fully done
	Running     int // index of the currently-running step (-1 = idle)
	Elapsed     string
	ClusterName string
	Spinner     spinner.Model
	w, h        int
}

// New returns an idle install view with the given steps.
func New(steps []Step) Model {
	return Model{
		Steps:   steps,
		Running: -1,
		Elapsed: "0m00s",
		Spinner: spinner.New(),
	}
}

func (m *Model) SetSize(w, h int) { m.w, m.h = w, h }

func (m Model) View() string {
	width := m.w
	if width <= 0 {
		width = 160
	}

	cluster := m.ClusterName
	if cluster == "" {
		cluster = "homelab"
	}

	var b strings.Builder

	title := lipgloss.NewStyle().Foreground(theme.Accent).Bold(true).Render("Installing cluster") +
		lipgloss.NewStyle().Foreground(theme.FgDim).Render("   "+cluster)
	right := lipgloss.NewStyle().Foreground(theme.FgDim).Render(fmt.Sprintf(
		"step %d / %d    elapsed ",
		clamp(m.Completed+1, 0, len(m.Steps)), len(m.Steps))) +
		lipgloss.NewStyle().Foreground(theme.Fg).Render(m.Elapsed)

	pad := width - lipgloss.Width(title) - lipgloss.Width(right)
	if pad < 1 {
		pad = 1
	}
	b.WriteString(title + strings.Repeat(" ", pad) + right + "\n")
	b.WriteString(lipgloss.NewStyle().Foreground(theme.Border).Render(strings.Repeat("─", width)))
	b.WriteString("\n\n")

	pct := 0.0
	if len(m.Steps) > 0 {
		pct = float64(m.Completed) / float64(len(m.Steps))
	}
	b.WriteString(progress.BarWithPct(pct, width-10) + "\n\n")

	// Two-column step layout
	half := (len(m.Steps) + 1) / 2
	leftCol, rightCol := []string{}, []string{}
	for i, s := range m.Steps {
		line := m.renderStep(i, s)
		if i < half {
			leftCol = append(leftCol, line)
		} else {
			rightCol = append(rightCol, line)
		}
	}
	for i := 0; i < half; i++ {
		l := leftCol[i]
		r := ""
		if i < len(rightCol) {
			r = rightCol[i]
		}
		b.WriteString(lipgloss.JoinHorizontal(lipgloss.Top,
			lipgloss.NewStyle().Width(width/2).Render(l),
			lipgloss.NewStyle().Width(width/2).Render(r)))
		b.WriteString("\n")
	}

	return b.String()
}

func (m Model) renderStep(i int, s Step) string {
	isDone := i < m.Completed
	isRunning := m.Running >= 0 && i == m.Running && i >= m.Completed

	var iconStr string
	switch {
	case isDone:
		iconStr = lipgloss.NewStyle().Foreground(theme.Ok).Render("✓")
	case isRunning:
		iconStr = m.Spinner.View()
	default:
		iconStr = lipgloss.NewStyle().Foreground(theme.Dim).Render("·")
	}

	num := lipgloss.NewStyle().Foreground(theme.FgDim).Width(4).Render(fmt.Sprintf("%02d", s.ID))
	labelColor := theme.FgMuted
	if isRunning {
		labelColor = theme.Fg
	}
	labelSty := lipgloss.NewStyle().Foreground(labelColor)
	if isRunning {
		labelSty = labelSty.Bold(true)
	}
	label := labelSty.Render(s.Label)
	timeout := lipgloss.NewStyle().Foreground(theme.FgDim).Align(lipgloss.Right).Width(8).Render(s.Timeout)

	line := fmt.Sprintf(" %s  %s%s  %s", iconStr, num, label, timeout)
	if isRunning {
		return lipgloss.NewStyle().Background(theme.BgAlt).
			Border(lipgloss.Border{Left: "▌"}).BorderLeft(true).
			BorderForeground(theme.Accent).Render(line)
	}
	return line
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
