// Package homelabview renders the HomeLab Installer preset + stack preview screen.
// Populate Model.Stack from the real addon registry before display.
package homelabview

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/MarcelSchindel/proxkube/internal/components/menu"
	"github.com/MarcelSchindel/proxkube/internal/theme"
)

// StackItem is one addon entry in the HomeLab curated stack.
// Callers (cmd/proxkube) fill this from addonDef / homelabStack.
type StackItem struct {
	Key       string // env key, e.g. "ADDON_METALLB"
	Name      string // addon name, e.g. "metallb"
	Emoji     string
	Category  string // e.g. "Infrastructure"
	Installed bool   // already present in the cluster — shown grayed, not toggleable
}

// Preset controls the expose-mode default for all addons.
type Preset int

const (
	PresetAllPublic Preset = iota
	PresetSecure
	PresetAllTailnet
	PresetCustom
)

// Model is the self-contained Bubbletea sub-model for the HomeLab installer view.
type Model struct {
	Stack    []StackItem
	Selected map[string]bool // key → selected
	Preset   Preset

	Domain      string
	NetworkMode string // "MetalLB" | "Tailscale" | ""
	Target      string // "onprem" | ""

	w, h int
}

// New returns a model with all stack items pre-selected and the Secure preset.
func New(stack []StackItem) Model {
	sel := map[string]bool{}
	for _, s := range stack {
		sel[s.Key] = true
	}
	return Model{Stack: stack, Selected: sel, Preset: PresetSecure}
}

func (m *Model) SetSize(w, h int) { m.w, m.h = w, h }

func (m Model) View() string {
	width := m.w
	if width <= 0 {
		width = 160
	}
	var b strings.Builder
	b.WriteString(m.renderHeader(width))
	b.WriteString(m.renderPresets())
	b.WriteString(m.renderStack(width))
	b.WriteString(m.renderSummary())
	b.WriteString(menu.KeyHint("←→", "preset", "space", "toggle", "⏎", "continue", "esc", "back"))
	return b.String()
}

func (m Model) renderHeader(width int) string {
	title := lipgloss.NewStyle().Foreground(theme.Accent).Bold(true).Render("HomeLab Installer")
	target := m.Target
	if target == "" {
		target = "onprem"
	}
	network := m.NetworkMode
	if network == "" {
		network = "MetalLB"
	}
	domain := m.Domain
	if domain == "" {
		domain = "(not set)"
	}
	right := lipgloss.NewStyle().Foreground(theme.FgDim).Render("target: ") +
		lipgloss.NewStyle().Foreground(theme.Info).Render(target) +
		lipgloss.NewStyle().Foreground(theme.FgDim).Render("  ·  network: ") +
		lipgloss.NewStyle().Foreground(theme.Info).Render(network) +
		lipgloss.NewStyle().Foreground(theme.FgDim).Render("  ·  domain: ") +
		lipgloss.NewStyle().Foreground(theme.FgSoft).Render(domain)
	pad := width - lipgloss.Width(title) - lipgloss.Width(right)
	if pad < 1 {
		pad = 1
	}
	return title + strings.Repeat(" ", pad) + right + "\n" +
		lipgloss.NewStyle().Foreground(theme.Border).Render(strings.Repeat("─", width)) + "\n\n"
}

func (m Model) renderPresets() string {
	presets := []struct{ label, hint string }{
		{"All public", "every UI on the internet"},
		{"Secure (default)", "admin UIs on tailnet"},
		{"All tailnet", "every UI behind Tailscale"},
		{"Custom", "per-addon override"},
	}
	cards := make([]string, 0, len(presets))
	for i, p := range presets {
		active := Preset(i) == m.Preset
		border, labelColor := theme.Border, theme.FgSoft
		if active {
			border, labelColor = theme.Accent, theme.Accent
		}
		mark := "[ ] "
		if active {
			mark = "[x] "
		}
		card := lipgloss.NewStyle().
			Border(lipgloss.NormalBorder()).BorderForeground(border).
			Padding(0, 1).Width(28).Render(
			lipgloss.NewStyle().Foreground(labelColor).Bold(true).Render(mark+p.label) + "\n" +
				lipgloss.NewStyle().Foreground(theme.FgDim).Render(p.hint))
		cards = append(cards, card)
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, cards...) + "\n\n"
}

func (m Model) renderStack(width int) string {
	cats := orderedCategories(m.Stack)
	var left, rightCol strings.Builder
	for i, cat := range cats {
		col := &left
		if i%2 == 1 {
			col = &rightCol
		}
		col.WriteString(lipgloss.NewStyle().Foreground(theme.AccentBold).Bold(true).
			Render("▸ " + strings.ToUpper(cat)))
		col.WriteString("\n")
		for _, s := range m.Stack {
			if s.Category != cat {
				continue
			}
			dot, nameStr := m.renderStackItem(s)
			col.WriteString(fmt.Sprintf("  %s  %s  %s\n", dot, s.Emoji, nameStr))
		}
		col.WriteString("\n")
	}
	return lipgloss.JoinHorizontal(lipgloss.Top,
		lipgloss.NewStyle().Width(width/2).Render(left.String()),
		lipgloss.NewStyle().Width(width/2).Render(rightCol.String()))
}

func (m Model) renderStackItem(s StackItem) (dot, nameStr string) {
	switch {
	case s.Installed:
		dot = lipgloss.NewStyle().Foreground(theme.FgDim).Render("●")
		nameStr = lipgloss.NewStyle().Foreground(theme.FgDim).Render(s.Name) +
			lipgloss.NewStyle().Foreground(theme.Dim).Render(" (installed)")
	case m.Selected[s.Key]:
		dot = lipgloss.NewStyle().Foreground(theme.Ok).Render("●")
		nameStr = lipgloss.NewStyle().Foreground(theme.FgSoft).Render(s.Name)
	default:
		dot = lipgloss.NewStyle().Foreground(theme.FgDim).Render("○")
		nameStr = lipgloss.NewStyle().Foreground(theme.FgDim).Render(s.Name)
	}
	return dot, nameStr
}

func (m Model) renderSummary() string {
	count := 0
	for _, v := range m.Selected {
		if v {
			count++
		}
	}
	return lipgloss.NewStyle().
		Border(lipgloss.NormalBorder()).BorderForeground(theme.Border).
		Background(theme.PanelDim).Padding(0, 1).Render(
		fmt.Sprintf("selected: %s / %d",
			lipgloss.NewStyle().Foreground(theme.Accent).Bold(true).Render(fmt.Sprintf("%d", count)),
			len(m.Stack))) + "\n\n"
}

func orderedCategories(stack []StackItem) []string {
	seen := map[string]bool{}
	var cats []string
	for _, s := range stack {
		if !seen[s.Category] {
			seen[s.Category] = true
			cats = append(cats, s.Category)
		}
	}
	return cats
}
