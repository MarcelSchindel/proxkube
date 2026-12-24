// Package logo renders the proxkube ASCII logo with a cycling violet palette.
package logo

import (
	"github.com/MarcelSchindel/proxkube/internal/theme"
	"github.com/charmbracelet/lipgloss"
)

// Lines is the PROXKUBE wordmark in the "ANSI Shadow" figlet font — each row
// is padded to the same visible width (66 cells) so downstream centering and
// JoinVertical calls produce a rigid, perfectly-aligned block.
var Lines = []string{
	"██████╗ ██████╗  ██████╗ ██╗  ██╗██╗  ██╗██╗   ██╗██████╗ ███████╗",
	"██╔══██╗██╔══██╗██╔═══██╗╚██╗██╔╝██║ ██╔╝██║   ██║██╔══██╗██╔════╝",
	"██████╔╝██████╔╝██║   ██║ ╚███╔╝ █████╔╝ ██║   ██║██████╔╝█████╗  ",
	"██╔═══╝ ██╔══██╗██║   ██║ ██╔██╗ ██╔═██╗ ██║   ██║██╔══██╗██╔══╝  ",
	"██║     ██║  ██║╚██████╔╝██╔╝ ██╗██║  ██╗╚██████╔╝██████╔╝███████╗",
	"╚═╝     ╚═╝  ╚═╝ ╚═════╝ ╚═╝  ╚═╝╚═╝  ╚═╝ ╚═════╝ ╚═════╝ ╚══════╝",
}

// Render returns the logo colorized row-by-row from the celebration palette.
// Pass a tick count for animated color cycling.
func Render(tick int) string {
	palette := theme.CelebrationPalette
	styled := make([]string, len(Lines))
	for i, line := range Lines {
		c := palette[(i+tick)%len(palette)]
		styled[i] = lipgloss.NewStyle().
			Foreground(c).
			Bold(true).
			Render(line)
	}
	return lipgloss.JoinVertical(lipgloss.Left, styled...)
}
