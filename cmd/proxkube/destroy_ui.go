package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/MarcelSchindel/proxkube/internal/tui"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// ─── phase definitions ────────────────────────────────────────────────────────

type dPhaseEntry struct {
	icon string
	name string
}

var dPhases = []dPhaseEntry{
	{"🔐", "Export TLS certificate"},
	{"🖥", "Delete virtual machines"},
	{"📁", "Clean local files"},
	{"🔑", "Remove local SSH keys"},
	{"⚙", "Remove kubeconfig context"},
	{"💻", "Clean Proxmox kubectl config"},
	{"🔑", "Remove Proxmox SSH keys"},
	{"🗑", "Remove template VM"},
	{"🔧", "Remove Helm from Proxmox"},
	{"🌐", "Remove port-forwarding rules"},
	{"☁", "Delete Cloudflare DNS records"},
	{"🔒", "Remove Tailscale devices"},
}

// runDestroyPhase runs one cleanup phase by index with stdout already redirected.
func runDestroyPhase(cfg runtimeConfig, cfgPath string, idx int) error {
	switch idx {
	case 0:
		cp1 := incrementIPv4(cfg.CPIPStart, 0)
		exportWildcardTLS(cfg, cp1)
		return nil
	case 1:
		pc, err := newProxmoxClient(cfg)
		if err != nil {
			return fmt.Errorf("proxmox client: %w", err)
		}
		for _, vm := range destroyVMPlan(cfg) {
			if err := destroyVMByID(cfg, pc, vm.VMID, vm.Node); err != nil {
				fmt.Printf("  warn: vm %d (%s): %v\n", vm.VMID, vm.Name, err)
			}
		}
		return nil
	case 2:
		return cleanupLocalFiles(cfg, cfgPath)
	case 3:
		cleanupKnownHostsLocal(cfg)
		return nil
	case 4:
		cleanupKubeConfigContextLocal(cfg)
		return nil
	case 5:
		if cfg.KubectlOnProxmox {
			cleanupKubectlOnProxmox(cfg)
		}
		return nil
	case 6:
		if cfg.KubectlOnProxmox {
			cleanupKnownHostsOnProxmox(cfg)
		}
		return nil
	case 7:
		pc, err := newProxmoxClient(cfg)
		if err != nil {
			return nil //nolint:nilerr // template VM cleanup is optional
		}
		cleanupTemplateVM(cfg, pc)
		return nil
	case 8:
		cleanupHelmOnProxmox(cfg)
		return nil
	case 9:
		cleanupHetznerPortForwarding(cfg)
		return nil
	case 10:
		_, err := cleanupCloudflareRecords(cfg)
		return err
	case 11:
		return cleanupTailscaleDevices(cfg)
	}
	return nil
}

// ─── messages ─────────────────────────────────────────────────────────────────

type dLineMsg string
type dPhaseDoneMsg struct {
	idx int
	err error
}

// ─── sub-states ───────────────────────────────────────────────────────────────

type dSubState int

const (
	dSubConfirm dSubState = iota
	dSubRunning
	dSubSummary
)

// ─── model ────────────────────────────────────────────────────────────────────

type dPhaseResult struct {
	done  bool
	err   error
	lines []string // extra output lines retained for summary (e.g. deleted DNS records)
}

type destroyUIModel struct {
	cfg        runtimeConfig
	cfgPath    string
	width      int
	height     int
	spinFrame  int
	backToMenu bool

	sub          dSubState
	results      []dPhaseResult
	currentIdx   int
	liveLines    []string
	streamReader tea.Cmd

	confirmText string
	confirmCur  int // 0 = Cancel, 1 = Destroy
}

func newDestroyUIModel(cfg runtimeConfig, cfgPath string) destroyUIModel {
	return destroyUIModel{
		cfg:     cfg,
		cfgPath: cfgPath,
		sub:     dSubConfirm,
		results: make([]dPhaseResult, len(dPhases)),
	}
}

// ─── commands ─────────────────────────────────────────────────────────────────

