package main

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/MarcelSchindel/proxkube/internal/core"

	"github.com/charmbracelet/lipgloss"
)

// hlRowFn and hlStFn are convenience type aliases for the row/style callbacks
// passed between homelab-UI view helpers.
type hlRowFn = func(string) string
type hlStFn = func(lipgloss.Color, bool, string) string

// renderEventLines appends up to eventsLines filtered live-log rows to lines
// using the standard color scheme and fills remaining slots with blank rows.
// Returns the updated lines slice.
func renderEventLines(
	lines []string,
	liveLines []string,
	evPinned bool,
	evScroll int,
	eventsLines int,
	inner int,
	row func(string) string,
	st func(lipgloss.Color, bool, string) string,
) []string {
	var visLines []string
	for _, l := range liveLines {
		if !isNoisyLogLine(l) {
			visLines = append(visLines, l)
		}
	}
	evTotal := len(visLines)
	start := 0
	if evPinned || evScroll >= evTotal {
		start = evTotal - eventsLines
	} else {
		start = evScroll
	}
	if start < 0 {
		start = 0
	}
	shown := 0
	for i := start; i < len(visLines) && shown < eventsLines; i++ {
		ev := visLines[i]
		trimmed := strings.TrimRight(ev, "\r")
		switch {
		case strings.HasPrefix(ev, "  ✗"):
			lines = append(lines, row("  "+st(clrEvRed, true, strTrunc(trimmed, inner-3))))
		case strings.HasPrefix(ev, "  ✓"):
			lines = append(lines, row("  "+st(clrEvGreen, false, strTrunc(trimmed, inner-3))))
		case strings.HasPrefix(ev, "["):
			lines = append(lines, row("  "+st(clrEvAmber, true, strTrunc(trimmed, inner-3))))
		default:
			lines = append(lines, row("  "+st(clrGray, false, strTrunc(trimmed, inner-3))))
		}
		shown++
	}
	for shown < eventsLines {
		lines = append(lines, row(""))
		shown++
	}
	return lines
}

// renderClusterStepRow renders a single cluster-install step row into a box row string.
func renderClusterStepRow(
	i int,
	s hlClusterStep,
	clusterCur int,
	spinFrame int,
	pulseClr lipgloss.Color,
	inner int,
	row func(string) string,
	st func(lipgloss.Color, bool, string) string,
) string {
	emoji := s.emoji
	if emoji == "" {
		emoji = "⚙"
	}
	emoji = padEmoji(emoji)
	var nameStr string
	switch {
	case s.done && s.failed:
		nameStr = st(clrRed, true, s.name)
	case s.done:
		nameStr = st(clrGray, false, s.name)
	case i == clusterCur:
		nameStr = st(clrWhite, true, s.name)
	default:
		nameStr = st(clrDim, false, s.name)
	}
	var icon string
	var iconClr lipgloss.Color
	switch {
	case s.done && s.failed:
		icon, iconClr = "✗", clrRed
	case s.done:
		icon, iconClr = "✓", clrGreen
	case i == clusterCur:
		icon, iconClr = spinnerFrames[spinFrame%len(spinnerFrames)], clrAmber
	default:
		icon, iconClr = "○", clrDim
	}
	var iconRendered string
	if i == clusterCur && !s.done {
		iconRendered = lipgloss.NewStyle().Foreground(pulseClr).Bold(true).Render(icon)
	} else {
		iconRendered = st(iconClr, false, icon)
	}
	numStr := st(clrDim, false, fmt.Sprintf("  %2d  ", i+1))
	line := numStr + emoji + " " + nameStr
	gap := inner - visW(line) - visW(iconRendered) - 2
	if gap < 1 {
		gap = 1
	}
	return row(line + strings.Repeat(" ", gap) + iconRendered + " ")
}

