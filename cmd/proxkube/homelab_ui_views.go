package main

import (
	"fmt"
	"strings"

	homelabview "github.com/MarcelSchindel/proxkube/internal/views/homelab"
	"github.com/charmbracelet/lipgloss"
)

// ─── view helpers ─────────────────────────────────────────────────────────────

// hlBox sets up the installer-identical box-drawing helpers for a given width.
// inner = w-2; top/mid/bot are full-width border strings; row wraps content in ┃…┃;
// st applies a color+bold style.
func hlBox(w int) (
	inner int,
	top, mid, bot string,
	row func(string) string,
	st func(lipgloss.Color, bool, string) string,
) {
	inner = w - 2
	bdr := func(s string) string { return lipgloss.NewStyle().Foreground(clrBorder).Render(s) }
	top = bdr("┏" + strings.Repeat("━", inner) + "┓")
	mid = bdr("┣" + strings.Repeat("━", inner) + "┫")
	bot = bdr("┗" + strings.Repeat("━", inner) + "┛")
	row = func(content string) string {
		pad := inner - visW(content)
		if pad < 0 {
			pad = 0
		}
		return bdr("┃") + content + strings.Repeat(" ", pad) + bdr("┃")
	}
	st = func(clr lipgloss.Color, bold bool, s string) string {
		sty := lipgloss.NewStyle().Foreground(clr)
		if bold {
			sty = sty.Bold(true)
		}
		return sty.Render(s)
	}
	return
}

// ─── view ─────────────────────────────────────────────────────────────────────

func (h homelabUIModel) view() string {
	switch h.sub {
	case hlSubCheck:
		return h.viewLoading("Checking cluster state…")
	case hlSubMode:
		return h.viewMode()
	case hlSubPlan:
		return h.viewPlan()
	case hlSubExposure:
		return h.viewExposure()
	case hlSubPreflightRun:
		return h.viewLoading("Validating API tokens…")
	case hlSubPreflightResult:
		return h.viewPreflight()
	case hlSubClusterInstall:
		return h.viewClusterInstall()
	case hlSubRunning:
		return h.viewRunning()
	case hlSubSummary:
		return h.viewSummary()
	case hlSubOIDCPrompt:
		return h.viewOIDCPrompt()
	case hlSubOIDCRun:
		h.oidcUI.width = h.width
		h.oidcUI.height = h.height
		return h.oidcUI.view()
	}
	return ""
}

// hlW returns terminal width, minimum 80.
func (h homelabUIModel) hlW() int {
	if h.width > 80 {
		return h.width
	}
	return 80
}

func (h homelabUIModel) viewLoading(label string) string {
	w := h.hlW()
	inner, top, mid, bot, row, st := hlBox(w)
	_ = inner

	spinFrame := h.spinFrame
	pulseClr := clrPulse[spinFrame%len(clrPulse)]
	spinStr := lipgloss.NewStyle().Foreground(pulseClr).Bold(true).Render(
		spinnerFrames[spinFrame%len(spinnerFrames)])

	lines := []string{
		top,
		row(st(clrTitle, true, "  ⎈  proxkube HomeLab")),
		mid,
		row("  " + spinStr + "  " + st(clrGray, false, label)),
		bot,
	}
	hh := h.height
	if hh < 10 {
		hh = 10
	}
	topPad := (hh - len(lines)) / 2
	if topPad < 1 {
		topPad = 1
	}
	var sb strings.Builder
	for i := 0; i < topPad; i++ {
		sb.WriteByte('\n')
	}
	sb.WriteString(strings.Join(lines, "\n"))
	return sb.String()
}

type modeCardOption struct {
	title string
	tag   string
	desc  []string
}