func dStreamPhase(cfg runtimeConfig, cfgPath string, idx int) tea.Cmd {
	r, w, pipeErr := os.Pipe()
	if pipeErr != nil {
		return func() tea.Msg {
			err := runDestroyPhase(cfg, cfgPath, idx)
			return dPhaseDoneMsg{idx: idx, err: err}
		}
	}

	errCh := make(chan error, 1)
	go func() {
		old := os.Stdout
		os.Stdout = w
		defer func() {
			w.Close()
			os.Stdout = old
		}()
		errCh <- runDestroyPhase(cfg, cfgPath, idx)
	}()

	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
	var allLines []string

	return func() tea.Msg {
		if scanner.Scan() {
			line := scanner.Text()
			allLines = append(allLines, line)
			return dLineMsg(line)
		}
		var rest strings.Builder
		_, _ = io.Copy(&rest, r)
		r.Close()
		for _, l := range strings.Split(strings.TrimRight(rest.String(), "\n"), "\n") {
			if l != "" {
				allLines = append(allLines, l)
			}
		}
		return dPhaseDoneMsg{idx: idx, err: <-errCh}
	}
}

// ─── update ───────────────────────────────────────────────────────────────────

func (d destroyUIModel) update(msg tea.Msg) (destroyUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case dLineMsg:
		d.liveLines = append(d.liveLines, string(msg))
		return d, d.streamReader

	case dPhaseDoneMsg:
		return d.handlePhaseDone(msg)

	case tea.KeyMsg:
		switch d.sub {
		case dSubConfirm:
			return d.updateConfirm(msg)
		case dSubRunning:
			if msg.String() == "ctrl+c" {
				for i := d.currentIdx; i < len(d.results); i++ {
					d.results[i] = dPhaseResult{done: true, err: fmt.Errorf("aborted by user")}
				}
				d.sub = dSubSummary
				return d, nil
			}
		case dSubSummary:
			return d.updateSummary(msg)
		}
	}
	return d, nil
}

func (d destroyUIModel) updateConfirm(msg tea.KeyMsg) (destroyUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "esc":
		if d.confirmCur == 1 {
			d.confirmCur = 0
		} else {
			d.backToMenu = true
		}
	case "left":
		if d.confirmCur > 0 {
			d.confirmCur--
		}
	case "right", "tab":
		if d.confirmCur < 1 {
			d.confirmCur++
		}
	case "enter", " ":
		if d.confirmCur == 0 {
			d.backToMenu = true
			return d, nil
		}
		if strings.TrimSpace(d.confirmText) == d.cfg.ClusterName {
			return d.startDestroy()
		}
	case "backspace", "ctrl+h":
		if len(d.confirmText) > 0 {
			d.confirmText = d.confirmText[:len(d.confirmText)-1]
		}
	default:
		if len(msg.String()) == 1 {
			d.confirmText += msg.String()
		}
	}
	return d, nil
}

func (d destroyUIModel) updateSummary(msg tea.KeyMsg) (destroyUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q", "esc":
		d.backToMenu = true
	}
	return d, nil
}

func (d destroyUIModel) startDestroy() (destroyUIModel, tea.Cmd) {
	d.sub = dSubRunning
	d.currentIdx = 0
	d.liveLines = nil
	reader := dStreamPhase(d.cfg, d.cfgPath, 0)
	d.streamReader = reader
	return d, reader
}

func (d destroyUIModel) handlePhaseDone(msg dPhaseDoneMsg) (destroyUIModel, tea.Cmd) {
	if msg.idx < len(d.results) {
		var retained []string
		// Keep Cloudflare phase output for the summary screen.
		if msg.idx == 10 {
			retained = append([]string(nil), d.liveLines...)
		}
		d.results[msg.idx] = dPhaseResult{done: true, err: msg.err, lines: retained}
	}
	d.streamReader = nil
	d.liveLines = nil

	next := msg.idx + 1
	if next >= len(dPhases) {
		d.sub = dSubSummary
		return d, nil
	}
	d.currentIdx = next
	reader := dStreamPhase(d.cfg, d.cfgPath, next)
	d.streamReader = reader
	return d, reader
}