func (h homelabUIModel) viewClusterInstall() string {
	w := h.hlW()
	hh := h.height
	if hh < 24 {
		hh = 24
	}
	inner, top, mid, bot, row, st := hlBox(w)

	steps := h.clusterSteps
	doneCount := 0
	for _, s := range steps {
		if s.done {
			doneCount++
		}
	}
	total := len(steps)

	logo := st(clrTitle, true, "  ⎈  proxkube HomeLab")
	clusterPart := st(clrGray, false, "  cluster: ") + st(clrBlue, true, h.cfg.ClusterName)
	phasePart := st(clrAmber, false, "  Phase 1/2")
	logoRow := logo + clusterPart + phasePart

	barWidth := 28
	filled := 0
	if total > 0 {
		filled = doneCount * barWidth / total
	}
	bar := st(clrGreen, false, strings.Repeat("█", filled)) +
		st(clrDim, false, strings.Repeat("░", barWidth-filled))
	pct := 0
	if total > 0 {
		pct = doneCount * 100 / total
	}
	pctStr := st(clrWhite, true, fmt.Sprintf(" %3d%%", pct))
	stepCount := st(clrGray, false, fmt.Sprintf(" (%d/%d)", doneCount, total))
	runPart := ""
	if h.clusterCur < len(steps) && !steps[h.clusterCur].done {
		runPart = st(clrAmber, false, "   › "+strTrunc(steps[h.clusterCur].name, 30))
	}
	progressRow := "  " + bar + pctStr + stepCount + runPart

	stepsShown := total
	if stepsShown == 0 {
		stepsShown = 1
	}
	eventsLines := hh - (1 + 2 + 1 + 1 + stepsShown + 1 + 1 + 1 + 1 + 1)
	if eventsLines < 3 {
		eventsLines = 3
	}

	spinFrame := h.spinFrame
	pulseClr := clrPulse[spinFrame%len(clrPulse)]

	var lines []string
	lines = append(lines, top)
	lines = append(lines, row(logoRow))
	lines = append(lines, row(progressRow))
	lines = append(lines, mid)
	lines = append(lines, row("  "+st(clrAccent, true, "STEPS")))

	if total == 0 {
		spinStr := lipgloss.NewStyle().Foreground(pulseClr).Bold(true).Render(
			spinnerFrames[spinFrame%len(spinnerFrames)])
		lines = append(lines, row("  "+spinStr+"  "+st(clrWhite, true, "Bootstrapping cluster…")))
	} else {
		for i, s := range steps {
			lines = append(lines, renderClusterStepRow(i, s, h.clusterCur, spinFrame, pulseClr, inner, row, st))
		}
	}

	lines = append(lines, mid)
	var scrollHintStr string
	if h.evPinned {
		scrollHintStr = "↑/↓ scroll · ctrl+c abort"
	} else {
		scrollHintStr = "G end · ↑/↓ scroll · ctrl+c abort"
	}
	scrollHint := st(clrDim, false, "  "+scrollHintStr)
	evHeader := "  " + st(clrAccent, true, "📋  EVENTS")
	lines = append(lines, row(evHeader+strings.Repeat(" ", max0(inner-visW(evHeader)-visW(scrollHint)-1))+scrollHint+" "))

	lines = renderEventLines(lines, h.liveLines, h.evPinned, h.evScroll, eventsLines, inner, row, st)

	lines = append(lines, mid)
	footerLeft := "  " + st(clrDim, false, "ctrl+c") + st(clrGray, false, " abort")
	clusterLogHint := ""
	if h.logPath != "" {
		clusterLogHint = st(clrDim, false, "log: "+h.logPath+"  ")
	} else {
		clusterLogHint = st(clrDim, false, "proxkube  ")
	}
	fGap := inner - visW(footerLeft) - visW(clusterLogHint)
	if fGap < 1 {
		fGap = 1
	}
	lines = append(lines, row(footerLeft+strings.Repeat(" ", fGap)+clusterLogHint))
	lines = append(lines, bot)

	return strings.Join(lines, "\n")
}

