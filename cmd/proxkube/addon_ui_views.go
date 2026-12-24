package main

// addon_ui_views.go — rendering for every sub-state.

import (
	"fmt"
	"strings"

	"github.com/MarcelSchindel/proxkube/internal/tui"
	addonmgrview "github.com/MarcelSchindel/proxkube/internal/views/addonmgr"
	"github.com/charmbracelet/lipgloss"
)

// ─── view ─────────────────────────────────────────────────────────────────────

func (a addonUIModel) view() string {
	w := a.width
	if w < 80 {
		w = 80
	}
	h := a.height
	if h < 16 {
		h = 16
	}
	switch a.sub {
	case addonSubLoading:
		return a.viewLoading(w, h)
	case addonSubList:
		return a.viewList(w, h)
	case addonSubActions:
		return a.viewActions(w, h)
	case addonSubDepCheck:
		return a.viewDepCheck(w, h)
	case addonSubConfirm:
		return a.viewConfirm(w, h)
	case addonSubRunning:
		return a.viewRunning(w, h)
	case addonSubOutput:
		return a.viewOutput(w, h)
	default:
		return ""
	}
}

func (a addonUIModel) viewLoading(w, h int) string {
	frame := amSpinnerStyle.Render(spinnerFrames[a.spinFrame%len(spinnerFrames)])
	msg := frame + amItemStyle.Render("  Loading addon status…")
	topPad := h/2 - 1
	if topPad < 0 {
		topPad = 0
	}
	marg := strings.Repeat(" ", (w-visW(msg))/2)
	return strings.Repeat("\n", topPad) + marg + msg + "\n"
}

// toAddonMgrRows converts the internal addonRow slice to the view package type.
func (a addonUIModel) toAddonMgrRows() []addonmgrview.AddonRow {
	rows := make([]addonmgrview.AddonRow, len(a.rows))
	for i, r := range a.rows {
		expose := ""
		if isExposableAddon(r.Name) {
			if resolveAddonExposure(a.cfg, r.Name) == exposureTailnet {
				expose = "tailnet"
			} else {
				expose = "public"
			}
		}
		cat := ""
		if def := addonByName(r.Name); def != nil {
			cat = def.HealthCategory
		}
		rows[i] = addonmgrview.AddonRow{
			Name:      r.Name,
			Status:    r.Status,
			Type:      addonInstallType(r),
			Chart:     r.Chart,
			Latest:    r.LatestVersion,
			HasUpdate: isNewerChartVersion(r.InstalledVersion, r.LatestVersion),
			Namespace: r.Namespace,
			Category:  cat,
			Expose:    expose,
		}
	}
	return rows
}

func (a addonUIModel) viewList(w, h int) string {
	if a.loadErr != nil {
		return amErrStyle.Render("error loading addons: " + a.loadErr.Error())
	}
	m := addonmgrview.Model{
		Rows:             a.toAddonMgrRows(),
		Cursor:           a.cursor,
		CheckingVersions: a.checkingVersions,
		GitOpsLocked:     isGitopsEnforced(a.cfg),
		ClusterName:      a.cfg.ClusterName,
	}
	m.SetSize(w, h)
	return m.View()
}

func (a addonUIModel) viewActions(w, h int) string {
	if a.selectedIdx >= len(a.rows) {
		return ""
	}
	row := a.rows[a.selectedIdx]

	panelW := 48
	if w < panelW+6 {
		panelW = w - 6
	}
	margin := strings.Repeat(" ", (w-panelW)/2)

	topPad := (h - len(a.actionItems) - 8) / 2
	if topPad < 1 {
		topPad = 1
	}

	var sb strings.Builder
	for i := 0; i < topPad; i++ {
		sb.WriteByte('\n')
	}

	sb.WriteString(margin + viewActionsHeader(row) + "\n")
	if row.Status == "installed" {
		if typeLine := viewActionsTypeLine(row); typeLine != "" {
			sb.WriteString(margin + typeLine + "\n")
		}
	}
	sb.WriteString(margin + amBorderStyle.Render(strings.Repeat("─", panelW)) + "\n")
	sb.WriteByte('\n')

	for i, item := range a.actionItems {
		sb.WriteString(margin + viewActionItem(item, i == a.actionCursor) + "\n")
	}

	sb.WriteByte('\n')
	sb.WriteString(margin + amHintStyle.Render("↑↓ navigate    enter select    esc back") + "\n")

	return sb.String()
}

// viewActionsHeader renders the addon name + status icon line.
func viewActionsHeader(row addonRow) string {
	var icon, statusStr string
	if row.Status == "installed" {
		icon = amInstalledIcon
		statusStr = amInstalledSt.Render("installed")
	} else {
		icon = amNotInstIcon
		statusStr = amNotInstSt.Render(row.Status)
	}
	return amHdrStyle.Render(row.Name) + "   " + icon + " " + statusStr
}

