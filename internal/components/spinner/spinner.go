// Package spinner provides a braille-frame spinner for the proxkube violet theme.
package spinner

import (
	"github.com/MarcelSchindel/proxkube/internal/theme"
	"github.com/charmbracelet/lipgloss"
)

// Braille is the 10-frame braille sequence used throughout the TUI.
var Braille = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// Model is a simple frame-counter spinner that doesn't require bubbles.
// Increment Frame on each tick; call View() to get the current glyph.
type Model struct {
	Frame  int
	frames []string
	style  lipgloss.Style
}

// New returns a pre-styled braille spinner in the accent color.
func New() Model {
	return Model{
		frames: Braille,
		style:  lipgloss.NewStyle().Foreground(theme.Accent).Bold(true),
	}
}

// View returns the current spinner glyph.
func (m Model) View() string {
	return m.style.Render(m.frames[m.Frame%len(m.frames)])
}
