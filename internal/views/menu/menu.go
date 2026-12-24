// Package menuview renders the main two-level proxkube menu (logo + categories/entries).
// Callers (cmd/proxkube) populate Categories from the real allMenuEntries catalog.
package menuview

import (
	"github.com/charmbracelet/lipgloss"

	"github.com/MarcelSchindel/proxkube/internal/components/logo"
	"github.com/MarcelSchindel/proxkube/internal/components/menu"
	"github.com/MarcelSchindel/proxkube/internal/theme"
)

// Level is the two-level navigation state.
type Level int

const (
	LevelTop Level = iota
	LevelSub
)

// Entry is one selectable item within a category.
type Entry struct {
	Label    string
	Desc     string
	Action   string // opaque action key returned on selection
	NeedsCfg bool
	Danger   bool
}

// Category groups entries under a header label.
type Category struct {
	Label   string // "" = separator/quit group
	Desc    string
	Entries []Entry
}

// Model is the self-contained Bubbletea sub-model for the main menu.
type Model struct {
	Categories []Category
	Level      Level
	CatCursor  int
	SubCursor  int
	ActiveCat  int
	Tick       int
	CfgPath    string
	CfgLoaded  bool
	w, h       int
}

func (m *Model) SetSize(w, h int) { m.w, m.h = w, h }

func (m Model) View() string {
	center := lipgloss.NewStyle().Width(m.w).Align(lipgloss.Center)

	cfgLine := ""
	if m.CfgLoaded {
		cfgLine = lipgloss.NewStyle().Foreground(theme.AccentDeep).Render("config: ") +
			lipgloss.NewStyle().Foreground(theme.AccentDim).Render(m.CfgPath)
	} else {
		cfgLine = lipgloss.NewStyle().Foreground(theme.Warn).Bold(true).Render(
			"⚠  No config yet — Settings › Config Editor creates one (or: proxkube init)")
	}

	var hint string
	if m.Level == LevelTop {
		hint = menu.KeyHint("↑↓", "navigate", "⏎", "open", "q", "quit")
	} else {
		hint = menu.KeyHint("↑↓", "navigate", "⏎", "select", "esc", "back")
	}

	return lipgloss.JoinVertical(lipgloss.Left,
		"",
		"",
		center.Render(logo.Render(m.Tick)),
		"",
		center.Render(cfgLine),
		"",
		center.Render(m.renderEntries()),
		"",
		center.Render(hint),
	)
}

func (m Model) renderEntries() string {
	var rows []string
	switch m.Level {
	case LevelTop:
		for i, cat := range m.Categories {
			if cat.Label == "" {
				rows = append(rows, "", menu.Separator(80))
				if len(cat.Entries) > 0 {
					rows = append(rows, menu.Row(m.CatCursor == i, false, false, false,
						cat.Entries[0].Label, cat.Entries[0].Desc, 22))
				}
				continue
			}
			rows = append(rows, menu.Row(m.CatCursor == i, true, false, true,
				cat.Label, cat.Desc, 22))
		}
	case LevelSub:
		if m.ActiveCat < len(m.Categories) {
			cat := m.Categories[m.ActiveCat]
			rows = append(rows, lipgloss.NewStyle().Foreground(theme.AccentBold).Bold(true).
				Render("← "+cat.Label))
			rows = append(rows, "")
			for i, e := range cat.Entries {
				disabled := e.NeedsCfg && !m.CfgLoaded
				rows = append(rows, menu.Row(m.SubCursor == i, false, disabled, false,
					e.Label, e.Desc, 22))
			}
		}
	}
	return lipgloss.JoinVertical(lipgloss.Left, rows...)
}
