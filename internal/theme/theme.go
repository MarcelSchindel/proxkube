package theme

import "github.com/charmbracelet/lipgloss"

// Palette — violet/indigo dark theme.
var (
	// Background tiers
	Bg      = lipgloss.Color("#0A0A12")
	BgPanel = lipgloss.Color("#141327")
	BgAlt   = lipgloss.Color("#1A1A35")
	BgDeep  = lipgloss.Color("#05050C")

	// Primary accents
	Accent     = lipgloss.Color("#A78BFA") // violet — cursors, primary actions
	AccentDim  = lipgloss.Color("#818CF8") // dim violet — descriptions
	AccentDeep = lipgloss.Color("#6366F1") // deep indigo — config labels
	AccentBold = lipgloss.Color("#6D28D9") // bold purple — category labels

	// Structural
	Border    = lipgloss.Color("#312E81") // indigo border
	BorderDim = lipgloss.Color("#1E1B4B") // dim border
	PanelDim  = lipgloss.Color("#1E1B4B")

	// Text tiers
	Fg       = lipgloss.Color("#E2E8F0")
	FgSoft   = lipgloss.Color("#CBD5E1")
	FgMuted  = lipgloss.Color("#9CA3AF")
	FgDim    = lipgloss.Color("#6B7280")
	FgDimmer = lipgloss.Color("#4B5563")
	FgBright = lipgloss.Color("#F8FAFC")
	Disabled = lipgloss.Color("#334155")
	Dim      = lipgloss.Color("#475569")

	// Semantic
	Ok     = lipgloss.Color("#34D399")
	Warn   = lipgloss.Color("#FBBF24")
	Err    = lipgloss.Color("#F87171")
	Info   = lipgloss.Color("#60A5FA")
	Hint   = lipgloss.Color("#4F46E5")
	Select = lipgloss.Color("#C4B5FD")
	Brand  = lipgloss.Color("#C4B5FD")

	// Legacy aliases — keep existing view code compiling.
	BorderHi  = Accent
	BorderAcc = Select
)

// Reusable styles
var (
	Panel = lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(Border).
		Background(BgPanel).
		Foreground(Fg)

	PanelActive = Panel.BorderForeground(Accent)

	Title = lipgloss.NewStyle().
		Foreground(FgMuted).
		Padding(0, 1)

	TitleActive = Title.Foreground(Accent).Bold(true)

	// Category label in menus — bold purple, letterspaced.
	Category = lipgloss.NewStyle().
			Foreground(AccentBold).
			Bold(true)

	// Primary header for view titles.
	ViewTitle = lipgloss.NewStyle().
			Foreground(Accent).
			Bold(true)

	// Selected row — violet cursor + alt background.
	RowSelected = lipgloss.NewStyle().
			Background(BgAlt).
			Foreground(Accent).
			Bold(true).
			BorderStyle(lipgloss.Border{Left: "▌"}).
			BorderLeft(true).
			BorderForeground(Accent)

	Row = lipgloss.NewStyle().Foreground(Fg)

	DimStyle = lipgloss.NewStyle().Foreground(Dim)

	// Keyboard chip — used by footer hint strip.
	Kbd = lipgloss.NewStyle().
		Foreground(Fg).
		Background(PanelDim).
		Border(lipgloss.NormalBorder()).
		BorderForeground(Border).
		Padding(0, 1)

	Header = lipgloss.NewStyle().
		Foreground(FgMuted).
		Bold(true)

	// Footer status strip — indigo hint text.
	Footer = lipgloss.NewStyle().
		Background(BgDeep).
		Foreground(Hint).
		Padding(0, 2)

	// Category pill in addon manager — rounded, colored by status.
	Pill = lipgloss.NewStyle().
		Border(lipgloss.NormalBorder()).
		Padding(0, 1)
)

// CelebrationPalette — colors used for the ASCII logo color-cycle.
var CelebrationPalette = []lipgloss.Color{
	Accent, Select, AccentDim, AccentDeep, Hint, AccentBold,
}
