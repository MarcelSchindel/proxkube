package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// ─── update ───────────────────────────────────────────────────────────────────

//nolint:gocognit // Linear msg-dispatcher across many sub-states; reads top-to-bottom.
func (h homelabUIModel) update(msg tea.Msg) (homelabUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case hlCheckMsg:
		return h.handleCheck(msg)

	case hlPreflightMsg:
		h.pfResults = msg.results
		h.pfCursor = 0
		h.sub = hlSubPreflightResult
		return h, nil

	case hlLineMsg:
		line := string(msg)
		h.liveLines = append(h.liveLines, line)
		if h.sub == hlSubClusterInstall {
			h = h.parseClusterLine(line)
		}
		if h.evPinned {
			h.evScroll = len(h.liveLines) // will be clamped in view
		}
		return h, h.streamReader

	case hlCSRApproveMsg:
		if msg.count == 0 {
			h.liveLines = append(h.liveLines, "  [pre-addon] kubelet CSRs already approved")
		} else {
			for _, name := range msg.names {
				h.liveLines = append(h.liveLines, fmt.Sprintf("  [pre-addon] approved kubelet CSR: %s", name))
			}
		}
		return h.startAddonInstalls()

	case hlDoneMsg:
		if h.sub == hlSubClusterInstall {
			return h.handleClusterDone(msg)
		}
		return h.handleAddonDone(msg)

	case oidcPrereqMsg, oidcLiveLineMsg, oidcDoneMsg:
		if h.sub == hlSubOIDCRun {
			h.oidcUI.width = h.width
			h.oidcUI.height = h.height
			h.oidcUI.spinFrame = h.spinFrame
			newOIDC, cmd := h.oidcUI.update(msg)
			h.oidcUI = newOIDC
			if h.oidcUI.backToMenu {
				h.oidcUI.backToMenu = false
				newH, secCmd := h.enterSummary()
				if cmd == nil {
					return newH, secCmd
				}
				return newH, tea.Batch(cmd, secCmd)
			}
			return h, cmd
		}

	case hlSecretsDoneMsg:
		h.secretsDone = true
		h.secretsErr = msg.err
		return h, nil

	case tea.KeyMsg:
		switch h.sub {
		case hlSubMode:
			return h.updateMode(msg)
		case hlSubPlan:
			return h.updatePlan(msg)
		case hlSubExposure:
			return h.updateExposure(msg)
		case hlSubPreflightResult:
			return h.updatePreflight(msg)
		case hlSubClusterInstall:
			return h.updateClusterInstall(msg)
		case hlSubOIDCPrompt:
			return h.updateOIDCPrompt(msg)
		case hlSubOIDCRun:
			return h.updateOIDCRun(msg)
		case hlSubSummary:
			return h.updateSummary(msg)
		case hlSubRunning:
			return h.updateRunning(msg)
		}
	}
	return h, nil
}

func (h homelabUIModel) updateClusterInstall(msg tea.KeyMsg) (homelabUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c":
		h.clusterInstallDone = true
		h.clusterInstallFailed = true
		h.clusterInstallErr = fmt.Errorf("aborted by user")
		h.sub = hlSubSummary
	case "up", "k":
		h.evPinned = false
		if h.evScroll > 0 {
			h.evScroll--
		}
	case "down", "j":
		h.evPinned = false
		h.evScroll++
	case "g", "home":
		h.evPinned = false
		h.evScroll = 0
	case "G", "end":
		h.evPinned = true
	}
	return h, nil
}

func (h homelabUIModel) updateOIDCPrompt(msg tea.KeyMsg) (homelabUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q", "esc", "n", "N":
		h.sub = hlSubSummary
	case "y", "Y", "enter":
		h.oidcUI = newOIDCUIModel(h.cfg)
		h.oidcUI.width = h.width
		h.oidcUI.height = h.height
		h.oidcUI.spinFrame = h.spinFrame
		h.sub = hlSubOIDCRun
		return h, h.oidcUI.loadCmd()
	}
	return h, nil
}

func (h homelabUIModel) updateOIDCRun(msg tea.KeyMsg) (homelabUIModel, tea.Cmd) {
	h.oidcUI.width = h.width
	h.oidcUI.height = h.height
	h.oidcUI.spinFrame = h.spinFrame
	newOIDC, cmd := h.oidcUI.update(msg)
	h.oidcUI = newOIDC
	if h.oidcUI.backToMenu {
		h.oidcUI.backToMenu = false
		h.sub = hlSubSummary
	}
	return h, cmd
}

