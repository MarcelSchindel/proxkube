// Package progress renders a block-character progress bar in the proxkube style.
package progress

import (
	"fmt"

	"github.com/MarcelSchindel/proxkube/internal/theme"
	"github.com/charmbracelet/lipgloss"
)

// Bar draws a solid progress bar using █/░ with the deep-indigo fill color.
// value ∈ [0,1]; width is in cells.
func Bar(value float64, width int) string {
	if value < 0 {
		value = 0
	}
	if value > 1 {
		value = 1
	}
	filled := int(float64(width)*value + 0.5)
	if filled > width {
		filled = width
	}
	fill := ""
	for i := 0; i < filled; i++ {
		fill += "█"
	}
	rest := ""
	for i := 0; i < width-filled; i++ {
		rest += "░"
	}
	return lipgloss.NewStyle().Foreground(theme.AccentDeep).Render(fill) +
		lipgloss.NewStyle().Foreground(theme.PanelDim).Render(rest)
}

// BarWithPct draws the bar plus a trailing percentage label.
func BarWithPct(value float64, width int) string {
	pct := lipgloss.NewStyle().
		Foreground(theme.FgMuted).
		Render(fmt.Sprintf("  %3d%%", int(value*100+0.5)))
	return Bar(value, width) + pct
}