// addonPhase pairs an hlItem with its index in h.items.
type addonPhase struct {
	item hlItem
	idx  int
}

// renderAddonPhaseRow renders a single addon row for the viewRunning screen.
func renderAddonPhaseRow(
	phaseIdx int, // index within phases slice (curPhase comparison)
	phaseNum int, // 1-based display number (i+1)
	ph addonPhase,
	curPhase int,
	spinFrame int,
	pulseClr lipgloss.Color,
	inner int,
	row func(string) string,
	st func(lipgloss.Color, bool, string) string,
) string {
	emoji := padEmoji(addonEmoji(ph.item.name))
	isCur := phaseIdx == curPhase
	var nameStr string
	switch {
	case ph.item.done && ph.item.failed:
		nameStr = st(clrRed, true, fmt.Sprintf("%-22s", ph.item.name))
	case ph.item.done:
		nameStr = st(clrGray, false, fmt.Sprintf("%-22s", ph.item.name))
	case isCur:
		nameStr = st(clrWhite, true, fmt.Sprintf("%-22s", ph.item.name))
	default:
		nameStr = st(clrDim, false, fmt.Sprintf("%-22s", ph.item.name))
	}
	var statusLine string
	switch {
	case ph.item.done && ph.item.failed:
		statusLine = st(clrRed, true, fmt.Sprintf("%-14s", "failed"))
	case ph.item.done:
		statusLine = st(clrGreen, false, fmt.Sprintf("%-14s", "installed"))
	case isCur:
		statusLine = st(clrAmber, false, fmt.Sprintf("%-14s", "installing…"))
	default:
		statusLine = st(clrDim, false, fmt.Sprintf("%-14s", "waiting"))
	}
	var icon string
	var iconClr lipgloss.Color
	switch {
	case ph.item.done && ph.item.failed:
		icon, iconClr = "✗", clrRed
	case ph.item.done:
		icon, iconClr = "✓", clrGreen
	case isCur:
		icon, iconClr = spinnerFrames[spinFrame%len(spinnerFrames)], clrAmber
	default:
		icon, iconClr = "○", clrDim
	}
	var iconRendered string
	if isCur && !ph.item.done {
		iconRendered = lipgloss.NewStyle().Foreground(pulseClr).Bold(true).Render(icon)
	} else {
		iconRendered = st(iconClr, false, icon)
	}
	numStr := st(clrDim, false, fmt.Sprintf("   %2d  ", phaseNum))
	line := numStr + emoji + " " + nameStr + "  " + statusLine
	gap := inner - visW(line) - visW(iconRendered) - 2
	if gap < 1 {
		gap = 1
	}
	return row(line + strings.Repeat(" ", gap) + iconRendered + " ")
}

// renderRunningAddonList appends category-grouped addon rows to lines.
func renderRunningAddonList(
	lines []string,
	phases []addonPhase,
	curPhase int,
	spinFrame int,
	pulseClr lipgloss.Color,
	inner int,
	row func(string) string,
	st func(lipgloss.Color, bool, string) string,
) []string {
	categoryOrder := []string{"Infrastructure", "Storage", "Security", "Observability", "GitOps & Dev", "Apps"}
	type phaseEntry struct {
		ph       addonPhase
		phaseIdx int
	}
	phasesByCategory := map[string][]phaseEntry{}
	for i, ph := range phases {
		cat := addonCategory(ph.item.name)
		if cat == "" {
			cat = "Other"
		}
		phasesByCategory[cat] = append(phasesByCategory[cat], phaseEntry{ph, i})
	}
	for _, cat := range categoryOrder {
		group, ok := phasesByCategory[cat]
		if !ok {
			continue
		}
		divLen := inner - 4 - len(cat)
		if divLen < 2 {
			divLen = 2
		}
		catHeader := "  " + st(clrDim, false, "─ ") + st(clrMuted, false, cat) + st(clrDim, false, " "+strings.Repeat("─", divLen))
		lines = append(lines, row(catHeader))
		for _, entry := range group {
			lines = append(lines, renderAddonPhaseRow(entry.phaseIdx, entry.phaseIdx+1, entry.ph, curPhase, spinFrame, pulseClr, inner, row, st))
		}
	}
	return lines
}