func (h homelabUIModel) updateRunning(msg tea.KeyMsg) (homelabUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c":
		if h.currentIdx < len(h.items) {
			h.items[h.currentIdx].done = true
			h.items[h.currentIdx].failed = true
			h.items[h.currentIdx].err = fmt.Errorf("aborted by user")
		}
		h.sub = hlSubSummary
	case "up", "k":
		h.evPinned = false
		if h.evScroll > 0 {
			h.evScroll--
		}
	case "down", "j":
		h.evPinned = false
		h.evScroll++
	case "g", "home":
		h.evPinned = false
		h.evScroll = 0
	case "G", "end":
		h.evPinned = true
	}
	return h, nil
}

func (h homelabUIModel) handleCheck(msg hlCheckMsg) (homelabUIModel, tea.Cmd) {
	if msg.err != nil {
		h.items = []hlItem{{name: "error: " + msg.err.Error()}}
		h.sub = hlSubSummary
		return h, nil
	}
	h.clusterExists = msg.clusterExists
	h.checkRows = msg.rows
	// Default cursor to NodePort (best choice for Hetzner dedicated).
	h.modeCur = int(hlModeNodePort)
	h.sub = hlSubMode
	return h, nil
}

// buildPlan constructs h.items from checkRows and the chosen netMode.
// Pre-selection respects ADDON_X env flags: "true" → select, "false" → deselect,
// absent → select-if-not-installed (the old default behaviour).
func (h homelabUIModel) buildPlan() homelabUIModel {
	installed := map[string]bool{}
	for _, r := range h.checkRows {
		if r.Status == "installed" {
			installed[r.Name] = true
		}
	}
	items := make([]hlItem, 0, len(homelabStack))
	for _, name := range homelabStack {
		if installed[name] {
			items = append(items, hlItem{name: name, installed: true, selected: false})
			continue
		}
		// Default: install unless overridden.
		sel := true
		if key := addonEnvKey(name); key != "" {
			if val := strings.TrimSpace(envString(h.cfg, key)); val != "" {
				sel = envBool(h.cfg, key, true)
			}
		}
		// In NodePort mode, deselect metallb — Traefik uses NodePort instead.
		if name == "metallb" && h.netMode == hlModeNodePort {
			sel = false
		}
		items = append(items, hlItem{name: name, selected: sel})
	}
	h.items = items
	h.cursor = 0
	h.scroll = 0
	h.sub = hlSubPlan
	return h
}

func (h homelabUIModel) handleClusterDone(msg hlDoneMsg) (homelabUIModel, tea.Cmd) {
	h.clusterInstallDone = true
	h.clusterInstallFailed = msg.err != nil
	h.clusterInstallErr = msg.err
	h.streamReader = nil
	h.liveLines = nil

	if msg.err != nil {
		// Cluster install failed — go to summary, skip addons.
		h.sub = hlSubSummary
		return h, nil
	}
	// Approve any pending kubelet serving CSRs before addon installs so that
	// kubectl exec/logs work on all nodes (API server proxies through port 10250).
	return h, approveCSRsCmd(h.cfg)
}

// enterSummary transitions the homelab installer to the Summary screen and,
// on the first call, fires the secrets-persistence step in the background.
// Subsequent calls (e.g. OIDC done after addon done) are no-ops for the
// secrets cmd so we never write twice.
func (h homelabUIModel) enterSummary() (homelabUIModel, tea.Cmd) {
	h.sub = hlSubSummary
	if h.secretsTriggered {
		return h, nil
	}
	h.secretsTriggered = true
	return h, runSecretsCmd(h.cfg)
}

