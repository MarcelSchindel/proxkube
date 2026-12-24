// Package menu renders shared menu row and hint-strip primitives.
package menu

import (
	"strings"

	"github.com/MarcelSchindel/proxkube/internal/theme"
	"github.com/charmbracelet/lipgloss"
)

// Row renders a single menu entry row.
//   - cursor: show the "▶" selection marker
//   - category: render label in AccentBold (category/group header coloring)
//   - disabled: mute everything
//   - arrow: append a " →" after the description (indicates drill-down)
func Row(cursor, category, disabled, arrow bool, label, desc string, labelWidth int) string {
	if labelWidth <= 0 {
		labelWidth = 22
	}

	prefix := "  "
	if cursor {
		prefix = lipgloss.NewStyle().Foreground(theme.Accent).Bold(true).Render("▶ ")
	}

	labelStyle := lipgloss.NewStyle()
	switch {
	case disabled:
		labelStyle = labelStyle.Foreground(theme.Disabled)
	case cursor:
		labelStyle = labelStyle.Foreground(theme.Accent).Bold(true)
	case category:
		labelStyle = labelStyle.Foreground(theme.AccentBold).Bold(true)
	default:
		labelStyle = labelStyle.Foreground(theme.FgSoft)
	}
	labelStyle = labelStyle.Width(labelWidth)

	descStyle := lipgloss.NewStyle()
	switch {
	case disabled:
		descStyle = descStyle.Foreground(theme.Disabled)
	case cursor:
		descStyle = descStyle.Foreground(theme.AccentDim)
	default:
		descStyle = descStyle.Foreground(theme.Dim)
	}

	row := prefix + "  " + labelStyle.Render(label) + "   " + descStyle.Render(desc)
	if arrow {
		arrowColor := theme.Dim
		if cursor {
			arrowColor = theme.Accent
		}
		row += lipgloss.NewStyle().Foreground(arrowColor).Render(" →")
	}
	return row
}

// Separator renders a horizontal rule.
func Separator(width int) string {
	return lipgloss.NewStyle().Foreground(theme.Border).Render(strings.Repeat("─", width))
}

// KeyHint renders the footer hint strip. Pairs come in (key, desc, key, desc, ...).
func KeyHint(pairs ...string) string {
	out := []string{}
	for i := 0; i < len(pairs); i += 2 {
		k := lipgloss.NewStyle().Foreground(theme.FgSoft).Bold(true).Render(pairs[i])
		var d string
		if i+1 < len(pairs) {
			d = lipgloss.NewStyle().Foreground(theme.Hint).Render(pairs[i+1])
		}
		out = append(out, k+" "+d)
	}
	return strings.Join(out, "    ")
}
