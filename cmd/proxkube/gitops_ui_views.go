package main

import (
	"fmt"
	"strings"

	gitopsview "github.com/MarcelSchindel/proxkube/internal/views/gitops"
)

// ── colorize setup lines ──────────────────────────────────────────────────────

func colorizeSetupLine(l string) string {
	lower := strings.ToLower(l)
	trimmed := strings.TrimSpace(l)

	if strings.HasPrefix(trimmed, "·") {
		rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "·"))
		if strings.HasPrefix(rest, "syncing ") {
			addonAndRest := strings.TrimPrefix(rest, "syncing ")
			parts := strings.SplitN(addonAndRest, " ", 2)
			addonName := hlValSt.Render(parts[0])
			suffix := ""
			if len(parts) > 1 {
				suffix = " " + hlMutedSt.Render(parts[1])
			}
			return hlHintSt.Render("  · syncing ") + addonName + suffix
		}
		return hlHintSt.Render("  · ") + hlValSt.Render(rest)
	}

	if strings.Contains(trimmed, "✗") || strings.HasPrefix(lower, "error") ||
		(strings.Contains(lower, "error") && !strings.Contains(lower, "sync report")) {
		return hlFailSt.Render(l)
	}

	if strings.Contains(l, "OK") || strings.Contains(trimmed, "✓") ||
		strings.HasSuffix(strings.TrimRight(lower, " "), "done.") ||
		strings.HasSuffix(strings.TrimRight(lower, " "), "done") {
		return hlOKSt.Render(l)
	}

	if strings.Contains(lower, "sync report") {
		return hlWarnSt.Render(l)
	}

	if strings.HasPrefix(trimmed, "- ") {
		label := strings.TrimPrefix(trimmed, "- ")
		return hlLblSt.Render("  - " + label)
	}

	if trimmed != "" && !strings.HasPrefix(l, " ") {
		return hlTitleSt.Render(l)
	}

	return hlValSt.Render(l)
}

// ── view ──────────────────────────────────────────────────────────────────────

func (m gitopsUIModel) view() string {
	w := m.width
	if w < 80 {
		w = 80
	}
	h := m.height
	if h < 10 {
		h = 10
	}
	switch m.sub {
	case gitopsViewStatus:
		return m.viewStatus(w, h)
	case gitopsViewSetup:
		return m.viewSetup(w, h)
	case gitopsViewEnforce:
		return m.viewEnforce(w, h)
	case gitopsViewHistory:
		return m.viewHistory(w, h)
	case gitopsViewValues:
		return m.viewValues(w, h)
	}
	return ""
}

// toGitopsAppRows converts internal gitopsStatusRow to the view package type.
func (m gitopsUIModel) toGitopsAppRows() []gitopsview.AppRow {
	rows := make([]gitopsview.AppRow, len(m.statusRows))
	for i, r := range m.statusRows {
		rows[i] = gitopsview.AppRow{
			Name:     r.name,
			Category: r.category,
			Sync:     r.argoSync,
			Health:   r.argoHealth,
		}
	}
	return rows
}

func (m gitopsUIModel) viewStatus(w, h int) string {
	if m.statusLoading {
		frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
		spin := hlOKSt.Render(frames[m.spinFrame%len(frames)])
		var sb strings.Builder
		for i := 0; i < h/2-1; i++ {
			sb.WriteByte('\n')
		}
		sb.WriteString("  " + spin + "  " + hlLblSt.Render("Fetching GitOps status…"))
		return sb.String()
	}

	if m.statusErr != nil {
		return "\n  " + hlFailSt.Render("✗  "+m.statusErr.Error()) + "\n"
	}

	vm := gitopsview.Model{
		Rows:        m.toGitopsAppRows(),
		Cursor:      m.statusCursor,
		Enforce:     envBool(m.cfg, "GITOPS_ENFORCE", false),
		ClusterName: m.cfg.ClusterName,
	}
	vm.SetSize(w, h)
	out := vm.View()
	if m.statusMsg != "" {
		out += "\n  " + m.statusMsg
	}
	return out
}