func (h homelabUIModel) handleAddonDone(msg hlDoneMsg) (homelabUIModel, tea.Cmd) {
	if h.currentIdx < len(h.items) {
		h.items[h.currentIdx].done = true
		h.items[h.currentIdx].failed = msg.err != nil
		h.items[h.currentIdx].err = msg.err
	}
	h.streamReader = nil
	h.liveLines = nil

	// Find next pending item.
	next := -1
	for i := h.currentIdx + 1; i < len(h.items); i++ {
		if h.items[i].selected && !h.items[i].installed {
			next = i
			break
		}
	}
	if next == -1 {
		if h.authentikAvailable() {
			h.sub = hlSubOIDCPrompt
			return h, nil
		}
		return h.enterSummary()
	}
	h.currentIdx = next
	h.installSeq++
	reader := hlStreamInstall(h.cfg, h.items[next].name, h.logPath)
	h.streamReader = reader
	return h, reader
}

func (h homelabUIModel) updateMode(msg tea.KeyMsg) (homelabUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q", "esc":
		h.backToMenu = true
	case "up", "k", "left", "h":
		if h.modeCur > 0 {
			h.modeCur--
		}
	case "down", "j", "right", "l":
		if h.modeCur < 1 {
			h.modeCur++
		}
	case "enter", " ":
		h.netMode = hlNetMode(h.modeCur)
		return h.buildPlan(), nil
	}
	return h, nil
}

// planMoveCursor adjusts h.cursor and h.scroll for up/down navigation.
func (h homelabUIModel) planMoveCursor(delta int, vis int) homelabUIModel {
	n := len(h.items)
	h.cursor += delta
	if h.cursor < 0 {
		h.cursor = 0
	}
	if h.cursor > n-1 {
		h.cursor = n - 1
	}
	if h.cursor < h.scroll {
		h.scroll = h.cursor
	}
	if h.cursor >= h.scroll+vis {
		h.scroll = h.cursor - vis + 1
	}
	return h
}

// planSelectAll sets selected=true on all non-installed items.
func (h homelabUIModel) planSelectAll(sel bool) homelabUIModel {
	for i := range h.items {
		if !h.items[i].installed {
			h.items[i].selected = sel
		}
	}
	return h
}

func (h homelabUIModel) updatePlan(msg tea.KeyMsg) (homelabUIModel, tea.Cmd) {
	vis := h.planVisLines()
	switch msg.String() {
	case "ctrl+c", "q", "esc":
		h.backToMenu = true
	case "up", "k":
		h = h.planMoveCursor(-1, vis)
	case "down", "j":
		h = h.planMoveCursor(1, vis)
	case " ":
		item := &h.items[h.cursor]
		if !item.installed {
			item.selected = !item.selected
		}
	case "a":
		h = h.planSelectAll(true)
	case "n":
		h = h.planSelectAll(false)
	case "enter":
		if h.shouldShowExposurePicker() {
			return h.startExposure()
		}
		return h.startPreflight()
	}
	return h, nil
}

// shouldShowExposurePicker reports whether the exposure picker should be shown.
// We only show it when Tailscale is selected AND at least one exposable addon
// is selected — otherwise there's no tailnet option to toggle to.
func (h homelabUIModel) shouldShowExposurePicker() bool {
	tailscaleOn := false
	for _, item := range h.items {
		if item.name == "tailscale" && item.selected {
			tailscaleOn = true
			break
		}
	}
	if !tailscaleOn {
		return false
	}
	for _, item := range h.items {
		if !item.selected {
			continue
		}
		for _, ex := range exposableAddons {
			if item.name == ex {
				return true
			}
		}
	}
	return false
}

func (h homelabUIModel) startExposure() (homelabUIModel, tea.Cmd) {
	h.exposureAddons = nil
	h.exposureMap = map[string]addonExposure{}
	selected := map[string]bool{}
	for _, item := range h.items {
		if item.selected {
			selected[item.name] = true
		}
	}
	for _, name := range exposableAddons {
		if !selected[name] {
			continue
		}
		h.exposureAddons = append(h.exposureAddons, name)
		h.exposureMap[name] = resolveAddonExposure(h.cfg, name)
	}
	h.exposureCur = 0
	h.sub = hlSubExposure
	return h, nil
}

// exposureApplySecurePreset sets tailnet for admin/observability addons and
// public for end-user apps.
func (h homelabUIModel) exposureApplySecurePreset() homelabUIModel {
	secure := map[string]bool{
		"monitoring": true, "longhorn": true, "headlamp": true,
		"argocd": true, "vault": true, "hubble-ui": true, "authentik": true,
	}
	for _, a := range h.exposureAddons {
		if secure[a] {
			h.exposureMap[a] = exposureTailnet
		} else {
			h.exposureMap[a] = exposurePublic
		}
	}
	return h
}