// viewActionsTypeLine renders the helm/manifest install-type line (empty string if n/a).
func viewActionsTypeLine(row addonRow) string {
	switch addonInstallType(row) {
	case "helm":
		return amHelmStyle.Render("⎈ helm  ") + amChartStyle.Render(row.Chart) + "  " + amNsStyle.Render("ns: "+row.Namespace)
	case "manifest":
		return amManifestStyle.Render("📄 manifest") + "  " + amNsStyle.Render("ns: "+row.Namespace)
	}
	return ""
}

// viewActionItem renders a single action menu entry with cursor indicator.
func viewActionItem(item string, isCursor bool) string {
	switch {
	case item == "Cancel":
		if isCursor {
			return amActionCursor.Render("▶  Cancel")
		}
		return amDimStyle.Render("   Cancel")
	case item == "Remove":
		if isCursor {
			return amActionCursor.Render("▶  ") + amDangerStyle.Render("Remove")
		}
		return amDangerStyle.Render("   Remove")
	default:
		if isCursor {
			return amActionCursor.Render("▶  " + item)
		}
		return amActionItem.Render("   " + item)
	}
}

func (a addonUIModel) viewDepCheck(w, h int) string {
	if a.selectedIdx >= len(a.rows) {
		return ""
	}
	row := a.rows[a.selectedIdx]
	canProceed := len(a.depHard) == 0

	panelW := 64
	if w < panelW+6 {
		panelW = w - 6
	}
	margin := strings.Repeat(" ", (w-panelW)/2)

	totalRows := len(a.depHard) + len(a.depWarn)
	topPad := (h - totalRows - 12) / 2
	if topPad < 1 {
		topPad = 1
	}

	var sb strings.Builder
	for i := 0; i < topPad; i++ {
		sb.WriteByte('\n')
	}

	sb.WriteString(margin + amHdrStyle.Render("Install "+row.Name) + "\n")
	sb.WriteString(margin + amBorderStyle.Render(strings.Repeat("─", panelW)) + "\n\n")

	viewDepViolations(&sb, margin, a.depHard, a.depWarn, canProceed)

	sb.WriteString(margin + amBorderStyle.Render(strings.Repeat("─", panelW)) + "\n\n")
	viewDepButtons(&sb, margin, canProceed, a.depCursor)

	return sb.String()
}

// viewDepViolations writes the hard and warn dependency sections into sb.
func viewDepViolations(sb *strings.Builder, margin string, hard, warn []depViolation, canProceed bool) {
	if len(hard) > 0 {
		sb.WriteString(margin + amErrStyle.Render("✗  Missing required dependencies") + "\n\n")
		for _, v := range hard {
			sb.WriteString(margin + amErrStyle.Render("  ✗  "+v.Label) + "\n")
			sb.WriteString(margin + amDimStyle.Render("  "+v.Reason) + "\n\n")
		}
	}
	if len(warn) > 0 {
		header := "⚠  Additional recommendations"
		if canProceed {
			header = "⚠  Recommended dependencies not installed"
		}
		sb.WriteString(margin + amWarnStyle.Render(header) + "\n\n")
		for _, v := range warn {
			sb.WriteString(margin + amWarnStyle.Render("  ⚠  "+v.Label) + "\n")
			sb.WriteString(margin + amDimStyle.Render("  "+v.Reason) + "\n\n")
		}
	}
}

// viewDepButtons writes the action buttons for the dep-check panel.
func viewDepButtons(sb *strings.Builder, margin string, canProceed bool, cursor int) {
	if canProceed {
		btns := []string{"Install anyway", "Back"}
		for i, btn := range btns {
			isCursor := i == cursor
			var line string
			switch {
			case btn == "Install anyway" && isCursor:
				line = amActionCursor.Render("▶  ") + amWarnStyle.Render(btn)
			case btn == "Install anyway":
				line = amWarnStyle.Render("   " + btn)
			case isCursor:
				line = amActionCursor.Render("▶  " + btn)
			default:
				line = amDimStyle.Render("   " + btn)
			}
			sb.WriteString(margin + line + "\n")
		}
		sb.WriteByte('\n')
		sb.WriteString(margin + amHintStyle.Render("↑↓ navigate    enter select    esc back") + "\n")
	} else {
		sb.WriteString(margin + amDimStyle.Render("Resolve the missing dependencies, then retry.") + "\n\n")
		var backLine string
		if cursor == 1 {
			backLine = amActionCursor.Render("▶  Back")
		} else {
			backLine = amDimStyle.Render("   Back")
		}
		sb.WriteString(margin + backLine + "\n\n")
		sb.WriteString(margin + amHintStyle.Render("enter / esc  back") + "\n")
	}
}