func (m gitopsUIModel) viewSetup(w, h int) string {
	inner := m.innerWidth()
	div := hlDivSt.Render(strings.Repeat("─", inner))

	frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	spin := hlOKSt.Render(frames[m.spinFrame%len(frames)])

	var header string
	if m.setupDone {
		if m.setupErr != nil {
			header = "  " + hlTitleSt.Render("GitOps Setup") + "  " + hlFailSt.Render("✗ failed")
		} else {
			header = "  " + hlTitleSt.Render("GitOps Setup") + "  " + hlOKSt.Render("✓ done")
		}
	} else {
		header = "  " + hlTitleSt.Render("GitOps Setup") + "  " + spin
	}

	lines := []string{"", header, "  " + div, ""}
	for _, l := range m.setupLines {
		lines = append(lines, "  "+colorizeSetupLine(l))
	}
	if m.setupDone && m.setupErr != nil {
		lines = append(lines, "")
		lines = append(lines, "  "+hlFailSt.Render("Error: "+m.setupErr.Error()))
	}
	lines = append(lines, "")

	total := len(lines)
	vis := m.visLines()

	var scroll int
	if m.setupDone {
		scroll = m.setupScroll
	} else {
		scroll = total - vis
		if scroll < 0 {
			scroll = 0
		}
	}
	end := scroll + vis
	if end > total {
		end = total
	}

	var sb strings.Builder
	sb.WriteByte('\n')
	for _, line := range lines[scroll:end] {
		sb.WriteString(line + "\n")
	}
	for i := end - scroll; i < vis; i++ {
		sb.WriteByte('\n')
	}

	sb.WriteString("\n")
	if m.setupDone {
		scrollInfo := hlMutedSt.Render(fmt.Sprintf("[%d/%d]", scroll+1, total))
		hint := hlHintSt.Render("↑↓ / j k  scroll    g G  top/end    esc  back")
		hintGap := inner - visW(hint) - visW(scrollInfo) + 2
		if hintGap < 1 {
			hintGap = 1
		}
		sb.WriteString("  " + hint + strings.Repeat(" ", hintGap) + scrollInfo + "\n")
	} else {
		sb.WriteString("  " + hlHintSt.Render("running — please wait…") + "\n")
	}
	return sb.String()
}

func (m gitopsUIModel) viewEnforce(w, h int) string {
	inner := m.innerWidth()
	div := hlDivSt.Render(strings.Repeat("─", inner))

	var lines []string
	lines = append(lines, "")
	lines = append(lines, "  "+hlTitleSt.Render("GitOps Enforce Mode"))
	lines = append(lines, "  "+div)
	lines = append(lines, "")

	frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	spin := hlOKSt.Render(frames[m.spinFrame%len(frames)])

	switch {
	case m.enforceLoading:
		lines = append(lines, "  "+spin+"  "+hlLblSt.Render("Checking prerequisites…"))

	case m.enforceSaving:
		lines = append(lines, "  "+spin+"  "+hlLblSt.Render("Saving…"))

	case m.enforceDone:
		if strings.HasPrefix(m.enforceResult, "✗") {
			lines = append(lines, "  "+hlFailSt.Render(m.enforceResult))
		} else {
			lines = append(lines, "  "+hlOKSt.Render(m.enforceResult))
		}
		lines = append(lines, "")
		lines = append(lines, "  "+hlHintSt.Render("esc  back to menu"))

	default:
		lines = append(lines, m.viewEnforceDefault()...)
	}

	var sb strings.Builder
	sb.WriteByte('\n')
	for _, line := range lines {
		sb.WriteString(line + "\n")
	}
	return sb.String()
}

func (m gitopsUIModel) viewHistory(w, h int) string {
	inner := m.innerWidth()
	div := hlDivSt.Render(strings.Repeat("─", inner))
	frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	spin := hlOKSt.Render(frames[m.spinFrame%len(frames)])

	addonLabel := strings.TrimPrefix(m.historyAddon, "proxkube-")
	var lines []string
	lines = append(lines, "")
	lines = append(lines, "  "+hlTitleSt.Render("Sync History")+"  "+hlMutedSt.Render(addonLabel))
	lines = append(lines, "  "+div)

	switch {
	case m.historyLoading:
		lines = append(lines, "")
		lines = append(lines, "  "+spin+"  "+hlLblSt.Render("Loading history…"))

	case m.historyErr != nil:
		lines = append(lines, "")
		lines = append(lines, "  "+hlFailSt.Render("✗  "+m.historyErr.Error()))

	case m.historyRolling:
		lines = append(lines, "")
		lines = append(lines, "  "+spin+"  "+hlLblSt.Render("Rolling back…"))

	case m.historyRollDone:
		lines = append(lines, "")
		if m.historyRollErr != nil {
			lines = append(lines, "  "+hlFailSt.Render("✗  rollback failed: "+m.historyRollErr.Error()))
		} else {
			lines = append(lines, "  "+hlOKSt.Render("✓  rollback triggered — ArgoCD will sync to the selected revision"))
		}
		lines = append(lines, "")
		lines = append(lines, "  "+hlHintSt.Render("esc  back to status"))

	case len(m.historyRows) == 0:
		lines = append(lines, "")
		lines = append(lines, "  "+hlMutedSt.Render("No sync history available yet."))

	default:
		const (
			colID     = 6
			colRev    = 10
			colSource = 28
			colDate   = 22
		)
		lines = append(lines, "")
		hdr := fmt.Sprintf("  %-*s  %-*s  %-*s  %-*s",
			colID, "ID", colRev, "REVISION", colSource, "SOURCE", colDate, "DEPLOYED AT")
		lines = append(lines, hlLblSt.Render(hdr))
		lines = append(lines, "  "+hlDivSt.Render(strings.Repeat("─", inner-2)))

		for i, row := range m.historyRows {
			selected := i == m.historyCursor
			cursor := "  "
			if selected {
				cursor = hlOKSt.Render("▶ ")
			}
			dateStr := "—"
			if !row.DeployedAt.IsZero() {
				dateStr = row.DeployedAt.Local().Format("2006-01-02 15:04:05")
			}
			src := row.Source
			if len(src) > colSource {
				src = src[:colSource-1] + "…"
			}
			rowStr := fmt.Sprintf("%s%-*d  %-*s  %-*s  %-*s",
				cursor,
				colID, row.ID,
				colRev, row.Revision,
				colSource, src,
				colDate, dateStr,
			)
			if selected {
				lines = append(lines, menuCursorLblStyle.Render(rowStr))
			} else {
				lines = append(lines, hlValSt.Render(rowStr))
			}
		}
		lines = append(lines, "")
		lines = append(lines, "  "+hlHintSt.Render("↑↓ / j k  select    enter / r  rollback to selected    esc  back"))
	}

	var sb strings.Builder
	sb.WriteByte('\n')
	for _, line := range lines {
		sb.WriteString(line + "\n")
	}
	return sb.String()
}