// exposureApplyAll sets every addon to the given exposure mode.
func (h homelabUIModel) exposureApplyAll(mode addonExposure) homelabUIModel {
	for _, a := range h.exposureAddons {
		h.exposureMap[a] = mode
	}
	return h
}

func (h homelabUIModel) updateExposure(msg tea.KeyMsg) (homelabUIModel, tea.Cmd) {
	n := len(h.exposureAddons)
	switch msg.String() {
	case "ctrl+c", "q":
		h.backToMenu = true
	case "esc", "left", "h":
		h.sub = hlSubPlan
	case "up", "k":
		if h.exposureCur > 0 {
			h.exposureCur--
		}
	case "down", "j":
		if h.exposureCur < n-1 {
			h.exposureCur++
		}
	case " ", "right", "l":
		if n > 0 {
			a := h.exposureAddons[h.exposureCur]
			if h.exposureMap[a] == exposureTailnet {
				h.exposureMap[a] = exposurePublic
			} else {
				h.exposureMap[a] = exposureTailnet
			}
		}
	case "a":
		h = h.exposureApplyAll(exposurePublic)
	case "s":
		h = h.exposureApplySecurePreset()
	case "t":
		h = h.exposureApplyAll(exposureTailnet)
	case "enter":
		h = h.persistExposureToEnv()
		return h.startPreflight()
	}
	return h, nil
}

// persistExposureToEnv writes ADDON_<X>_EXPOSURE values to the .env file and
// refreshes the in-memory RawEnv so resolveAddonExposure() picks them up on
// subsequent calls during this session.
func (h homelabUIModel) persistExposureToEnv() homelabUIModel {
	for _, a := range h.exposureAddons {
		key := addonEnvKey(a)
		if key == "" {
			continue
		}
		envKey := key + "_EXPOSURE"
		val := string(h.exposureMap[a])
		_ = upsertEnvValue(h.cfgPath, envKey, val)
		if h.cfg.RawEnv != nil {
			h.cfg.RawEnv[envKey] = val
		}
	}
	return h
}

func (h homelabUIModel) startPreflight() (homelabUIModel, tea.Cmd) {
	items := h.items
	cfg := h.cfg
	h.sub = hlSubPreflightRun
	return h, func() tea.Msg {
		return hlPreflightMsg{results: runPreflightChecks(cfg, items)}
	}
}

func (h homelabUIModel) updatePreflight(msg tea.KeyMsg) (homelabUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q", "esc":
		// Back to plan.
		h.sub = hlSubPlan
	case "left", "h":
		if h.pfCursor > 0 {
			h.pfCursor--
		}
	case "right", "l", "tab":
		if h.pfCursor < 1 {
			h.pfCursor++
		}
	case "enter", " ":
		if h.pfCursor == 0 {
			// Proceed — start install.
			return h.startInstall()
		}
		// Back to plan.
		h.sub = hlSubPlan
	}
	return h, nil
}

func (h homelabUIModel) updateSummary(msg tea.KeyMsg) (homelabUIModel, tea.Cmd) {
	vis := h.summaryVisLines()
	maxScroll := len(h.items) - vis
	if maxScroll < 0 {
		maxScroll = 0
	}
	switch msg.String() {
	case "ctrl+c", "q", "esc":
		h.backToMenu = true
	case "up", "k":
		if h.sumScroll > 0 {
			h.sumScroll--
		}
	case "down", "j":
		if h.sumScroll < maxScroll {
			h.sumScroll++
		}
	case "g", "home":
		h.sumScroll = 0
	case "G", "end":
		h.sumScroll = maxScroll
	}
	return h, nil
}

func (h homelabUIModel) startInstall() (homelabUIModel, tea.Cmd) {
	if h.logPath == "" {
		_ = os.MkdirAll(h.cfg.LogDir, 0o700)
		h.logPath = filepath.Join(h.cfg.LogDir, h.cfg.ClusterName+"-homelab-install.log")
		// Write a header so the file is created immediately (useful to tail -f).
		if lf, err := os.OpenFile(h.logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600); err == nil {
			_, _ = fmt.Fprintf(lf, "=== proxkube homelab install — %s ===\n", h.cfg.ClusterName)
			lf.Close()
		}
	}
	if !h.clusterExists {
		// Phase 1: build the cluster first, addons follow after.
		h.liveLines = nil
		reader := hlStreamCluster(h.cfg, h.cfgPath, h.logPath)
		h.streamReader = reader
		h.sub = hlSubClusterInstall
		return h, reader
	}
	// Cluster already exists — approve any pending kubelet CSRs first, then addons.
	return h, approveCSRsCmd(h.cfg)
}