// ─── styles ───────────────────────────────────────────────────────────────────

var (
	dHeaderStyle    = lipgloss.NewStyle().Foreground(tui.ColorDanger).Bold(true)
	dBorderStyle    = lipgloss.NewStyle().Foreground(tui.ColorBorder)
	dWarnStyle      = lipgloss.NewStyle().Foreground(tui.ColorWarn).Bold(true)
	dPhaseListStyle = lipgloss.NewStyle().Foreground(tui.ColorTextSoft)
	dCurPhaseStyle  = lipgloss.NewStyle().Foreground(tui.ColorWarn).Bold(true)
	dDoneStyle      = lipgloss.NewStyle().Foreground(tui.ColorSuccess).Bold(true)
	dFailStyle      = lipgloss.NewStyle().Foreground(tui.ColorDanger).Bold(true)
	dSkipStyle      = lipgloss.NewStyle().Foreground(tui.ColorDim)
	dHintStyle      = lipgloss.NewStyle().Foreground(tui.ColorHint)
	dLineStyle      = lipgloss.NewStyle().Foreground(tui.ColorText)
	dSpinStyle      = lipgloss.NewStyle().Foreground(tui.ColorDanger).Bold(true)
	dBtnStyle       = lipgloss.NewStyle().Foreground(tui.ColorAccent).Bold(true)
	dBtnDangerStyle = lipgloss.NewStyle().Foreground(tui.ColorDanger).Bold(true)
	dInputStyle     = lipgloss.NewStyle().Foreground(tui.ColorText)
	dInputBoxStyle  = lipgloss.NewStyle().Foreground(tui.ColorDanger)
	dStatStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("#64748b"))
)

// ─── view ─────────────────────────────────────────────────────────────────────

func (d destroyUIModel) view() string {
	switch d.sub {
	case dSubConfirm:
		return d.viewConfirm()
	case dSubRunning:
		return d.viewRunning()
	case dSubSummary:
		return d.viewSummary()
	}
	return ""
}

func (d destroyUIModel) viewConfirm() string {
	w := d.width
	if w < 80 {
		w = 80
	}
	hh := d.height
	if hh < 10 {
		hh = 10
	}
	inner := w - 4

	vms := destroyVMPlan(d.cfg)
	vmCount := len(vms)
	vmRange := ""
	if vmCount > 0 {
		first, last := vms[0].VMID, vms[len(vms)-1].VMID
		if first == last {
			vmRange = fmt.Sprintf("VMID %d", first)
		} else {
			vmRange = fmt.Sprintf("VMID %d–%d", first, last)
		}
	}

	var sb strings.Builder
	sb.WriteString("  " + dHeaderStyle.Render("⚠  Destroy Cluster — "+d.cfg.ClusterName) + "\n")
	sb.WriteString(dBorderStyle.Render("  "+strings.Repeat("─", inner)) + "\n")
	sb.WriteByte('\n')
	sb.WriteString("  " + dWarnStyle.Render("This will PERMANENTLY delete:") + "\n")
	sb.WriteByte('\n')
	sb.WriteString("  " + dPhaseListStyle.Render(fmt.Sprintf("    🖥  %d virtual machine(s)  %s", vmCount, vmRange)) + "\n")
	sb.WriteString("  " + dPhaseListStyle.Render("    📁  Local kubeconfig and state files") + "\n")
	if envBool(d.cfg, "ADDON_EXTERNAL_DNS", false) {
		sb.WriteString("  " + dPhaseListStyle.Render("    ☁  Cloudflare DNS records") + "\n")
	}
	if envBool(d.cfg, "ADDON_TAILSCALE", false) {
		sb.WriteString("  " + dPhaseListStyle.Render("    🔒  Tailscale devices") + "\n")
	}
	sb.WriteByte('\n')
	sb.WriteString(dBorderStyle.Render("  "+strings.Repeat("─", inner)) + "\n")
	sb.WriteByte('\n')
	sb.WriteString("  " + dStatStyle.Render("Type the cluster name to confirm:") + "\n")

	const inputW = 34
	inputContent := d.confirmText + "▌"
	if visW(inputContent) > inputW-4 {
		runes := []rune(inputContent)
		for visW(string(runes)) > inputW-4 && len(runes) > 1 {
			runes = runes[1:]
		}
		inputContent = string(runes)
	}
	topBar := "  " + dInputBoxStyle.Render("┌"+strings.Repeat("─", inputW-2)+"┐")
	inputLine := "  │ " + dInputStyle.Render(fmt.Sprintf("%-*s", inputW-4, inputContent)) + " │"
	botBar := "  " + dInputBoxStyle.Render("└"+strings.Repeat("─", inputW-2)+"┘")
	sb.WriteString(topBar + "\n")
	sb.WriteString(inputLine + "\n")
	sb.WriteString(botBar + "\n")

	if d.confirmText != "" && strings.TrimSpace(d.confirmText) != d.cfg.ClusterName {
		sb.WriteString("  " + dFailStyle.Render("✗ name does not match") + "\n")
	} else {
		sb.WriteByte('\n')
	}
	sb.WriteByte('\n')

	cancelLabel, destroyLabel := d.confirmButtons()
	sb.WriteString("  " + cancelLabel + "    " + destroyLabel + "\n")
	sb.WriteByte('\n')
	sb.WriteString("  " + dHintStyle.Render("type name    ← → tab  switch    enter  confirm    esc  back") + "\n")

	content := sb.String()
	lines := strings.Count(content, "\n")
	topPad := (hh - lines) / 2
	if topPad < 1 {
		topPad = 1
	}
	var out strings.Builder
	for i := 0; i < topPad; i++ {
		out.WriteByte('\n')
	}
	out.WriteString(content)
	return out.String()
}

