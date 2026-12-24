package tui

import "github.com/charmbracelet/lipgloss"

// Ready-to-use lipgloss styles for the most common proxkube UI patterns.
// All are built atop the palette in palette.go.  Prefer these over ad-hoc
// lipgloss.NewStyle() calls inside _ui.go files so a palette change in one
// place propagates everywhere.

var (
	// Status glyphs / cells.
	StyleSuccess = lipgloss.NewStyle().Foreground(ColorSuccess).Bold(true)
	StyleWarn    = lipgloss.NewStyle().Foreground(ColorWarn).Bold(true)
	StyleDanger  = lipgloss.NewStyle().Foreground(ColorDanger).Bold(true)
	StyleHint    = lipgloss.NewStyle().Foreground(ColorHint)
	StyleInfo    = lipgloss.NewStyle().Foreground(ColorInfo)

	// Text tiers.
	StyleText      = lipgloss.NewStyle().Foreground(ColorText)
	StyleTextSoft  = lipgloss.NewStyle().Foreground(ColorTextSoft)
	StyleTextMuted = lipgloss.NewStyle().Foreground(ColorTextMuted)
	StyleDim       = lipgloss.NewStyle().Foreground(ColorDim)
	StyleDisabled  = lipgloss.NewStyle().Foreground(ColorDisabled)

	// Selections / cursors.
	StyleCursor   = lipgloss.NewStyle().Foreground(ColorAccent).Bold(true)
	StyleSelected = lipgloss.NewStyle().Foreground(ColorSelect)

	// Structural.
	StyleBorder = lipgloss.NewStyle().Foreground(ColorBorder)
	StyleHeader = lipgloss.NewStyle().Foreground(ColorAccent).Bold(true)
)
