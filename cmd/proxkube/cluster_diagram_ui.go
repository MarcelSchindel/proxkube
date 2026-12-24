package main

import (
	"fmt"
	"strings"

	"github.com/MarcelSchindel/proxkube/internal/tui"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// ── sub-states ────────────────────────────────────────────────────────────────

type diagramSubState int

const (
	diagramLoading diagramSubState = iota
	diagramView
)

// ── model ─────────────────────────────────────────────────────────────────────

// dgViewMode toggles between live state and the static architecture topology.
type dgViewMode int

const (
	dgModeState dgViewMode = iota
	dgModeArchitecture
)

type clusterDiagramUIModel struct {
	cfg        runtimeConfig
	sub        diagramSubState
	mode       dgViewMode
	width      int
	height     int
	spinFrame  int
	data       clusterDiagramData
	err        error
	scroll     int
	backToMenu bool
}

func newClusterDiagramUIModel(cfg runtimeConfig) clusterDiagramUIModel {
	return clusterDiagramUIModel{cfg: cfg, sub: diagramLoading}
}

// ── messages ──────────────────────────────────────────────────────────────────

type clusterDiagramMsg struct {
	data clusterDiagramData
	err  error
}

// ── commands ──────────────────────────────────────────────────────────────────

func (m clusterDiagramUIModel) loadCmd() tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		data, err := gatherClusterDiagram(cfg)
		return clusterDiagramMsg{data: data, err: err}
	}
}

// ── update ────────────────────────────────────────────────────────────────────

func (m clusterDiagramUIModel) update(msg tea.Msg) (clusterDiagramUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case clusterDiagramMsg:
		m.data = msg.data
		m.err = msg.err
		m.scroll = 0
		m.sub = diagramView

	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "q", "esc", "backspace":
			m.backToMenu = true
		case "r", "R":
			m.sub = diagramLoading
			return m, m.loadCmd()
		case "a", "A":
			if m.mode == dgModeState {
				m.mode = dgModeArchitecture
			} else {
				m.mode = dgModeState
			}
			m.scroll = 0
		case "up", "k":
			if m.scroll > 0 {
				m.scroll--
			}
		case "down", "j":
			m.scroll++
		case "pgup":
			m.scroll -= 10
			if m.scroll < 0 {
				m.scroll = 0
			}
		case "pgdown":
			m.scroll += 10
		case "home", "g":
			m.scroll = 0
		}
	}
	return m, nil
}

// ── styles ────────────────────────────────────────────────────────────────────

var (
	dgTitle  = lipgloss.NewStyle().Foreground(clrTitle).Bold(true)
	dgAccent = lipgloss.NewStyle().Foreground(clrAccent).Bold(true)
	dgDim    = lipgloss.NewStyle().Foreground(clrDim)
	dgMuted  = lipgloss.NewStyle().Foreground(clrMuted)
	dgGreen  = lipgloss.NewStyle().Foreground(clrGreen)
	dgAmber  = lipgloss.NewStyle().Foreground(clrAmber)
	dgRed    = lipgloss.NewStyle().Foreground(clrRed)
	dgBlue   = lipgloss.NewStyle().Foreground(clrBlue)

	dgCPColor = tui.ColorAccent // violet for control plane
	dgWkColor = tui.ColorInfo   // sky blue for workers
	dgBarCol  = tui.ColorAccentDim

	dgSectionHdr = lipgloss.NewStyle().
			Foreground(clrAccent).
			Bold(true).
			Border(lipgloss.Border{Bottom: "─"}, false, false, true, false).
			BorderForeground(clrDim).
			MarginBottom(1)
)

// ── view ──────────────────────────────────────────────────────────────────────

