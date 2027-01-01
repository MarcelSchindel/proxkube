package ui

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// The colours of the Windows app and the website.
var (
	Violet = lipgloss.Color("#4a3fd0")
	Deep   = lipgloss.Color("#3b32b0")
	Soft   = lipgloss.Color("#cfcaff")
	Ink    = lipgloss.Color("#15103a")
	Back   = lipgloss.Color("#0d0a1f") // behind the pages
	Panel  = lipgloss.Color("#17132f") // dialogs
	Select = lipgloss.Color("#2a2460") // row under the cursor
	Line   = lipgloss.Color("#37305f")
	Text   = lipgloss.Color("#ece9ff")
	Dim    = lipgloss.Color("#9a93c4")
	White  = lipgloss.Color("#ffffff")
	Green  = lipgloss.Color("#5fe0a5")
	Amber  = lipgloss.Color("#ffc45c")
	Red    = lipgloss.Color("#ff8080")
	Blue   = lipgloss.Color("#7cc7ff")

	serverTop  = lipgloss.Color("#3b327f")
	serverDisk = lipgloss.Color("#4a4192")
)

// C colours text.
func C(c color.Color, s string) string { return Raw(c, T(s)) }

// B colours text and makes it bold.
func B(c color.Color, s string) string {
	return lipgloss.NewStyle().Foreground(c).Bold(true).Render(T(s))
}

// Chip is text on a coloured field.
func Chip(fg, bg color.Color, s string) string {
	return lipgloss.NewStyle().Foreground(fg).Background(bg).Bold(true).Render(" " + T(s) + " ")
}

// Width is the number of cells a text takes.
func Width(s string) int { return ansi.StringWidth(T(s)) }

// Cut shortens a text to w cells.
func Cut(s string, w int) string {
	if w <= 0 {
		return ""
	}
	return ansi.Truncate(T(s), w, "…")
}

// Pad cuts or fills a text to exactly w cells.
func Pad(s string, w int) string {
	s = Cut(s, w)
	return s + repeat(" ", max(0, w-Width(s)))
}

// Right is Pad with the text at the right.
func Right(s string, w int) string {
	s = Cut(s, w)
	return repeat(" ", max(0, w-Width(s))) + s
}

// Between puts two texts at the ends of a line.
func Between(left, right string, w int) string {
	r := Width(right)
	if r == 0 {
		return Cut(left, w)
	}
	return Pad(left, w-r-1) + " " + right
}

// Wrap breaks a text into lines of at most w cells.
func Wrap(s string, w int) []string { return wrap(T(s), w) }

// WrapRaw is Wrap for text that is not ours.
func WrapRaw(s string, w int) []string { return wrap(s, w) }

func wrap(s string, w int) []string {
	return strings.Split(ansi.Wrap(strings.ReplaceAll(s, "\t", "  "), max(w, 1), " /,"), "\n")
}

// State of a thing, shown as a coloured dot.
type State int

// The states.
const (
	OK State = iota
	Warn
	Bad
	Info
	Off
)

// Color of a state.
func (s State) Color() color.Color {
	return [...]color.Color{Green, Amber, Red, Blue, Dim}[s]
}

// Dot is the sign of a state. It also differs in shape: not everybody sees the
// difference between red and green.
func Dot(s State) string {
	return C(s.Color(), [...]string{"●", "▲", "✗", "●", "○"}[s])
}

// repeat is empty when there is no room.
func repeat(s string, n int) string { return strings.Repeat(s, max(n, 0)) }
