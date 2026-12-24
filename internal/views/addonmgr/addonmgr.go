// Package addonmgr renders the Addon Manager — a 7-column table of all known addons.
// Populate Model.Rows from the real addon registry + Helm release state before display.
package addonmgr

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/MarcelSchindel/proxkube/internal/components/menu"
	"github.com/MarcelSchindel/proxkube/internal/theme"
)

// AddonRow is one row in the addon table.
// Callers (cmd/proxkube) fill this from the real addonRow / addonDef data.
type AddonRow struct {
	Name      string
	Status    string // "installed" | "not installed" | "n/a"
	Type      string // "helm" | "manifest" | ""
	Chart     string // e.g. "argo/argo-cd@7.7.10"
	Latest    string // latest known chart version; "" = unknown
	HasUpdate bool
	Namespace string
	Category  string
	Expose    string // "public" | "tailnet" | ""
	Hint      string // e.g. "requires Cilium CNI"
}

// Model is the self-contained Bubbletea sub-model for the addon manager.
type Model struct {
	Rows             []AddonRow
	Cursor           int
	CheckingVersions bool
	GitOpsLocked     bool
	ClusterName      string
	w, h             int
}

func (m *Model) SetSize(w, h int) { m.w, m.h = w, h }

func (m Model) View() string {
	installed := 0
	for _, a := range m.Rows {
		if a.Status == "installed" {
			installed++
		}
	}

	var b strings.Builder

	title := lipgloss.NewStyle().Foreground(theme.Accent).Bold(true).Render("Addon Manager")
	cluster := m.ClusterName
	if cluster == "" {
		cluster = "homelab"
	}
	right := lipgloss.NewStyle().Foreground(theme.FgDim).Render(
		fmt.Sprintf("cluster: %s  ·  %d / %d installed",
			lipgloss.NewStyle().Foreground(theme.FgSoft).Render(cluster),
			installed, len(m.Rows)))

	width := m.w
	if width <= 0 {
		width = 160
	}
	pad := width - lipgloss.Width(title) - lipgloss.Width(right)
	if pad < 1 {
		pad = 1
	}
	b.WriteString(title + strings.Repeat(" ", pad) + right + "\n")
	b.WriteString(lipgloss.NewStyle().Foreground(theme.Border).Render(strings.Repeat("─", width)))
	b.WriteString("\n")

	if m.GitOpsLocked {
		b.WriteString(lipgloss.NewStyle().Foreground(theme.Warn).Bold(true).Render(
			"⎈ GitOps Mode active — changes via Git only (Gitea → ArgoCD)"))
		b.WriteString("\n")
	}

	colName, colStatus, colType, colChart, colUpdate, colNS, colExpose :=
		24, 16, 10, 38, 14, 22, 14

	head := func(label string, w int) string {
		return lipgloss.NewStyle().Foreground(theme.FgDim).
			Width(w).Render(strings.ToUpper(label))
	}
	b.WriteString("   " + head("Addon", colName) + head("Status", colStatus) +
		head("Type", colType) + head("Chart", colChart) + head("Update", colUpdate) +
		head("Namespace", colNS) + head("Expose", colExpose))
	b.WriteString("\n")

	for i, a := range m.Rows {
		b.WriteString(m.renderRow(i == m.Cursor, a,
			colName, colStatus, colType, colChart, colUpdate, colNS, colExpose))
		b.WriteString("\n")
	}

	b.WriteString("\n")
	legend := lipgloss.NewStyle().Foreground(theme.Dim).Render("update: ") +
		lipgloss.NewStyle().Foreground(theme.Dim).Render("✓ up-to-date  ") +
		lipgloss.NewStyle().Foreground(theme.Warn).Bold(true).Render("↑ newer chart  ") +
		lipgloss.NewStyle().Foreground(theme.Dim).Render("— n/a     expose: ") +
		lipgloss.NewStyle().Foreground(theme.Ok).Render("● public  ") +
		lipgloss.NewStyle().Foreground(theme.Info).Render("● tailnet")
	b.WriteString(legend)
	b.WriteString("\n\n")
	b.WriteString(menu.KeyHint("↑↓", "navigate", "⏎", "actions", "i", "install", "r", "remove", "u", "upgrade", "esc", "back"))

	return b.String()
}