// renderModeCard renders a single network-mode selection card into a slice of
// terminal-width rows. sel indicates whether this card is currently focused.
func renderModeCard(opt modeCardOption, sel bool, cardW int) []string {
	var bdr, titleSty, tagSty, bodySty lipgloss.Style
	if sel {
		bdr = lipgloss.NewStyle().Foreground(clrAccent)
		titleSty = lipgloss.NewStyle().Foreground(clrWhite).Bold(true)
		tagSty = lipgloss.NewStyle().Foreground(clrGreen)
		bodySty = lipgloss.NewStyle().Foreground(clrGray)
	} else {
		bdr = lipgloss.NewStyle().Foreground(clrDim)
		titleSty = lipgloss.NewStyle().Foreground(clrDim)
		tagSty = lipgloss.NewStyle().Foreground(clrDim)
		bodySty = lipgloss.NewStyle().Foreground(clrDim)
	}

	rows := make([]string, 0, 4+len(opt.desc)+1)
	rows = append(rows, bdr.Render("┌"+strings.Repeat("─", cardW-2)+"┐"))
	cur := "  "
	if sel {
		cur = "▶ "
	}
	tl := cur + opt.title
	if len(tl) > cardW-4 {
		tl = tl[:cardW-4]
	}
	rows = append(rows, bdr.Render("│ ")+titleSty.Render(fmt.Sprintf("%-*s", cardW-4, tl))+bdr.Render(" │"))
	tg := "  " + opt.tag
	if len(tg) > cardW-4 {
		tg = tg[:cardW-4]
	}
	rows = append(rows, bdr.Render("│ ")+tagSty.Render(fmt.Sprintf("%-*s", cardW-4, tg))+bdr.Render(" │"))
	rows = append(rows, bdr.Render("│"+strings.Repeat(" ", cardW-2)+"│"))
	for _, l := range opt.desc {
		if len(l) > cardW-4 {
			l = l[:cardW-4]
		}
		rows = append(rows, bdr.Render("│ ")+bodySty.Render(fmt.Sprintf("%-*s", cardW-4, l))+bdr.Render(" │"))
	}
	rows = append(rows, bdr.Render("└"+strings.Repeat("─", cardW-2)+"┘"))
	return rows
}

func (h homelabUIModel) viewMode() string {
	w := h.hlW()
	inner, top, mid, bot, row, st := hlBox(w)

	options := []modeCardOption{
		{
			title: "NodePort  (Hetzner / single public IP)",
			tag:   "recommended for Hetzner dedicated",
			desc: []string{
				"Traefik binds on NodePort 80 / 443.",
				"No MetalLB needed — traffic reaches",
				"Traefik via port-forwarding on the",
				"Proxmox host or a Hetzner Firewall rule.",
			},
		},
		{
			title: "MetalLB  (bare-metal with IP pool)",
			tag:   "requires additional routable IPs",
			desc: []string{
				"MetalLB announces a virtual IP via ARP.",
				"Traefik gets a real LoadBalancer IP.",
				"Needs a routed IP subnet or additional",
				"IPs assigned to your bare-metal nodes.",
			},
		},
	}

	cardW := (inner - 4) / 2
	if cardW < 30 {
		cardW = 30
	}

	cardRows := make([][]string, len(options))
	for i, opt := range options {
		cardRows[i] = renderModeCard(opt, h.modeCur == i, cardW)
	}

	var lines []string
	lines = append(lines, top)
	lines = append(lines, row(st(clrTitle, true, "  ⎈  proxkube HomeLab")+st(clrGray, false, "  Network Mode")))
	lines = append(lines, mid)
	lines = append(lines, row("  "+st(clrGray, false, "How should Traefik expose HTTP/HTTPS to the outside?")))
	lines = append(lines, row(""))

	maxRows := len(cardRows[0])
	if len(cardRows[1]) > maxRows {
		maxRows = len(cardRows[1])
	}
	for r := 0; r < maxRows; r++ {
		left, right := "", ""
		if r < len(cardRows[0]) {
			left = cardRows[0][r]
		}
		if r < len(cardRows[1]) {
			right = cardRows[1][r]
		}
		padded := left + strings.Repeat(" ", max0(cardW-visW(left)+2))
		lines = append(lines, row("  "+padded+right))
	}
	lines = append(lines, row(""))
	lines = append(lines, mid)

	footerLeft := "  " + st(clrDim, false, "← →") + st(clrGray, false, " switch  ") +
		st(clrDim, false, "enter") + st(clrGray, false, " confirm  ") +
		st(clrDim, false, "q") + st(clrGray, false, " cancel")
	footerRight := st(clrDim, false, "proxkube  ")
	gap := inner - visW(footerLeft) - visW(footerRight)
	if gap < 1 {
		gap = 1
	}
	lines = append(lines, row(footerLeft+strings.Repeat(" ", gap)+footerRight))
	lines = append(lines, bot)

	hh := h.height
	if hh < 10 {
		hh = 10
	}
	topPad := (hh - len(lines)) / 2
	if topPad < 1 {
		topPad = 1
	}
	var sb strings.Builder
	for i := 0; i < topPad; i++ {
		sb.WriteByte('\n')
	}
	sb.WriteString(strings.Join(lines, "\n"))
	return sb.String()
}

