// Package gitopsview renders the GitOps Status table (ArgoCD Applications).
// Populate Model.Rows from real ArgoCD Application status before display.
package gitopsview

import (
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/MarcelSchindel/proxkube/internal/components/menu"
	"github.com/MarcelSchindel/proxkube/internal/theme"
)

// AppRow is one ArgoCD Application row.
// Callers (cmd/proxkube) fill this from the real gitopsStatusRow data.
type AppRow struct {
	Name     string
	Category string // "bootstrap" | "managed" | "unmanaged"
	Sync     string // "Synced" | "OutOfSync" | "—"
	Health   string // "Healthy" | "Progressing" | "Degraded" | "—"
}

// Model is the self-contained Bubbletea sub-model for the GitOps status view.
type Model struct {
	Rows        []AppRow
	Cursor      int
	Enforce     bool
	ClusterName string
	w, h        int
}

func (m *Model) SetSize(w, h int) { m.w, m.h = w, h }

func (m Model) View() string {
	width := m.w
	if width <= 0 {
		width = 160
	}

	cluster := m.ClusterName
	if cluster == "" {
		cluster = "homelab"
	}

	var b strings.Builder
	title := lipgloss.NewStyle().Foreground(theme.Accent).Bold(true).Render("GitOps Status") +
		lipgloss.NewStyle().Foreground(theme.FgDim).Render("   "+cluster)

	enforceLbl := "off"
	enforceColor := theme.Dim
	if m.Enforce {
		enforceLbl = "on"
		enforceColor = theme.Ok
	}
	right := lipgloss.NewStyle().Foreground(theme.FgDim).Render("enforce: ") +
		lipgloss.NewStyle().Foreground(enforceColor).Bold(true).Render(enforceLbl)
	pad := width - lipgloss.Width(title) - lipgloss.Width(right)
	if pad < 1 {
		pad = 1
	}
	b.WriteString(title + strings.Repeat(" ", pad) + right + "\n")
	b.WriteString(lipgloss.NewStyle().Foreground(theme.Border).Render(strings.Repeat("─", width)))
	b.WriteString("\n\n")

	colApp, colCat, colSync, colHealth := 46, 20, 18, 18
	head := func(label string, w int) string {
		return lipgloss.NewStyle().Foreground(theme.FgDim).Width(w).Render(strings.ToUpper(label))
	}
	b.WriteString("   " + head("Application", colApp) + head("Category", colCat) +
		head("Sync", colSync) + head("Health", colHealth))
	b.WriteString("\n")

	for i, r := range m.Rows {
		b.WriteString(m.renderRow(i == m.Cursor, r, colApp, colCat, colSync, colHealth))
		b.WriteString("\n")
	}

	b.WriteString("\n")
	b.WriteString(menu.KeyHint("↑↓", "navigate", "s", "sync", "S", "sync all", "h", "history", "e", "edit values", "esc", "back"))

	return b.String()
}

func (m Model) renderRow(cursor bool, r AppRow, cApp, cCat, cSync, cHealth int) string {
	cur := "   "
	if cursor {
		cur = lipgloss.NewStyle().Foreground(theme.Accent).Bold(true).Render(" ▶ ")
	}

	nameColor := theme.FgSoft
	if cursor {
		nameColor = theme.Accent
	} else if r.Category == "unmanaged" {
		nameColor = theme.FgDim
	}
	name := lipgloss.NewStyle().Foreground(nameColor).Width(cApp - 3).Bold(cursor).Render(r.Name)

	catColor := theme.FgDim
	catLbl := r.Category
	switch r.Category {
	case "bootstrap":
		catColor = theme.Dim
	case "unmanaged":
		catColor = theme.Warn
		catLbl = r.Category + " ⚠"
	}
	cat := lipgloss.NewStyle().Foreground(catColor).Width(cCat).Render(catLbl)

	syncSym, syncColor := "", theme.Dim
	switch r.Sync {
	case "Synced":
		syncSym, syncColor = "● ", theme.Ok
	case "OutOfSync":
		syncSym, syncColor = "⚠ ", theme.Warn
	}
	sync := lipgloss.NewStyle().Foreground(syncColor).Width(cSync).Render(syncSym + r.Sync)

	healthSym, healthColor := "", theme.Dim
	switch r.Health {
	case "Healthy":
		healthSym, healthColor = "♥ ", theme.Ok
	case "Progressing":
		healthSym, healthColor = "↻ ", theme.Info
	case "Degraded":
		healthSym, healthColor = "✗ ", theme.Err
	}
	health := lipgloss.NewStyle().Foreground(healthColor).Width(cHealth).Render(healthSym + r.Health)

	row := cur + name + cat + sync + health
	if cursor {
		return lipgloss.NewStyle().Background(theme.BgAlt).Render(row)
	}
	return row
}