// buildAddonPhases builds the ordered slice of pending addon phases from
// h.items, and returns both the slice and the index of the currently active
// phase within that slice.
func (h homelabUIModel) buildAddonPhases() (phases []addonPhase, curPhase int) {
	for i, item := range h.items {
		if !item.selected || item.installed {
			continue
		}
		if i == h.currentIdx {
			curPhase = len(phases)
		}
		phases = append(phases, addonPhase{item, i})
	}
	return phases, curPhase
}

// renderProgressBar returns the styled progress-bar row string for the running view.
func renderProgressBar(
	phases []addonPhase,
	installSeq int,
	currentName string,
	st func(lipgloss.Color, bool, string) string,
) string {
	total := len(phases)
	doneCount := 0
	for _, ph := range phases {
		if ph.item.done {
			doneCount++
		}
	}
	barWidth := 28
	filled := 0
	if total > 0 {
		filled = doneCount * barWidth / total
	}
	bar := st(clrGreen, false, strings.Repeat("█", filled)) +
		st(clrDim, false, strings.Repeat("░", barWidth-filled))
	pct := 0
	if total > 0 {
		pct = doneCount * 100 / total
	}
	pctStr := st(clrWhite, true, fmt.Sprintf(" %3d%%", pct))
	stepCount := st(clrGray, false, fmt.Sprintf(" (%d/%d)", installSeq, total))
	runPart := ""
	if currentName != "" {
		runPart = st(clrAmber, false, "   › "+currentName)
	}
	return "  " + bar + pctStr + stepCount + runPart
}

func (h homelabUIModel) viewRunning() string {
	w := h.hlW()
	hh := h.height
	if hh < 24 {
		hh = 24
	}
	inner, top, mid, bot, row, st := hlBox(w)

	phases, curPhase := h.buildAddonPhases()
	total := len(phases)

	logo := st(clrTitle, true, "  ⎈  proxkube HomeLab")
	clusterPart := st(clrGray, false, "  cluster: ") + st(clrBlue, true, h.cfg.ClusterName)
	phasePart := st(clrAmber, false, "  Phase 2/2")
	logoRow := logo + clusterPart + phasePart

	currentName := ""
	if h.currentIdx < len(h.items) {
		currentName = h.items[h.currentIdx].name
	}
	progressRow := renderProgressBar(phases, h.installSeq, currentName, st)

	catSeen := map[string]bool{}
	for _, ph := range phases {
		if c := addonCategory(ph.item.name); c != "" {
			catSeen[c] = true
		}
	}
	catHeaderCount := len(catSeen)
	eventsLines := hh - (10 + total + catHeaderCount)
	if eventsLines < 3 {
		eventsLines = 3
	}

	spinFrame := h.spinFrame
	pulseClr := clrPulse[spinFrame%len(clrPulse)]

	var lines []string
	lines = append(lines, top)
	lines = append(lines, row(logoRow))
	lines = append(lines, row(progressRow))
	lines = append(lines, mid)
	lines = append(lines, row("  "+st(clrAccent, true, "ADDONS")))

	lines = renderRunningAddonList(lines, phases, curPhase, spinFrame, pulseClr, inner, row, st)

	lines = append(lines, mid)
	var scrollHintStr string
	if h.evPinned {
		scrollHintStr = "↑/↓ scroll · ctrl+c abort"
	} else {
		scrollHintStr = "G end · ↑/↓ scroll · ctrl+c abort"
	}
	scrollHint := st(clrDim, false, "  "+scrollHintStr)
	evHeader := "  " + st(clrAccent, true, "📋  EVENTS")
	lines = append(lines, row(evHeader+strings.Repeat(" ", max0(inner-visW(evHeader)-visW(scrollHint)-1))+scrollHint+" "))

	lines = renderEventLines(lines, h.liveLines, h.evPinned, h.evScroll, eventsLines, inner, row, st)

	lines = append(lines, mid)
	footerLeft := "  " + st(clrDim, false, "ctrl+c") + st(clrGray, false, " abort")
	logHint := ""
	if h.logPath != "" {
		logHint = st(clrDim, false, "log: "+h.logPath+"  ")
	} else {
		logHint = st(clrDim, false, "proxkube  ")
	}
	fGap := inner - visW(footerLeft) - visW(logHint)
	if fGap < 1 {
		fGap = 1
	}
	lines = append(lines, row(footerLeft+strings.Repeat(" ", fGap)+logHint))
	lines = append(lines, bot)

	return strings.Join(lines, "\n")
}

