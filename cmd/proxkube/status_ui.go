package main

import (
	"fmt"
	"strings"

	statuspkg "github.com/MarcelSchindel/proxkube/internal/cluster/status"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// ── type aliases ──────────────────────────────────────────────────────────────

type statusData = statuspkg.Data

// ── model ─────────────────────────────────────────────────────────────────────

type statusSubState int

const (
	statusLoading statusSubState = iota
	statusViewing
)

type statusUIModel struct {
	cfg        runtimeConfig
	sub        statusSubState
	width      int
	height     int
	spinFrame  int
	data       statusData
	scroll     int
	err        error
	backToMenu bool
}

func newStatusUIModel(cfg runtimeConfig) statusUIModel {
	return statusUIModel{cfg: cfg, sub: statusLoading}
}

// ── message ───────────────────────────────────────────────────────────────────

type statusDataMsg struct {
	data statusData
	err  error
}

// ── command ───────────────────────────────────────────────────────────────────

func (m statusUIModel) loadCmd() tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		data, err := gatherStatusData(cfg)
		return statusDataMsg{data: data, err: err}
	}
}

// ── update ────────────────────────────────────────────────────────────────────

// applyStatusScrollKey handles navigation key presses for the status view.
// Returns (model, cmd, handled); if handled is true the caller should return immediately.
func (m statusUIModel) applyStatusScrollKey(key string) (statusUIModel, tea.Cmd, bool) {
	if key == "r" {
		m.sub = statusLoading
		m.scroll = 0
		return m, m.loadCmd(), true
	}
	lines := m.buildLines(m.innerWidth())
	total := len(lines)
	vis := m.visLines()
	maxScroll := total - vis
	if maxScroll < 0 {
		maxScroll = 0
	}
	switch key {
	case "up", "k":
		if m.scroll > 0 {
			m.scroll--
		}
	case "down", "j":
		if m.scroll < maxScroll {
			m.scroll++
		}
	case "g", "home":
		m.scroll = 0
	case "G", "end":
		m.scroll = maxScroll
	case "pgup":
		m.scroll -= vis
		if m.scroll < 0 {
			m.scroll = 0
		}
	case "pgdown":
		m.scroll += vis
		if m.scroll > maxScroll {
			m.scroll = maxScroll
		}
	}
	return m, nil, false
}

func (m statusUIModel) update(msg tea.Msg) (statusUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case menuTickMsg:
		m.spinFrame++
	case statusDataMsg:
		m.data = msg.data
		m.err = msg.err
		m.sub = statusViewing
		m.scroll = 0
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "q", "esc", "backspace":
			m.backToMenu = true
			return m, nil
		}
		if m.sub == statusLoading {
			return m, nil
		}
		var cmd tea.Cmd
		var handled bool
		m, cmd, handled = m.applyStatusScrollKey(msg.String())
		if handled {
			return m, cmd
		}
	}
	return m, nil
}

// ── helpers ───────────────────────────────────────────────────────────────────

func vmRunningStyle(status string) lipgloss.Style {
	switch strings.ToLower(status) {
	case "running":
		return hlOKSt
	case "stopped", "halted":
		return hlFailSt
	default:
		return hlValSt
	}
}

func podPhaseStyle(phase string) lipgloss.Style {
	switch phase {
	case "Running":
		return hlOKSt
	case "Succeeded":
		return hlInfoSt
	case "Pending":
		return hlWarnSt
	default:
		return hlFailSt
	}
}

func (m statusUIModel) innerWidth() int {
	w := m.width - 4
	if w < 60 {
		w = 60
	}
	return w
}

func (m statusUIModel) visLines() int {
	h := m.height
	if h < 10 {
		h = 10
	}
	v := h - 5
	if v < 1 {
		v = 1
	}
	return v
}

// ── build lines ───────────────────────────────────────────────────────────────

// statusVMLines renders the Proxmox VM section rows.
func statusVMLines(d statusData) []string {
	lines := []string{"", "  " + hlSectSt.Render("Proxmox VMs")}
	if d.VMHint != "" {
		lines = append(lines, "    "+hlInfoSt.Render("·  "+d.VMHint))
		return lines
	}
	for _, vm := range d.VMs {
		st := vmRunningStyle(vm.Status)
		icon := st.Render("✓")
		if strings.ToLower(vm.Status) != "running" {
			icon = hlFailSt.Render("✗")
		}
		status := vm.Status
		if status == "" {
			status = "unknown"
		}
		name := ""
		if vm.Name != "" {
			name = "  " + hlMutedSt.Render("("+vm.Name+")")
		}
		lines = append(lines, fmt.Sprintf("    %s  VMID %-6d  %s%s",
			icon, vm.VMID, st.Render(status), name))
	}
	return lines
}