func (m clusterDiagramUIModel) view() string {
	w := m.width
	if w < 80 {
		w = 80
	}

	modeLabel := "state"
	if m.mode == dgModeArchitecture {
		modeLabel = "architecture"
	}
	title := dgTitle.Render("  ☸  Cluster Diagram — "+m.cfg.ClusterName) +
		dgDim.Render("   ·   ") + dgAccent.Render(modeLabel)
	border := dgDim.Render("  " + strings.Repeat("─", w-4))

	header := []string{"", title, border, ""}
	footer := []string{
		border,
		dgDim.Render("  ↑↓ / j k  scroll    pgup/pgdn    r  refresh    a  toggle state↔architecture    esc  back"),
	}

	var body []string
	switch m.sub {
	case diagramLoading:
		spin := lipgloss.NewStyle().Foreground(clrAccent).Bold(true).Render(
			spinnerFrames[m.spinFrame%len(spinnerFrames)])
		body = append(body, "  "+spin+"  "+dgMuted.Render("Gathering cluster information…"))

	case diagramView:
		if m.err != nil {
			body = append(body, "  "+dgRed.Render("✗  "+m.err.Error()))
		} else {
			body = m.renderDiagram(w)
		}
	}

	// scroll handling on the body only
	if m.sub == diagramView && len(body) > 0 {
		vis := m.height - len(header) - len(footer)
		if vis < 5 {
			vis = 5
		}
		if m.scroll > len(body)-1 {
			m.scroll = len(body) - 1
		}
		if m.scroll < 0 {
			m.scroll = 0
		}
		body = body[m.scroll:]
		if len(body) > vis {
			body = body[:vis]
		}
		for len(body) < vis {
			body = append(body, "")
		}
	}

	result := make([]string, 0, len(header)+len(body)+len(footer))
	result = append(result, header...)
	result = append(result, body...)
	result = append(result, footer...)
	return strings.Join(result, "\n")
}

// ── layout helpers ────────────────────────────────────────────────────────────

func (m clusterDiagramUIModel) renderDiagram(w int) []string {
	d := m.data
	var sections []string

	if m.mode == dgModeArchitecture {
		sections = renderArchitectureSections(m.cfg, d, w-4)
	} else {
		sections = append(sections, renderSummaryPanel(d, w-4))
		sections = append(sections, renderNodeGrid(d, w-4))
		if len(d.Namespaces) > 0 {
			sections = append(sections, renderNamespaceGrid(d, w-4))
		}
		sections = append(sections, renderResourcesPanel(d, w-4))
	}

	// join with blank line between each section
	block := strings.Join(sections, "\n\n")

	// indent every line by 2
	split := strings.Split(block, "\n")
	out := make([]string, 0, len(split))
	for _, line := range split {
		out = append(out, "  "+line)
	}
	return out
}

// ── summary panel ─────────────────────────────────────────────────────────────

func renderSummaryPanel(d clusterDiagramData, w int) string {
	ver := d.K8sVersion
	if ver == "" {
		ver = "unknown"
	}
	readyCount := 0
	cordoned := 0
	for _, n := range d.Nodes {
		if n.Status == "Ready" {
			readyCount++
		}
		if n.Cordoned {
			cordoned++
		}
	}
	nodeStatus := dgGreen.Render(fmt.Sprintf("%d/%d ready", readyCount, len(d.Nodes)))
	if readyCount < len(d.Nodes) {
		nodeStatus = dgAmber.Render(fmt.Sprintf("%d/%d ready", readyCount, len(d.Nodes)))
	}
	if cordoned > 0 {
		nodeStatus += dgDim.Render("  ·  ") + dgAmber.Render(fmt.Sprintf("%d cordoned", cordoned))
	}

	chips := []string{
		chip("CLUSTER", dgAccent.Render(d.ClusterName), dgCPColor),
		chip("K8S", dgMuted.Render(ver), dgWkColor),
		chip("NODES", nodeStatus, dgWkColor),
		chip("PODS", dgGreen.Render(fmt.Sprintf("%d running", d.TotalPods)), dgCPColor),
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, spaceBetween(chips, 2)...)
}

func chip(label, value string, borderColor lipgloss.Color) string {
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(borderColor).
		Padding(0, 1).
		Render(dgDim.Render(label) + "  " + value)
}

func spaceBetween(items []string, gap int) []string {
	if gap <= 0 || len(items) <= 1 {
		return items
	}
	gapStr := strings.Repeat(" ", gap)
	out := make([]string, 0, 2*len(items)-1)
	for i, s := range items {
		if i > 0 {
			out = append(out, gapStr)
		}
		out = append(out, s)
	}
	return out
}

// ── node grid ─────────────────────────────────────────────────────────────────