// renderSummaryItemRow renders one addon row for the summary view.
func renderSummaryItemRow(
	item hlItem,
	inner int,
	row func(string) string,
	st func(lipgloss.Color, bool, string) string,
) string {
	var iconStr, nameStr, statusStr string
	emoji := padEmoji(addonEmoji(item.name))
	catStr := lipgloss.NewStyle().Foreground(clrDim).Render(fmt.Sprintf("%-14s", addonCategory(item.name)))
	switch {
	case item.installed:
		iconStr = st(clrMuted, false, "●")
		nameStr = st(clrMuted, false, fmt.Sprintf("%-22s", item.name))
		statusStr = st(clrMuted, false, fmt.Sprintf("%-14s", "installed"))
	case !item.selected:
		iconStr = st(clrDim, false, "○")
		nameStr = st(clrDim, false, fmt.Sprintf("%-22s", item.name))
		statusStr = st(clrDim, false, fmt.Sprintf("%-14s", "skipped"))
	case item.failed:
		errMsg := ""
		if item.err != nil {
			errMsg = item.err.Error()
			if len(errMsg) > 40 {
				errMsg = errMsg[:40] + "…"
			}
		}
		iconStr = st(clrRed, true, "✗")
		nameStr = st(clrRed, true, fmt.Sprintf("%-22s", item.name))
		statusStr = st(clrDim, false, fmt.Sprintf("%-14s", errMsg))
	case item.done:
		iconStr = st(clrGreen, false, "✓")
		nameStr = st(clrGray, false, fmt.Sprintf("%-22s", item.name))
		statusStr = st(clrGreen, false, fmt.Sprintf("%-14s", "installed"))
	default:
		iconStr = st(clrDim, false, "·")
		nameStr = st(clrDim, false, fmt.Sprintf("%-22s", item.name))
		statusStr = st(clrDim, false, fmt.Sprintf("%-14s", "not reached"))
	}
	lineContent := "  " + iconStr + "  " + emoji + " " + nameStr + "  " + statusStr
	gap := inner - visW(lineContent) - visW(catStr) - 2
	if gap < 1 {
		gap = 1
	}
	return row(lineContent + strings.Repeat(" ", gap) + catStr + " ")
}