// statusK8sLines renders all Kubernetes sections (nodes, pods, resources).
func statusK8sLines(d statusData) []string {
	if !d.K8sReachable {
		return []string{
			"",
			"  " + hlSectSt.Render("Kubernetes"),
			"    " + hlFailSt.Render("✗  Not reachable: "+d.K8sErr),
		}
	}
	var lines []string

	// Nodes
	lines = append(lines, "", "  "+hlSectSt.Render("Nodes"))
	lines = append(lines, "    "+hlColHdrSt.Render(fmt.Sprintf(
		"%-28s  %-8s  %-14s  %-15s  %s",
		"NAME", "STATUS", "ROLE", "INTERNAL-IP", "VERSION",
	)))
	for _, n := range d.Nodes {
		readySt := hlOKSt
		icon := hlOKSt.Render("✓")
		if n.Ready != "Ready" {
			readySt = hlFailSt
			icon = hlFailSt.Render("✗")
		}
		lines = append(lines, fmt.Sprintf("  %s  %s  %s  %s  %s  %s",
			icon,
			hlLblSt.Render(fmt.Sprintf("%-28s", n.Name)),
			readySt.Render(fmt.Sprintf("%-8s", n.Ready)),
			hlValSt.Render(fmt.Sprintf("%-14s", n.Role)),
			hlValSt.Render(fmt.Sprintf("%-15s", n.IP)),
			hlMutedSt.Render(n.Version),
		))
	}

	// System pods
	lines = append(lines, "", "  "+hlSectSt.Render("System Pods  (kube-system)"))
	lines = append(lines, "    "+hlColHdrSt.Render(fmt.Sprintf(
		"%-42s  %-6s  %-12s  %-8s  %s",
		"NAME", "READY", "STATUS", "RESTARTS", "NODE",
	)))
	for _, p := range d.Pods {
		icon := hlOKSt.Render("✓")
		if p.Phase == "Succeeded" {
			icon = hlInfoSt.Render("·")
		} else if p.Phase != "Running" {
			icon = hlFailSt.Render("✗")
		}
		restartSt := hlValSt
		if p.Restarts > 20 {
			restartSt = hlFailSt
		} else if p.Restarts > 5 {
			restartSt = hlWarnSt
		}
		lines = append(lines, fmt.Sprintf("  %s  %s  %s  %s  %s  %s",
			icon,
			hlLblSt.Render(fmt.Sprintf("%-42s", truncate(p.Name, 42))),
			hlValSt.Render(fmt.Sprintf("%-6s", p.Ready)),
			podPhaseStyle(p.Phase).Render(fmt.Sprintf("%-12s", p.Phase)),
			restartSt.Render(fmt.Sprintf("%-8d", p.Restarts)),
			hlMutedSt.Render(p.Node),
		))
	}
	if d.PodsTrimmed > 0 {
		lines = append(lines, "    "+hlMutedSt.Render(fmt.Sprintf("… %d more pods omitted", d.PodsTrimmed)))
	}

	// Node resources
	lines = append(lines, "", "  "+hlSectSt.Render("Node Resources"))
	lines = append(lines, "    "+hlColHdrSt.Render(fmt.Sprintf(
		"%-28s  %-18s  %-20s  %s",
		"NAME", "CPU (alloc/cap)", "MEM (alloc/cap)", "MAX PODS",
	)))
	for _, r := range d.NodeRes {
		lines = append(lines, fmt.Sprintf("    %s  %s  %s  %s",
			hlLblSt.Render(fmt.Sprintf("%-28s", r.Name)),
			hlValSt.Render(fmt.Sprintf("%-18s", r.CPU)),
			hlValSt.Render(fmt.Sprintf("%-20s", r.Mem)),
			hlValSt.Render(r.Pods),
		))
	}
	return lines
}

func (m statusUIModel) buildLines(inner int) []string {
	div := hlDivSt.Render(strings.Repeat("─", inner))
	d := m.data

	vmLines := statusVMLines(d)
	k8sLines := statusK8sLines(d)
	lines := make([]string, 0, 3+len(vmLines)+len(k8sLines)+3)
	lines = append(lines,
		"",
		"  "+hlTitleSt.Render("Cluster Status")+"  "+hlMutedSt.Render(d.ClusterName),
		"  "+div,
	)
	lines = append(lines, vmLines...)
	lines = append(lines, k8sLines...)
	lines = append(lines, "", "  "+hlMutedSt.Render("Inventory: "+d.InventoryPath), "")
	return lines
}

// ── view ──────────────────────────────────────────────────────────────────────

func (m statusUIModel) view() string {
	h := m.height
	if h < 10 {
		h = 10
	}

	if m.sub == statusLoading {
		frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
		spin := hlOKSt.Render(frames[m.spinFrame%len(frames)])
		var sb strings.Builder
		for i := 0; i < h/2-1; i++ {
			sb.WriteByte('\n')
		}
		sb.WriteString("  " + spin + "  " + hlLblSt.Render("Loading cluster status…"))
		return sb.String()
	}

	inner := m.innerWidth()
	lines := m.buildLines(inner)
	total := len(lines)
	vis := m.visLines()
	maxScroll := total - vis
	if maxScroll < 0 {
		maxScroll = 0
	}
	scroll := m.scroll
	if scroll > maxScroll {
		scroll = maxScroll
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

	scrollInfo := hlMutedSt.Render(fmt.Sprintf("[%d/%d]", scroll+1, total))
	hint := hlHintSt.Render("↑↓ / j k  scroll    g G  top/end    PgUp PgDn    r  refresh    esc  back")
	hintGap := inner - visW(hint) - visW(scrollInfo) + 2
	if hintGap < 1 {
		hintGap = 1
	}
	sb.WriteString("\n")
	sb.WriteString("  " + hint + strings.Repeat(" ", hintGap) + scrollInfo + "\n")
	return sb.String()
}
