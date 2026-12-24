// Package tui hosts shared terminal-UI primitives: the proxkube color
// palette, common style builders, and reusable Bubbletea helpers.  The
// long-term goal is to pull _ui.go files in cmd/proxkube into this package
// so that CLI (run* functions) and TUI (Bubbletea models) live in separate
// compilation units.  For now this package is the foundation: it has zero
// dependencies on cmd/proxkube and safely imports into any UI file.
package tui

import "github.com/charmbracelet/lipgloss"

// Named color constants.  Names describe intent, not the raw hex — swap the
// palette in one place without touching call sites.
//
// The palette is tuned for dark terminals and follows a violet/indigo base
// with amber/red accents for warnings and failures.
var (
	// Primary accents
	ColorAccent     = lipgloss.Color("#A78BFA") // violet — cursors, primary actions
	ColorAccentDim  = lipgloss.Color("#818CF8") // dim violet — descriptions
	ColorAccentDeep = lipgloss.Color("#6366F1") // deep indigo — config labels
	ColorAccentBold = lipgloss.Color("#6D28D9") // bold purple — category labels

	// Structural
	ColorBorder   = lipgloss.Color("#312E81") // indigo border lines
	ColorPanelDim = lipgloss.Color("#1E1B4B") // panel backgrounds

	// Text tiers
	ColorText        = lipgloss.Color("#E2E8F0") // primary body text
	ColorTextSoft    = lipgloss.Color("#CBD5E1") // softer text
	ColorTextMuted   = lipgloss.Color("#9CA3AF") // muted labels
	ColorTextDimmer  = lipgloss.Color("#6B7280") // even dimmer
	ColorTextDimmest = lipgloss.Color("#4B5563") // dimmest tier
	ColorDisabled    = lipgloss.Color("#334155") // disabled rows
	ColorDim         = lipgloss.Color("#475569") // general dim

	// Semantic
	ColorSuccess = lipgloss.Color("#34D399") // green — done / healthy
	ColorWarn    = lipgloss.Color("#FBBF24") // amber — warn / in-progress
	ColorDanger  = lipgloss.Color("#F87171") // red — destructive / failed
	ColorHint    = lipgloss.Color("#4F46E5") // indigo — footer hints
	ColorSelect  = lipgloss.Color("#C4B5FD") // lavender — selected rows
	ColorInfo    = lipgloss.Color("#60A5FA") // sky blue — informational
)