func (a addonUIModel) viewConfirm(w, h int) string {
	if a.selectedIdx >= len(a.rows) {
		return ""
	}
	row := a.rows[a.selectedIdx]

	panelW := 54
	if w < panelW+6 {
		panelW = w - 6
	}
	margin := strings.Repeat(" ", (w-panelW)/2)

	topPad := h/2 - 6
	if topPad < 1 {
		topPad = 1
	}

	var sb strings.Builder
	for i := 0; i < topPad; i++ {
		sb.WriteByte('\n')
	}

	sb.WriteString(margin + amWarnStyle.Render("⚠  Remove "+row.Name+"?") + "\n")
	sb.WriteByte('\n')
	sb.WriteString(margin + amDimStyle.Render("This will delete the Helm release and its namespace.") + "\n")
	sb.WriteString(margin + amDimStyle.Render("Any persistent data may be permanently lost.") + "\n")
	sb.WriteByte('\n')
	sb.WriteString(margin + amBorderStyle.Render(strings.Repeat("─", panelW)) + "\n")
	sb.WriteByte('\n')

	items := []string{"Yes, remove it", "Cancel"}
	for i, item := range items {
		isCursor := i == a.confirmCursor
		var line string
		if isCursor {
			if item == "Yes, remove it" {
				line = amActionCursor.Render("▶  ") + amDangerStyle.Render(item)
			} else {
				line = amActionCursor.Render("▶  " + item)
			}
		} else {
			if item == "Yes, remove it" {
				line = amDangerStyle.Render("   " + item)
			} else {
				line = amDimStyle.Render("   " + item)
			}
		}
		sb.WriteString(margin + line + "\n")
	}

	sb.WriteByte('\n')
	sb.WriteString(margin + amHintStyle.Render("enter  confirm    esc  cancel") + "\n")

	return sb.String()
}

func (a addonUIModel) viewRunning(w, h int) string {
	var sb strings.Builder
	inner := w - 4 // content width inside border padding
	n := len(a.liveLines)

	sb.WriteString(amBorderStyle.Render("  ┌"+strings.Repeat("─", inner)+"┐") + "\n")
	sb.WriteString(viewRunningTitleRow(inner, a.runTitle, a.spinFrame) + "\n")
	sb.WriteString(viewRunningProgressBar(inner, n) + "\n")
	sb.WriteString(amBorderStyle.Render("  ├"+strings.Repeat("─", inner)+"┤") + "\n")

	logH := h - 7
	if logH < 1 {
		logH = 1
	}
	logRows := viewRunningLogRows(a.liveLines, logH, inner)
	for i := 0; i < logH; i++ {
		if i < len(logRows) {
			line := logRows[i]
			pad := inner - 2 - visW(line)
			if pad < 0 {
				pad = 0
			}
			sb.WriteString(amBorderStyle.Render("  │") + " " + line + strings.Repeat(" ", pad) + " " + amBorderStyle.Render("│") + "\n")
		} else {
			sb.WriteString(amBorderStyle.Render("  │") + strings.Repeat(" ", inner) + amBorderStyle.Render("│") + "\n")
		}
	}

	sb.WriteString(amBorderStyle.Render("  └"+strings.Repeat("─", inner)+"┘") + "\n")
	lineCount := amDimStyle.Render(fmt.Sprintf("  %d lines", n))
	hint := amDimStyle.Render("ctrl+c abort")
	hintPad := w - visW(lineCount) - visW(hint) - 2
	if hintPad < 0 {
		hintPad = 0
	}
	sb.WriteString(lineCount + strings.Repeat(" ", hintPad) + hint + "\n")

	return sb.String()
}

// viewRunningTitleRow renders the spinner + title border row.
func viewRunningTitleRow(inner int, runTitle string, spinFrame int) string {
	spin := amSpinnerStyle.Render(spinnerFrames[spinFrame%len(spinnerFrames)])
	title := amHdrStyle.Render(" " + runTitle)
	titleRow := "  " + spin + title
	titlePad := inner - visW(spin) - visW(title) - 1
	if titlePad < 0 {
		titlePad = 0
	}
	return amBorderStyle.Render("  │") + titleRow + strings.Repeat(" ", titlePad) + amBorderStyle.Render("│")
}

// viewRunningProgressBar renders the asymptotic progress bar border row.
func viewRunningProgressBar(inner, n int) string {
	barWidth := inner - 2
	filled := 0
	if n > 0 {
		filled = n * barWidth / (n + 12)
		if filled > barWidth*9/10 {
			filled = barWidth * 9 / 10
		}
	}
	bar := lipgloss.NewStyle().Foreground(tui.ColorAccentDeep).Render(strings.Repeat("█", filled)) +
		lipgloss.NewStyle().Foreground(tui.ColorPanelDim).Render(strings.Repeat("░", barWidth-filled))
	return amBorderStyle.Render("  │") + " " + bar + " " + amBorderStyle.Render("│")
}