func (h homelabUIModel) viewPreflight() string {
	w := h.hlW()
	inner, top, mid, bot, row, st := hlBox(w)

	hasInvalid := false
	hasMissing := false
	for _, r := range h.pfResults {
		switch r.Status {
		case pfInvalid, pfError:
			hasInvalid = true
		case pfMissing:
			hasMissing = true
		}
	}

	var lines []string
	lines = append(lines, top)
	lines = append(lines, row(st(clrTitle, true, "  ⎈  proxkube HomeLab")+st(clrGray, false, "  Preflight Check")))
	lines = append(lines, mid)

	for _, r := range h.pfResults {
		var icon string
		var iconClr lipgloss.Color
		switch r.Status {
		case pfOK:
			icon, iconClr = "✓", clrGreen
		case pfMissing:
			icon, iconClr = "⚠", clrAmber
		case pfInvalid:
			icon, iconClr = "✗", clrRed
		default:
			icon, iconClr = "?", clrDim
		}
		addonStr := ""
		if len(r.Addons) > 0 {
			addonStr = "  " + st(clrMuted, false, "("+strings.Join(r.Addons, ", ")+")")
		}
		iconStr := lipgloss.NewStyle().Foreground(iconClr).Bold(true).Render(icon + "  ")
		nameStr := lipgloss.NewStyle().Foreground(iconClr).Render(fmt.Sprintf("%-32s", r.Name))
		lines = append(lines, row("  "+iconStr+nameStr+addonStr))

		detailClr := clrGray
		if r.Status == pfInvalid || r.Status == pfError {
			detailClr = clrRed
		}
		lines = append(lines, row("     "+st(detailClr, false, r.Detail)))
		lines = append(lines, row(""))
	}

	lines = append(lines, mid)

	switch {
	case hasInvalid:
		lines = append(lines, row("  "+st(clrRed, true, "✗ One or more tokens are invalid.")+
			"  "+st(clrDim, false, "Fix them in Config Editor or proceed at your own risk.")))
	case hasMissing:
		lines = append(lines, row("  "+
			lipgloss.NewStyle().Foreground(clrAmber).Bold(true).Render("⚠ Some tokens are missing.")+
			"  "+st(clrDim, false, "Affected addons will install but won't connect.")))
	default:
		lines = append(lines, row("  "+st(clrGreen, true, "✓ All checks passed — ready to install.")))
	}
	lines = append(lines, row(""))

	var installStr, backStr string
	if h.pfCursor == 0 {
		installStr = lipgloss.NewStyle().Foreground(clrAccent).Bold(true).Render("[ Install ]")
		backStr = st(clrDim, false, "  Back to plan")
	} else {
		installStr = st(clrDim, false, "  Install")
		backStr = lipgloss.NewStyle().Foreground(clrAccent).Bold(true).Render("[ Back to plan ]")
	}
	lines = append(lines, row("  "+installStr+"    "+backStr))

	footerLeft := "  " + st(clrDim, false, "← →") + st(clrGray, false, " switch  ") +
		st(clrDim, false, "enter") + st(clrGray, false, " confirm  ") +
		st(clrDim, false, "esc") + st(clrGray, false, " back")
	footerRight := st(clrDim, false, "proxkube  ")
	gap := inner - visW(footerLeft) - visW(footerRight)
	if gap < 1 {
		gap = 1
	}
	lines = append(lines, row(footerLeft+strings.Repeat(" ", gap)+footerRight))
	lines = append(lines, bot)

	hh := h.height
	if hh < 10 {
		hh = 10
	}
	topPad := (hh - len(lines)) / 2
	if topPad < 1 {
		topPad = 1
	}
	var sb strings.Builder
	for i := 0; i < topPad; i++ {
		sb.WriteByte('\n')
	}
	sb.WriteString(strings.Join(lines, "\n"))
	return sb.String()
}

func (h homelabUIModel) viewPlan() string {
	items := make([]homelabview.StackItem, len(h.items))
	selected := make(map[string]bool)
	for i, it := range h.items {
		items[i] = homelabview.StackItem{
			Key:       it.name,
			Name:      it.name,
			Emoji:     padEmoji(addonEmoji(it.name)),
			Category:  addonCategory(it.name),
			Installed: it.installed,
		}
		if !it.installed {
			selected[it.name] = it.selected
		}
	}

	netMode := "NodePort"
	if h.netMode == hlModeLB {
		netMode = "MetalLB"
	}
	domain := strings.TrimSpace(envString(h.cfg, "CLOUDFLARE_DOMAIN"))
	if domain == "" {
		domain = strings.TrimSpace(envString(h.cfg, "ADDON_TRAEFIK_ACME_DOMAIN"))
	}

	vm := homelabview.New(items)
	vm.Selected = selected
	vm.Preset = homelabview.PresetCustom
	vm.NetworkMode = netMode
	vm.Domain = domain
	vm.Target = "onprem"
	vm.SetSize(h.width, h.height)
	return vm.View()
}