func (m Model) renderRow(cursor bool, a AddonRow,
	cName, cStatus, cType, cChart, cUpdate, cNS, cExpose int) string {

	installed := a.Status == "installed"
	na := a.Status == "n/a"

	cur := "   "
	if cursor {
		cur = lipgloss.NewStyle().Foreground(theme.Accent).Bold(true).Render(" ▶ ")
	}

	var icon string
	switch {
	case installed:
		icon = lipgloss.NewStyle().Foreground(theme.Ok).Render("✓  ")
	case na:
		icon = lipgloss.NewStyle().Foreground(theme.Disabled).Render("–  ")
	default:
		icon = lipgloss.NewStyle().Foreground(theme.Disabled).Render("○  ")
	}

	nameColor := theme.FgSoft
	if cursor {
		nameColor = theme.Accent
	} else if !installed {
		nameColor = theme.FgDim
	}
	nameSty := lipgloss.NewStyle().Foreground(nameColor).Width(cName - 3)
	if cursor {
		nameSty = nameSty.Bold(true)
	}
	name := nameSty.Render(a.Name)

	statusLbl := "not installed"
	statusColor := theme.FgDim
	switch {
	case installed:
		statusLbl = "installed"
		statusColor = theme.Ok
	case na:
		statusLbl = "n/a"
		statusColor = theme.Dim
	}
	status := lipgloss.NewStyle().Foreground(statusColor).Width(cStatus).Render(statusLbl)

	typeCol := lipgloss.NewStyle().Width(cType).Render("")
	if installed {
		switch a.Type {
		case "helm":
			typeCol = lipgloss.NewStyle().Foreground(theme.AccentDim).Width(cType).Render("⎈ helm")
		case "manifest":
			typeCol = lipgloss.NewStyle().Foreground(theme.FgMuted).Width(cType).Render("📄 mani")
		}
	}

	chartCol := lipgloss.NewStyle().Width(cChart).Render("")
	if installed && a.Chart != "" {
		chartCol = lipgloss.NewStyle().Foreground(theme.AccentDeep).Width(cChart).
			Render(truncate(a.Chart, cChart-1))
	}

	var updateCol string
	switch {
	case m.CheckingVersions && installed:
		updateCol = lipgloss.NewStyle().Foreground(theme.Dim).Width(cUpdate).Render("…")
	case a.HasUpdate:
		updateCol = lipgloss.NewStyle().Foreground(theme.Warn).Bold(true).Width(cUpdate).
			Render("↑ " + a.Latest)
	case installed:
		updateCol = lipgloss.NewStyle().Foreground(theme.Dim).Width(cUpdate).Render("✓")
	default:
		updateCol = lipgloss.NewStyle().Foreground(theme.Dim).Width(cUpdate).Render("—")
	}

	nsCol := lipgloss.NewStyle().Foreground(theme.Dim).Width(cNS).Render(a.Namespace)

	var exposeCol string
	switch a.Expose {
	case "public":
		exposeCol = lipgloss.NewStyle().Foreground(theme.Ok).Width(cExpose).Render("● public")
	case "tailnet":
		exposeCol = lipgloss.NewStyle().Foreground(theme.Info).Width(cExpose).Render("● tailnet")
	default:
		if a.Hint != "" {
			exposeCol = lipgloss.NewStyle().Foreground(theme.Dim).Width(cExpose).Render(a.Hint)
		} else {
			exposeCol = lipgloss.NewStyle().Width(cExpose).Render("")
		}
	}

	row := cur + icon + name + status + typeCol + chartCol + updateCol + nsCol + exposeCol
	if cursor {
		return lipgloss.NewStyle().Background(theme.BgAlt).Render(row)
	}
	return row
}

func truncate(s string, w int) string {
	if lipgloss.Width(s) <= w {
		return s
	}
	if w <= 1 {
		return "…"
	}
	return s[:w-1] + "…"
}