// renderSummaryCredentials appends a CREDENTIALS section showing the status
// of the auto-secrets-write step + the kubectl one-liner to retrieve the
// Authentik bootstrap password (which the user needs to log in to Vault, the
// only password not gated behind another login).
func (h homelabUIModel) renderSummaryCredentials(
	lines []string,
	row func(string) string,
	st func(lipgloss.Color, bool, string) string,
) []string {
	hasAuthentik := false
	for _, item := range h.items {
		if item.name == "authentik" && (item.installed || item.done) && !item.failed {
			hasAuthentik = true
		}
	}
	if !hasAuthentik {
		return lines
	}

	lines = append(lines, row(""))
	lines = append(lines, row("  "+st(clrAccent, true, "CREDENTIALS")))

	switch {
	case !h.secretsDone:
		lines = append(lines, row("  "+st(clrAmber, false, "⏳ ")+st(clrGray, false, "Persisting addon secrets to Vault…")))
	case h.secretsErr != nil:
		lines = append(lines, row("  "+st(clrRed, false, "✗ ")+st(clrGray, false, "secrets write: "+h.secretsErr.Error())))
	default:
		lines = append(lines, row("  "+st(clrGreen, false, "✓ ")+st(clrGray, false, "Addon secrets persisted to Vault under ")+st(clrAccent, false, "secret/proxkube/"+h.cfg.ClusterName+"/")))
	}

	lines = append(lines, row(""))
	lines = append(lines, row("  "+st(clrGray, false, "Authentik bootstrap password (akadmin):")))
	lines = append(lines, row("  "+st(clrAccent, false, "kubectl get secret -n authentik authentik -o jsonpath='{.data.AUTHENTIK_BOOTSTRAP_PASSWORD}' | base64 -d")))

	return lines
}

// renderSummaryServices appends service-URL rows to lines when domain is
// configured and any addon has a URL.
func renderSummaryServices(
	lines []string,
	items []hlItem,
	cfg runtimeConfig,
	row func(string) string,
	st func(lipgloss.Color, bool, string) string,
) []string {
	domain := strings.TrimSpace(envString(cfg, "CLOUDFLARE_DOMAIN"))
	if domain == "" {
		domain = strings.TrimSpace(envString(cfg, "ADDON_TRAEFIK_ACME_DOMAIN"))
	}
	if domain == "" {
		return lines
	}
	var urls []string
	for _, item := range items {
		if !item.done && !item.installed {
			continue
		}
		if u := addonURL(cfg, item.name, domain); u != "" {
			urls = append(urls, fmt.Sprintf("%-20s https://%s", item.name, u))
		}
	}
	if len(urls) == 0 {
		return lines
	}
	lines = append(lines, row(""))
	lines = append(lines, row("  "+st(clrAccent, true, "SERVICES")))
	for _, u := range urls {
		lines = append(lines, row("  "+st(clrGreen, false, "🌐 ")+st(clrAccent, false, u)))
	}
	return lines
}

type summaryCounts struct {
	ok, fail, skip, already int
}

func (h homelabUIModel) addonCounts() summaryCounts {
	var c summaryCounts
	for _, item := range h.items {
		switch {
		case item.installed:
			c.already++
		case !item.selected:
			c.skip++
		case item.failed:
			c.fail++
		case item.done:
			c.ok++
		}
	}
	return c
}

func (h homelabUIModel) summaryClusterStatusRows(row hlRowFn, st hlStFn) []string {
	if !h.clusterInstallDone {
		return nil
	}
	if h.clusterInstallFailed {
		errMsg := ""
		if h.clusterInstallErr != nil {
			errMsg = h.clusterInstallErr.Error()
			if len(errMsg) > 50 {
				errMsg = errMsg[:50] + "…"
			}
		}
		return []string{
			row("  " + st(clrRed, true, "✗") + "  " + st(clrWhite, true, "Cluster bootstrap") + "  " + st(clrDim, false, errMsg)),
			row(""),
		}
	}
	return []string{
		row("  " + st(clrGreen, false, "✓") + "  " + st(clrWhite, true, "Cluster bootstrap") + "  " + st(clrGray, false, "VMs created, Kubernetes running")),
		row(""),
	}
}

func (h homelabUIModel) summaryAddonRows(inner int, row hlRowFn, st hlStFn) []string {
	vis := h.summaryVisLines()
	n := len(h.items)
	maxScroll := n - vis
	if maxScroll < 0 {
		maxScroll = 0
	}
	scroll := h.sumScroll
	if scroll > maxScroll {
		scroll = maxScroll
	}
	end := scroll + vis
	if end > n {
		end = n
	}
	var lines []string
	shown := 0
	for _, item := range h.items[scroll:end] {
		lines = append(lines, renderSummaryItemRow(item, inner, row, st))
		shown++
	}
	for shown < vis {
		lines = append(lines, row(""))
		shown++
	}
	return lines
}