// viewRunningLogRows returns the rendered log lines to display in the live area.
func viewRunningLogRows(liveLines []string, logH, inner int) []string {
	if len(liveLines) == 0 {
		return []string{amDimStyle.Render("  Connecting…")}
	}
	start := len(liveLines) - logH
	if start < 0 {
		start = 0
	}
	var rows []string
	for _, line := range liveLines[start:] {
		if isNoisyLogLine(line) {
			continue
		}
		rendered := colorizeLogLine(line)
		if visW(rendered) > inner-2 {
			trim := len([]rune(line))
			if trim > inner-3 {
				trim = inner - 3
			}
			rendered = colorizeLogLine(string([]rune(line)[:trim])) + amDimStyle.Render("…")
		}
		rows = append(rows, rendered)
	}
	return rows
}

// isNoisyLogLine returns true for verbose kubectl/API lines that clutter the TUI.
func isNoisyLogLine(line string) bool {
	t := strings.TrimSpace(line)
	return strings.HasPrefix(t, "I0") ||
		strings.HasPrefix(t, "W0") ||
		strings.Contains(t, "warnings.go") ||
		strings.Contains(t, "unrecognized format")
}

// colorizeLogLine applies colour to common Helm/kubectl log patterns.
func colorizeLogLine(line string) string {
	trimmed := strings.TrimSpace(line)
	switch {
	case strings.HasPrefix(trimmed, "NAME:"),
		strings.HasPrefix(trimmed, "LAST DEPLOYED:"),
		strings.HasPrefix(trimmed, "NAMESPACE:"),
		strings.HasPrefix(trimmed, "STATUS:"),
		strings.HasPrefix(trimmed, "REVISION:"):
		return amHelmStyle.Render(line)
	case strings.Contains(trimmed, "deployed") || strings.Contains(trimmed, "DEPLOYED"):
		return amGoodStyle.Render(line)
	case strings.HasPrefix(trimmed, "Error") || strings.HasPrefix(trimmed, "error") || strings.HasPrefix(trimmed, "FAILED"):
		return amErrStyle.Render(line)
	case strings.HasPrefix(trimmed, "WARNING") || strings.HasPrefix(trimmed, "Warning"):
		return amWarnStyle.Render(line)
	case strings.HasPrefix(trimmed, "Release ") || strings.HasPrefix(trimmed, "✓") || strings.HasPrefix(trimmed, "applied"):
		return amGoodStyle.Render(line)
	case strings.HasPrefix(trimmed, "W0") || strings.HasPrefix(trimmed, "I0"):
		return amDimStyle.Render(line)
	default:
		return amOutLineStyle.Render(line)
	}
}

func (a addonUIModel) viewOutput(w, h int) string {
	vis := a.outVisLines()
	total := len(a.outLines)
	maxScroll := total - vis
	if maxScroll < 0 {
		maxScroll = 0
	}
	scroll := a.outScroll
	if scroll > maxScroll {
		scroll = maxScroll
	}

	// header
	var statusIcon string
	if a.outErr != nil {
		statusIcon = amErrStyle.Render("✗")
	} else {
		statusIcon = amGoodStyle.Render("✅")
	}
	title := amHdrStyle.Render(a.outTitle)
	scrollInfo := amScrollStyle.Render(fmt.Sprintf("[%d/%d]", scroll+1, total))
	hgap := w - visW(title) - visW(statusIcon) - visW(scrollInfo) - 6
	if hgap < 1 {
		hgap = 1
	}
	header := " " + title + "  " + statusIcon + strings.Repeat(" ", hgap) + scrollInfo
	divider := amBorderStyle.Render(" " + strings.Repeat("─", w-2))

	end := scroll + vis
	if end > total {
		end = total
	}
	visible := a.outLines[scroll:end]

	var sb strings.Builder
	sb.WriteByte('\n')
	sb.WriteString(header + "\n")
	sb.WriteString(divider + "\n")
	sb.WriteByte('\n')
	for _, line := range visible {
		sb.WriteString(" " + amOutLineStyle.Render(strings.TrimRight(line, "\r")) + "\n")
	}
	for i := len(visible); i < vis; i++ {
		sb.WriteByte('\n')
	}
	if a.outErr != nil {
		sb.WriteString(" " + amErrStyle.Render("error: "+a.outErr.Error()) + "\n")
	} else {
		sb.WriteByte('\n')
	}
	hint := amHintStyle.Render("esc / q  back    ↑↓ / j k  scroll    g G  top/bottom    PgUp PgDn  page")
	sb.WriteString(" " + hint + "\n")
	return sb.String()
}