func (m gitopsUIModel) viewValues(w, h int) string {
	inner := m.innerWidth()
	div := hlDivSt.Render(strings.Repeat("─", inner))
	frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	spin := hlOKSt.Render(frames[m.spinFrame%len(frames)])

	var lines []string
	lines = append(lines, "")
	lines = append(lines, "  "+hlTitleSt.Render("Values Editor")+"  "+hlMutedSt.Render(m.valuesAddon))
	lines = append(lines, "  "+div)
	lines = append(lines, "")

	switch {
	case m.valuesLoading:
		lines = append(lines, "  "+spin+"  "+hlLblSt.Render("Fetching values.yaml from Gitea…"))

	case m.valuesErr != nil:
		lines = append(lines, "  "+hlFailSt.Render("✗  "+m.valuesErr.Error()))
		lines = append(lines, "")
		lines = append(lines, "  "+hlHintSt.Render("esc  back"))

	case m.valuesSaving:
		lines = append(lines, "  "+spin+"  "+hlLblSt.Render("Saving values.yaml to Gitea…"))

	case m.valuesDone:
		if strings.HasPrefix(m.valuesResult, "✗") {
			lines = append(lines, "  "+hlFailSt.Render(m.valuesResult))
		} else {
			lines = append(lines, "  "+hlOKSt.Render(m.valuesResult))
		}
		lines = append(lines, "")
		lines = append(lines, "  "+hlHintSt.Render("esc  back to status"))

	default:
		// Editor is open (ExecProcess has suspended the TUI) — show a placeholder
		lines = append(lines, "  "+hlLblSt.Render("Editor open — waiting for you to save and quit…"))
	}

	var sb strings.Builder
	sb.WriteByte('\n')
	for _, line := range lines {
		sb.WriteString(line + "\n")
	}
	return sb.String()
}

func (m gitopsUIModel) viewEnforceDefault() []string {
	var lines []string
	if m.enforcePrereqOK {
		lines = append(lines, "  "+hlOKSt.Render("✓  Prerequisites met (Gitea + ArgoCD installed)"))
	} else if m.enforcePrereqErr != "" {
		lines = append(lines, "  "+hlFailSt.Render("✗  "+m.enforcePrereqErr))
	}
	lines = append(lines, "")
	current := envBool(m.cfg, "GITOPS_ENFORCE", false)
	currentStr := hlMutedSt.Render("off")
	if current {
		currentStr = hlOKSt.Render("enforced")
	}
	lines = append(lines, "  "+hlLblSt.Render("Current: ")+currentStr)
	lines = append(lines, "")
	if m.enforcePrereqOK {
		lines = append(lines, "  "+hlLblSt.Render("Select new setting:"))
		lines = append(lines, "")
		opts := []string{
			"Enable enforce mode  (block direct addon installs/upgrades)",
			"Disable enforce mode",
		}
		for i, opt := range opts {
			cursor := "  "
			if i == m.enforceCursor {
				cursor = hlOKSt.Render("▶ ")
			}
			var rendered string
			if i == m.enforceCursor {
				rendered = menuCursorLblStyle.Render(opt)
			} else {
				rendered = menuItemLblStyle.Render(opt)
			}
			lines = append(lines, "  "+cursor+rendered)
		}
		lines = append(lines, "")
		lines = append(lines, "  "+hlHintSt.Render("↑↓  select    enter  confirm    esc  back"))
	} else {
		lines = append(lines, "  "+hlMutedSt.Render("Install Gitea and ArgoCD first, then retry."))
		lines = append(lines, "")
		lines = append(lines, "  "+hlHintSt.Render("esc  back"))
	}
	return lines
}