func (h homelabUIModel) viewSummary() string {
	w := h.hlW()
	hh := h.height
	if hh < 10 {
		hh = 10
	}
	inner, top, mid, bot, row, st := hlBox(w)

	counts := h.addonCounts()

	statusPart := st(clrGreen, true, "  ✓ Complete")
	if h.clusterInstallFailed || counts.fail > 0 {
		statusPart = st(clrRed, true, "  ✗ Failed")
	}

	lines := []string{top}
	lines = append(lines, row(st(clrTitle, true, "  ⎈  proxkube HomeLab")+statusPart))
	lines = append(lines, mid)
	lines = append(lines, h.summaryClusterStatusRows(row, st)...)
	lines = append(lines, row("  "+st(clrAccent, true, "ADDONS")))
	lines = append(lines, h.summaryAddonRows(inner, row, st)...)
	lines = append(lines, mid)

	stats := fmt.Sprintf("  Installed: %d   Failed: %d   Skipped: %d   Already: %d",
		counts.ok, counts.fail, counts.skip, counts.already)
	lines = append(lines, row(st(clrGray, false, stats)))

	if h.clusterInstallDone && !h.clusterInstallFailed {
		lines = append(lines, row(""))
		lines = append(lines, row("  "+st(clrAccent, true, core.KubeconfigCommand(runtime.GOOS, h.cfg.KubeconfigPath))))
	}

	lines = renderSummaryServices(lines, h.items, h.cfg, row, st)
	lines = h.renderSummaryCredentials(lines, row, st)

	footerLeft := "  " + st(clrDim, false, "↑↓") + st(clrGray, false, " scroll  ") +
		st(clrDim, false, "q / esc") + st(clrGray, false, " back to menu")
	footerRight := st(clrDim, false, "proxkube  ")
	fGap := inner - visW(footerLeft) - visW(footerRight)
	if fGap < 1 {
		fGap = 1
	}
	lines = append(lines, row(footerLeft+strings.Repeat(" ", fGap)+footerRight))
	lines = append(lines, bot)

	content := strings.Join(lines, "\n")
	topPad := (hh - len(lines)) / 2
	if topPad < 1 {
		topPad = 1
	}
	var sb strings.Builder
	for i := 0; i < topPad; i++ {
		sb.WriteByte('\n')
	}
	sb.WriteString(content)
	return sb.String()
}

// ─── OIDC prompt ─────────────────────────────────────────────────────────────

func (h homelabUIModel) viewOIDCPrompt() string {
	w := h.hlW()
	inner := w - 4
	title := etcdTitleStyle.Render("  🔑  OIDC Integration — " + h.cfg.ClusterName)
	border := etcdDimStyle.Render("  " + strings.Repeat("─", inner))

	var lines []string
	lines = append(lines, "", title, border, "")
	lines = append(lines,
		"  "+etcdGreenStyle.Render("✓  Authentik is installed on your cluster."),
		"",
		"  "+etcdHeaderStyle.Render("Configure OIDC integration now?"),
		"",
		"  "+etcdMutedStyle.Render("This will:"),
		"  "+etcdMutedStyle.Render("  • Create an OAuth2 provider + application in Authentik"),
		"  "+etcdMutedStyle.Render("  • Patch kube-apiserver on all control planes with --oidc-* flags"),
		"  "+etcdMutedStyle.Render("  • Enable kubectl login with real user identities instead of service-account tokens"),
		"",
		"  "+etcdDimStyle.Render("You can also run this later via Security → OIDC Integration."),
	)
	for len(lines) < h.height-3 {
		lines = append(lines, "")
	}
	lines = append(lines, border, "  "+etcdDimStyle.Render("y  configure now    n / esc  skip to summary"))
	return strings.Join(lines, "\n")
}