// confirmButtons returns the rendered cancel and destroy button labels.
func (d destroyUIModel) confirmButtons() (cancelLabel, destroyLabel string) {
	if d.confirmCur == 0 {
		return dBtnStyle.Render("[ Cancel ]"), dSkipStyle.Render("  Destroy")
	}
	cancelLabel = dSkipStyle.Render("  Cancel")
	if strings.TrimSpace(d.confirmText) == d.cfg.ClusterName {
		destroyLabel = dBtnDangerStyle.Render("[ ⚠  Destroy ]")
	} else {
		destroyLabel = dSkipStyle.Render("  Destroy")
	}
	return cancelLabel, destroyLabel
}

func (d destroyUIModel) liveVisLines() int {
	hh := d.height
	if hh < 10 {
		hh = 10
	}
	v := hh - len(dPhases) - 7
	if v < 2 {
		v = 2
	}
	return v
}

func (d destroyUIModel) viewRunning() string {
	w := d.width
	if w < 80 {
		w = 80
	}
	inner := w - 4

	frame := dSpinStyle.Render(spinnerFrames[d.spinFrame%len(spinnerFrames)])

	var sb strings.Builder
	sb.WriteString("  " + dHeaderStyle.Render("🗑  Destroying — ") + dCurPhaseStyle.Render(d.cfg.ClusterName) + "\n")
	sb.WriteString(dBorderStyle.Render("  "+strings.Repeat("─", inner)) + "\n")
	sb.WriteByte('\n')

	for i, ph := range dPhases {
		res := d.results[i]
		phLine := ph.icon + "  " + ph.name
		switch {
		case res.done && res.err != nil:
			sb.WriteString("  " + dFailStyle.Render("✗ "+phLine) + "\n")
		case res.done:
			sb.WriteString("  " + dDoneStyle.Render("✓ "+phLine) + "\n")
		case i == d.currentIdx:
			sb.WriteString("  " + frame + "  " + dCurPhaseStyle.Render(phLine+"…") + "\n")
		default:
			sb.WriteString("  " + dSkipStyle.Render("○ "+phLine) + "\n")
		}
	}

	sb.WriteByte('\n')
	sb.WriteString(dBorderStyle.Render("  "+strings.Repeat("─", inner)) + "\n")

	vis := d.liveVisLines()
	var visLines []string
	for _, l := range d.liveLines {
		if !isNoisyLogLine(l) {
			visLines = append(visLines, l)
		}
	}
	shown := 0
	start := len(visLines) - vis
	if start < 0 {
		start = 0
	}
	for _, line := range visLines[start:] {
		sb.WriteString("  " + dLineStyle.Render(strings.TrimRight(line, "\r")) + "\n")
		shown++
	}
	for shown < vis {
		sb.WriteByte('\n')
		shown++
	}

	sb.WriteByte('\n')
	sb.WriteString("  " + dHintStyle.Render("ctrl+c  abort") + "\n")
	return sb.String()
}