func renderNodeGrid(d clusterDiagramData, availW int) string {
	var cps, workers []diagramNodeInfo
	for _, n := range d.Nodes {
		if n.Role == "control-plane" {
			cps = append(cps, n)
		} else {
			workers = append(workers, n)
		}
	}

	if len(cps) == 0 && len(workers) == 0 {
		return dgDim.Render("No nodes found.")
	}

	cpLabel := columnHeader("CONTROL PLANE", len(cps), dgCPColor)
	wkLabel := columnHeader("WORKERS", len(workers), dgWkColor)

	// pick card width so two columns fit in availW with gap
	const gap = 4
	cardW := (availW - gap) / 2
	if cardW > 40 {
		cardW = 40
	}
	if cardW < 28 {
		cardW = 28
	}

	cpCards := make([]string, 0, len(cps))
	for _, n := range cps {
		cpCards = append(cpCards, renderNodeCard(n, cardW, dgCPColor, true))
	}
	wkCards := make([]string, 0, len(workers))
	for _, n := range workers {
		wkCards = append(wkCards, renderNodeCard(n, cardW, dgWkColor, false))
	}

	cpCol := joinVerticalWithGap(lipgloss.Left, 1, append([]string{cpLabel}, cpCards...)...)
	wkCol := joinVerticalWithGap(lipgloss.Left, 1, append([]string{wkLabel}, wkCards...)...)

	gapStr := strings.Repeat(" ", gap)
	if len(cps) == 0 {
		return wkCol
	}
	if len(workers) == 0 {
		return cpCol
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, cpCol, gapStr, wkCol)
}

func columnHeader(label string, count int, color lipgloss.Color) string {
	badge := lipgloss.NewStyle().
		Foreground(lipgloss.Color("#FFFFFF")).
		Background(color).
		Bold(true).
		Padding(0, 1).
		Render(fmt.Sprintf(" %s  %d ", label, count))
	return badge
}

func renderNodeCard(n diagramNodeInfo, cardW int, borderColor lipgloss.Color, isCP bool) string {
	inner := cardW - 4 // account for border + padding

	statusDot := dgGreen.Render("●")
	statusText := dgGreen.Render("Ready")
	if n.Status != "Ready" {
		statusDot = dgRed.Render("●")
		statusText = dgRed.Render("NotReady")
	}
	if n.Cordoned {
		statusDot = dgAmber.Render("⏸")
		statusText = dgAmber.Render("cordoned")
	}

	name := strTrunc(n.Name, inner-2)
	nameLine := statusDot + " " + dgAccent.Render(name)

	// right-align status
	statusPad := inner - visW(nameLine) - visW(statusText)
	if statusPad < 1 {
		statusPad = 1
	}
	titleRow := nameLine + strings.Repeat(" ", statusPad) + statusText

	role := "worker"
	if isCP {
		role = "control-plane"
	}
	roleBadge := lipgloss.NewStyle().
		Foreground(borderColor).
		Bold(true).
		Render(strings.ToUpper(role))

	rows := []string{
		titleRow,
		dgDim.Render("IP      ") + dgMuted.Render(strTrunc(defaultStr(n.IP, "—"), inner-8)),
		dgDim.Render("Role    ") + roleBadge,
		dgDim.Render("Kubelet ") + dgMuted.Render(strTrunc(defaultStr(n.Version, "—"), inner-8)),
	}
	if n.CPUCores != "" || n.MemUsage != "" {
		metric := ""
		if n.CPUCores != "" {
			metric += dgDim.Render("CPU ") + dgMuted.Render(n.CPUCores)
		}
		if n.MemUsage != "" {
			if metric != "" {
				metric += dgDim.Render("   ")
			}
			metric += dgDim.Render("MEM ") + dgMuted.Render(n.MemUsage)
		}
		rows = append(rows, metric)
	}

	content := strings.Join(rows, "\n")

	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(borderColor).
		Padding(0, 1).
		Width(cardW).
		Render(content)
}