func (h homelabUIModel) viewExposure() string {
	w := h.hlW()
	inner, top, mid, bot, row, st := hlBox(w)

	n := len(h.exposureAddons)
	publicCount, tailnetCount := 0, 0
	for _, a := range h.exposureAddons {
		if h.exposureMap[a] == exposureTailnet {
			tailnetCount++
		} else {
			publicCount++
		}
	}

	lines := make([]string, 0, 10+len(h.exposureAddons))
	lines = append(lines, top)
	lines = append(lines, row(st(clrTitle, true, "  ⎈  proxkube HomeLab")+
		st(clrGray, false, "  step: Addon Exposure")))
	lines = append(lines, mid)

	lines = append(lines, row("  "+st(clrAccent, true, "EXPOSURE MODE")+
		st(clrGray, false, "  —  choose how each web UI is reachable")))
	lines = append(lines, row("    "+st(clrGreen, true, "● public")+st(clrDim, false, "   via Cloudflare DNS + public Traefik LoadBalancer")))
	lines = append(lines, row("    "+st(clrBlue, true, "● tailnet")+st(clrDim, false, "  via Tailscale MagicDNS + private Traefik LoadBalancer")))
	lines = append(lines, row(""))

	presetHint := "  " +
		st(clrDim, false, "a") + st(clrGray, false, " all public  ") +
		st(clrDim, false, "s") + st(clrGray, false, " secure preset  ") +
		st(clrDim, false, "t") + st(clrGray, false, " all tailnet")
	lines = append(lines, row(presetHint))
	lines = append(lines, mid)

	for i, name := range h.exposureAddons {
		isCursor := i == h.exposureCur
		mode := h.exposureMap[name]

		var dotClr lipgloss.Color
		var modeLabel string
		if mode == exposureTailnet {
			dotClr = clrBlue
			modeLabel = "tailnet"
		} else {
			dotClr = clrGreen
			modeLabel = "public"
		}

		emoji := padEmoji(addonEmoji(name))
		numStr := st(clrDim, false, fmt.Sprintf("  %2d  ", i+1))
		dot := lipgloss.NewStyle().Foreground(dotClr).Bold(true).Render("●")
		nameStr := lipgloss.NewStyle().Foreground(clrWhite).Render(fmt.Sprintf("%-22s", name))
		modeStr := lipgloss.NewStyle().Foreground(dotClr).Bold(true).Render(fmt.Sprintf("%-10s", modeLabel))
		catStr := lipgloss.NewStyle().Foreground(clrDim).Render(fmt.Sprintf("%-14s", addonCategory(name)))

		lineContent := numStr + dot + " " + emoji + " " + nameStr + modeStr

		if isCursor {
			cursorIcon := st(clrAccent, true, "▶")
			gap := inner - visW(lineContent) - visW(catStr) - visW(cursorIcon) - 4
			if gap < 1 {
				gap = 1
			}
			lineContent = cursorIcon + lineContent + strings.Repeat(" ", gap) + catStr + " " + cursorIcon + " "
		} else {
			gap := inner - visW(lineContent) - visW(catStr) - 2
			if gap < 1 {
				gap = 1
			}
			lineContent = " " + lineContent + strings.Repeat(" ", gap) + catStr + " "
		}
		lines = append(lines, row(lineContent))
	}

	lines = append(lines, mid)
	summary := fmt.Sprintf("  %s  %s %s   %s  %s %s   %s",
		st(clrGreen, true, "●"), st(clrWhite, true, fmt.Sprintf("%d", publicCount)), st(clrGray, false, "public"),
		st(clrBlue, true, "●"), st(clrWhite, true, fmt.Sprintf("%d", tailnetCount)), st(clrGray, false, "tailnet"),
		st(clrDim, false, fmt.Sprintf("of %d addon(s)", n)))
	lines = append(lines, row(summary))

	btnContent := st(clrAccent, true, "  Continue to preflight  →  press enter")
	lines = append(lines, row(btnContent))

	footerLeft := "  " + st(clrDim, false, "↑↓") + st(clrGray, false, " navigate  ") +
		st(clrDim, false, "space") + st(clrGray, false, " toggle  ") +
		st(clrDim, false, "a/s/t") + st(clrGray, false, " presets  ") +
		st(clrDim, false, "enter") + st(clrGray, false, " continue  ") +
		st(clrDim, false, "esc") + st(clrGray, false, " back")
	footerRight := st(clrDim, false, "proxkube  ")
	gap := inner - visW(footerLeft) - visW(footerRight)
	if gap < 1 {
		gap = 1
	}
	lines = append(lines, row(footerLeft+strings.Repeat(" ", gap)+footerRight))
	lines = append(lines, bot)

	return strings.Join(lines, "\n")
}