func (h homelabUIModel) startAddonInstalls() (homelabUIModel, tea.Cmd) {
	total := 0
	for _, item := range h.items {
		if item.selected && !item.installed {
			total++
		}
	}
	if total == 0 {
		h.sub = hlSubSummary
		return h, nil
	}
	h.totalToInstall = total
	h.installSeq = 1
	first := -1
	for i, item := range h.items {
		if item.selected && !item.installed {
			first = i
			break
		}
	}
	h.currentIdx = first

	// Write addon-phase header to the log so the file is clearly structured.
	if h.logPath != "" {
		if lf, err := os.OpenFile(h.logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
			fmt.Fprintf(lf, "\n=== addon phase: %s — %s (%d addons) ===\n",
				h.cfg.ClusterName, time.Now().Format(time.RFC3339), total)
			lf.Close()
		}
	}

	reader := hlStreamInstall(h.cfg, h.items[first].name, h.logPath)
	h.streamReader = reader
	h.sub = hlSubRunning
	return h, reader
}

// ─── addon metadata ───────────────────────────────────────────────────────────

func addonEmoji(name string) string {
	switch name {
	case "metrics-server":
		return "📈"
	case "metallb":
		return "⚖"
	case "cert-manager":
		return "🔐"
	case "longhorn":
		return "💾"
	case "traefik":
		return "🌐"
	case "external-dns":
		return "🌍"
	case "tailscale":
		return "🔒"
	case "hubble-ui":
		return "👁"
	case "gitea":
		return "🐙"
	case "argocd":
		return "♻"
	case "flux":
		return "🔄"
	case "woodpecker":
		return "🪶"
	case "renovate":
		return "🔧"
	case "authentik":
		return "🛡"
	case "vault":
		return "🗝"
	case "external-secrets":
		return "🔓"
	case "monitoring":
		return "📊"
	case "harbor":
		return "⚓"
	case "vaultwarden":
		return "🔑"
	case "uptime-kuma":
		return "⏱"
	case "headlamp":
		return "🖥"
	case "mobile":
		return "📱"
	case "homepage":
		return "🏠"
	default:
		return "⚙"
	}
}

// padEmoji ensures an emoji always occupies exactly 2 terminal columns,
// padding narrow symbols (e.g. ⚖ ♻ ⚙) with a trailing space.
func padEmoji(e string) string {
	if visW(e) < 2 {
		return e + " "
	}
	return e
}

func addonCategory(name string) string {
	switch name {
	case "metrics-server", "metallb", "cert-manager", "traefik", "external-dns", "tailscale", "hubble-ui":
		return "Infrastructure"
	case "longhorn":
		return "Storage"
	case "authentik", "vault", "external-secrets":
		return "Security"
	case "monitoring", "uptime-kuma":
		return "Observability"
	case "gitea", "argocd", "flux", "woodpecker", "renovate":
		return "GitOps & Dev"
	case "harbor", "vaultwarden", "headlamp", "homepage", "mobile":
		return "Apps"
	default:
		return ""
	}
}

// authentikAvailable returns true when Authentik is present on the cluster —
// either it was already installed before this run, or it was just installed
// successfully by this run.
func (h homelabUIModel) authentikAvailable() bool {
	for _, item := range h.items {
		if item.name == "authentik" {
			return item.installed || (item.selected && item.done && !item.failed)
		}
	}
	return false
}

// ─── helpers ──────────────────────────────────────────────────────────────────

func (h homelabUIModel) planVisLines() int {
	hh := h.height
	if hh < 10 {
		hh = 10
	}
	v := hh - 9
	if v < 2 {
		v = 2
	}
	return v
}

func (h homelabUIModel) summaryVisLines() int {
	hh := h.height
	if hh < 10 {
		hh = 10
	}
	v := hh - 8
	if v < 2 {
		v = 2
	}
	return v
}