func (d destroyUIModel) viewSummary() string {
	w := d.width
	if w < 80 {
		w = 80
	}
	hh := d.height
	if hh < 10 {
		hh = 10
	}
	inner := w - 4

	okCount, failCount := 0, 0
	for _, r := range d.results {
		if !r.done {
			continue
		}
		if r.err != nil {
			failCount++
		} else {
			okCount++
		}
	}

	var titleLine string
	if failCount > 0 {
		titleLine = "  " + dWarnStyle.Render("⚠  Destroy completed with "+fmt.Sprint(failCount)+" warning(s)")
	} else {
		titleLine = "  " + dDoneStyle.Render("✓  Cluster "+d.cfg.ClusterName+" successfully destroyed")
	}

	var sb strings.Builder
	sb.WriteString("  " + dHeaderStyle.Render("🗑  Destroy Complete") + "\n")
	sb.WriteString(dBorderStyle.Render("  "+strings.Repeat("─", inner)) + "\n")
	sb.WriteByte('\n')
	sb.WriteString(titleLine + "\n")
	sb.WriteByte('\n')

	for i, ph := range dPhases {
		d.writeSummaryPhase(&sb, ph, d.results[i])
	}

	sb.WriteByte('\n')
	sb.WriteString(dBorderStyle.Render("  "+strings.Repeat("─", inner)) + "\n")
	sb.WriteString("  " + dStatStyle.Render(fmt.Sprintf("Completed: %d   Warnings: %d", okCount, failCount)) + "\n")
	if note := hetznerCostNote(d.cfg); note != "" {
		sb.WriteString("  " + dWarnStyle.Render(note) + "\n")
	}
	sb.WriteByte('\n')
	sb.WriteString("  " + dHintStyle.Render("q / esc  back to menu") + "\n")

	content := sb.String()
	lineCount := strings.Count(content, "\n")
	topPad := (hh - lineCount) / 2
	if topPad < 1 {
		topPad = 1
	}
	var out strings.Builder
	for i := 0; i < topPad; i++ {
		out.WriteByte('\n')
	}
	out.WriteString(content)
	return out.String()
}

// writeSummaryPhase appends one phase row (and any retained detail lines) to sb.
func (d destroyUIModel) writeSummaryPhase(sb *strings.Builder, ph dPhaseEntry, res dPhaseResult) {
	phLine := ph.icon + "  " + ph.name
	var line string
	switch {
	case res.done && res.err != nil:
		errMsg := res.err.Error()
		if len(errMsg) > 50 {
			errMsg = errMsg[:50] + "…"
		}
		line = "  " + dFailStyle.Render("✗ "+phLine) + "  " + dSkipStyle.Render(errMsg)
	case res.done:
		line = "  " + dDoneStyle.Render("✓ "+phLine)
	default:
		line = "  " + dSkipStyle.Render("○ "+phLine+"  (not reached)")
	}
	sb.WriteString(line + "\n")
	// Show individual DNS records deleted (Cloudflare phase).
	for _, l := range res.lines {
		if strings.Contains(l, "cloudflare: deleted") || strings.Contains(l, "cloudflare: warn") {
			sb.WriteString("      " + dStatStyle.Render(strings.TrimSpace(l)) + "\n")
		}
	}
}