func defaultStr(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

// joinVerticalWithGap joins blocks with `gap` blank lines between each.
func joinVerticalWithGap(pos lipgloss.Position, gap int, blocks ...string) string {
	if len(blocks) == 0 {
		return ""
	}
	sep := "\n" + strings.Repeat("\n", gap)
	return strings.Join(blocksAsLines(pos, blocks), sep)
}

func blocksAsLines(pos lipgloss.Position, blocks []string) []string {
	// Align all blocks to the widest one so JoinHorizontal with siblings lines up.
	maxW := 0
	for _, b := range blocks {
		if w := lipgloss.Width(b); w > maxW {
			maxW = w
		}
	}
	out := make([]string, 0, len(blocks))
	for _, b := range blocks {
		out = append(out, lipgloss.PlaceHorizontal(maxW, pos, b))
	}
	return out
}

// ── namespace grid ────────────────────────────────────────────────────────────

func renderNamespaceGrid(d clusterDiagramData, availW int) string {
	header := dgSectionHdr.Render("NAMESPACES  ·  pod distribution")

	maxPods := 0
	for _, ns := range d.Namespaces {
		if ns.PodCount > maxPods {
			maxPods = ns.PodCount
		}
	}

	const (
		nameW = 20
		barW  = 16
		cntW  = 4
		gap   = 4
	)
	cellW := nameW + 1 + barW + 1 + cntW
	cols := 1
	if availW >= 2*cellW+gap {
		cols = 2
	}
	if availW >= 3*cellW+2*gap {
		cols = 3
	}

	barStyle := lipgloss.NewStyle().Foreground(dgBarCol)
	emptyStyle := lipgloss.NewStyle().Foreground(clrDim)

	var rows []string
	for i := 0; i < len(d.Namespaces); i += cols {
		var cells []string
		for c := 0; c < cols && i+c < len(d.Namespaces); c++ {
			ns := d.Namespaces[i+c]
			filled := 0
			if maxPods > 0 {
				filled = ns.PodCount * barW / maxPods
			}
			if filled < 1 && ns.PodCount > 0 {
				filled = 1
			}
			if filled > barW {
				filled = barW
			}
			bar := barStyle.Render(strings.Repeat("█", filled)) +
				emptyStyle.Render(strings.Repeat("░", barW-filled))

			namePart := padRight(dgMuted.Render(strTrunc(ns.Name, nameW-1)), nameW)
			cntPart := dgDim.Render(fmt.Sprintf("%3d", ns.PodCount))
			cells = append(cells, namePart+" "+bar+" "+cntPart)
		}
		rows = append(rows, lipgloss.JoinHorizontal(lipgloss.Top,
			spaceBetween(cells, gap)...))
	}

	body := strings.Join(rows, "\n")
	return lipgloss.JoinVertical(lipgloss.Left, header, body)
}

// ── resources panel ───────────────────────────────────────────────────────────

func renderResourcesPanel(d clusterDiagramData, availW int) string {
	header := dgSectionHdr.Render("RESOURCES")

	ingVal := fmt.Sprintf("%d rules", d.IngressCount)
	if d.TLSIngressCount > 0 {
		ingVal += dgDim.Render(fmt.Sprintf(" · %d TLS", d.TLSIngressCount))
	}
	pvcVal := fmt.Sprintf("%d claims", d.PVCCount)
	if d.PVCTotalGiB > 0 {
		pvcVal += dgDim.Render(" · " + diagramFmtGiB(d.PVCTotalGiB) + " total")
	}

	cards := []string{
		resourceCard("⇄", "Ingress", dgMuted.Render(ingVal), dgWkColor),
		resourceCard("💾", "Storage", dgMuted.Render(pvcVal), dgWkColor),
		resourceCard("📡", "Metrics",
			dgMuted.Render(boolStr(d.MetricsAvail, "available", "not installed")),
			ternaryColor(d.MetricsAvail, dgWkColor, tui.ColorTextDimmer)),
	}

	row := lipgloss.JoinHorizontal(lipgloss.Top, spaceBetween(cards, 2)...)

	var hint string
	if !d.MetricsAvail {
		hint = "\n" + dgDim.Render("ℹ  Install metrics-server to show CPU / memory per node.")
	}
	_ = availW
	return lipgloss.JoinVertical(lipgloss.Left, header, row+hint)
}

func resourceCard(icon, label, value string, borderColor lipgloss.Color) string {
	line := dgBlue.Render(icon) + "  " + dgAccent.Render(label) + "\n" + value
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(borderColor).
		Padding(0, 2).
		Render(line)
}

func boolStr(b bool, yes, no string) string {
	if b {
		return yes
	}
	return no
}

func ternaryColor(b bool, a, c lipgloss.Color) lipgloss.Color {
	if b {
		return a
	}
	return c
}
