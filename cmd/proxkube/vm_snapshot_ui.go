package main

import (
	"fmt"
	"strings"

	"github.com/MarcelSchindel/proxkube/internal/tui"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// ── sub-states ────────────────────────────────────────────────────────────────

type vmSnapSubState int

const (
	vmSnapLoading         vmSnapSubState = iota
	vmSnapList                           // VM list + their snapshots
	vmSnapActions                        // action picker for selected item
	vmSnapConfirmRollback                // danger confirm
	vmSnapConfirmDelete                  // danger confirm
	vmSnapRunning                        // streaming progress
	vmSnapOutput                         // result panel
)

// ── model ─────────────────────────────────────────────────────────────────────

type vmSnapUIModel struct {
	cfg          runtimeConfig
	sub          vmSnapSubState
	width        int
	height       int
	spinFrame    int
	data         clusterSnapData
	vmCursor     int // which VM is selected
	snapCursor   int // which snapshot of the selected VM
	liveLines    []string
	streamReader tea.Cmd // re-issued after each live-line message
	outTitle     string
	outErr       error
	backToMenu   bool
}

func newVMSnapUIModel(cfg runtimeConfig) vmSnapUIModel {
	return vmSnapUIModel{cfg: cfg, sub: vmSnapLoading}
}

// ── messages ──────────────────────────────────────────────────────────────────

type vmSnapLoadedMsg struct {
	data clusterSnapData
	err  error
}

type vmSnapDoneMsg struct {
	title string
	err   error
}

type vmSnapLiveLineMsg string

// ── commands ──────────────────────────────────────────────────────────────────

func (m vmSnapUIModel) loadCmd() tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		data, err := gatherVMSnapshots(cfg)
		return vmSnapLoadedMsg{data: data, err: err}
	}
}

// vmSnapRunCreateAll runs createSnapshotAllVMs in a goroutine, streams each
// onLine call as a vmSnapLiveLineMsg, and emits a final vmSnapDoneMsg. The
// returned reader tea.Cmd must be re-issued by the update loop after every
// live-line message (command-chain pattern).
func vmSnapRunCreateAll(cfg runtimeConfig, snapName, desc string) tea.Cmd {
	lineCh := make(chan string, 64)
	doneCh := make(chan error, 1)
	go func() {
		err := createSnapshotAllVMs(cfg, snapName, desc, func(l string) {
			lineCh <- l
		})
		close(lineCh)
		doneCh <- err
	}()
	title := "Snapshot Created: " + snapName
	return func() tea.Msg {
		if l, ok := <-lineCh; ok {
			return vmSnapLiveLineMsg(l)
		}
		err := <-doneCh
		if err != nil {
			title = "Snapshot Failed"
		}
		return vmSnapDoneMsg{title: title, err: err}
	}
}

func vmSnapRunRollback(cfg runtimeConfig, vmid int, snapName string) tea.Cmd {
	return func() tea.Msg {
		var lines []string
		err := rollbackVMSnapshot(cfg, vmid, snapName, func(l string) {
			lines = append(lines, l)
		})
		title := "Rollback to: " + snapName
		if err != nil {
			title = "Rollback Failed"
		}
		return vmSnapDoneMsg{title: title, err: err}
	}
}

func vmSnapRunDelete(cfg runtimeConfig, vmid int, snapName string) tea.Cmd {
	return func() tea.Msg {
		err := deleteVMSnapshot(cfg, vmid, snapName)
		title := "Deleted: " + snapName
		if err != nil {
			title = "Delete Failed"
		}
		return vmSnapDoneMsg{title: title, err: err}
	}
}

// ── update ────────────────────────────────────────────────────────────────────

func (m vmSnapUIModel) update(msg tea.Msg) (vmSnapUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case vmSnapLoadedMsg:
		m.data = msg.data
		m.vmCursor = 0
		m.snapCursor = 0
		if msg.err != nil {
			m.outTitle = "Load Error"
			m.outErr = msg.err
			m.sub = vmSnapOutput
		} else {
			m.sub = vmSnapList
		}

	case vmSnapLiveLineMsg:
		m.liveLines = append(m.liveLines, string(msg))
		return m, m.streamReader

	case vmSnapDoneMsg:
		m.streamReader = nil
		m.outTitle = msg.title
		m.outErr = msg.err
		m.sub = vmSnapOutput

	case tea.KeyMsg:
		switch m.sub {
		case vmSnapList:
			return m.handleListKey(msg)
		case vmSnapActions:
			return m.handleActionsKey(msg)
		case vmSnapConfirmRollback, vmSnapConfirmDelete:
			return m.handleConfirmKey(msg)
		case vmSnapRunning:
			// no-op
		case vmSnapOutput:
			switch msg.String() {
			case "ctrl+c", "q", "esc", "backspace", "enter":
				m.sub = vmSnapLoading
				return m, m.loadCmd()
			}
		}
	}
	return m, nil
}

func (m vmSnapUIModel) handleListKey(msg tea.KeyMsg) (vmSnapUIModel, tea.Cmd) {
	n := len(m.data.VMs)
	switch msg.String() {
	case "ctrl+c", "q", "esc", "backspace":
		m.backToMenu = true
	case "up", "k":
		if m.vmCursor > 0 {
			m.vmCursor--
			m.snapCursor = 0
		}
	case "down", "j":
		if m.vmCursor < n-1 {
			m.vmCursor++
			m.snapCursor = 0
		}
	case "left", "h":
		if m.snapCursor > 0 {
			m.snapCursor--
		}
	case "right", "l":
		if m.vmCursor < len(m.data.VMs) {
			vm := m.data.VMs[m.vmCursor]
			if m.snapCursor < len(vm.Snapshots)-1 {
				m.snapCursor++
			}
		}
	case "r", "R":
		m.sub = vmSnapLoading
		return m, m.loadCmd()
	case "enter", " ":
		m.sub = vmSnapActions
	case "c":
		snapName := safeSnapName("manual")
		m.sub = vmSnapRunning
		m.liveLines = nil
		m.outTitle = "Snapshotting All VMs…"
		m.streamReader = vmSnapRunCreateAll(m.cfg, snapName, "manual snapshot")
		return m, m.streamReader
	}
	return m, nil
}

func (m vmSnapUIModel) handleActionsKey(msg tea.KeyMsg) (vmSnapUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "esc", "backspace", "q":
		m.sub = vmSnapList
	case "1":
		snapName := safeSnapName("manual")
		m.sub = vmSnapRunning
		m.liveLines = nil
		m.outTitle = "Snapshotting All VMs…"
		m.streamReader = vmSnapRunCreateAll(m.cfg, snapName, "manual snapshot")
		return m, m.streamReader
	case "2":
		if m.vmCursor < len(m.data.VMs) {
			vm := m.data.VMs[m.vmCursor]
			if len(vm.Snapshots) > 0 && m.snapCursor < len(vm.Snapshots) {
				m.sub = vmSnapConfirmRollback
			}
		}
	case "3":
		if m.vmCursor < len(m.data.VMs) {
			vm := m.data.VMs[m.vmCursor]
			if len(vm.Snapshots) > 0 && m.snapCursor < len(vm.Snapshots) {
				m.sub = vmSnapConfirmDelete
			}
		}
	}
	return m, nil
}

func (m vmSnapUIModel) handleConfirmKey(msg tea.KeyMsg) (vmSnapUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "esc", "n", "N", "backspace":
		m.sub = vmSnapList
	case "y", "Y", "enter":
		if m.vmCursor >= len(m.data.VMs) {
			m.sub = vmSnapList
			return m, nil
		}
		vm := m.data.VMs[m.vmCursor]
		if m.snapCursor >= len(vm.Snapshots) {
			m.sub = vmSnapList
			return m, nil
		}
		snap := vm.Snapshots[m.snapCursor]
		rollback := m.sub == vmSnapConfirmRollback
		m.sub = vmSnapRunning
		m.liveLines = nil
		if rollback {
			m.outTitle = "Rolling Back…"
			return m, vmSnapRunRollback(m.cfg, vm.VMID, snap.Name)
		}
		m.outTitle = "Deleting Snapshot…"
		return m, vmSnapRunDelete(m.cfg, vm.VMID, snap.Name)
	}
	return m, nil
}

// ── styles ────────────────────────────────────────────────────────────────────

var (
	vsTitle    = lipgloss.NewStyle().Foreground(clrTitle).Bold(true)
	vsDim      = lipgloss.NewStyle().Foreground(clrDim)
	vsMuted    = lipgloss.NewStyle().Foreground(clrMuted)
	vsAccent   = lipgloss.NewStyle().Foreground(clrAccent).Bold(true)
	vsGreen    = lipgloss.NewStyle().Foreground(clrGreen)
	vsAmber    = lipgloss.NewStyle().Foreground(clrAmber)
	vsRed      = lipgloss.NewStyle().Foreground(clrRed)
	vsSelected = lipgloss.NewStyle().Foreground(tui.ColorSelect)
	vsSnapName = lipgloss.NewStyle().Foreground(tui.ColorAccentDim)
)

// ── view ──────────────────────────────────────────────────────────────────────

func (m vmSnapUIModel) view() string {
	w := m.width
	if w < 80 {
		w = 80
	}

	title := vsTitle.Render("  📸  VM Snapshots — " + m.cfg.ClusterName)
	border := vsDim.Render("  " + strings.Repeat("─", w-4))

	var lines []string
	lines = append(lines, "", title, border, "")

	switch m.sub {
	case vmSnapLoading:
		spin := lipgloss.NewStyle().Foreground(clrAccent).Bold(true).Render(
			spinnerFrames[m.spinFrame%len(spinnerFrames)])
		lines = append(lines, "  "+spin+"  "+vsMuted.Render("Loading VM snapshots from Proxmox…"))

	case vmSnapList:
		lines = append(lines, m.viewList(w)...)

	case vmSnapActions:
		lines = append(lines, m.viewActions()...)

	case vmSnapConfirmRollback:
		lines = append(lines, m.viewConfirm("rollback", vsAmber)...)

	case vmSnapConfirmDelete:
		lines = append(lines, m.viewConfirm("delete", vsRed)...)

	case vmSnapRunning:
		lines = append(lines, m.viewSnapRunning(w)...)

	case vmSnapOutput:
		lines = append(lines, m.viewSnapOutput(w)...)
	}

	hint := ""
	switch m.sub {
	case vmSnapList:
		hint = "c snapshot all    enter actions    ↑↓ VM    ←→ snapshot    r refresh    esc back"
	case vmSnapActions:
		hint = "1-3 select action    esc back"
	case vmSnapConfirmRollback, vmSnapConfirmDelete:
		hint = "y confirm    n / esc cancel"
	}
	if hint != "" {
		for len(lines) < m.height-3 {
			lines = append(lines, "")
		}
		lines = append(lines, border, "  "+vsDim.Render(hint))
	}

	return strings.Join(lines, "\n")
}

func (m vmSnapUIModel) viewSnapRunning(w int) []string {
	spin := lipgloss.NewStyle().Foreground(clrAmber).Bold(true).Render(
		spinnerFrames[m.spinFrame%len(spinnerFrames)])
	lines := []string{
		"  " + spin + "  " + vsAmber.Render(m.outTitle),
		"",
	}
	vis := m.height - 8
	if vis < 1 {
		vis = 1
	}
	start := 0
	if len(m.liveLines) > vis {
		start = len(m.liveLines) - vis
	}
	for _, l := range m.liveLines[start:] {
		for _, wl := range wrapToWidth(l, w-4) {
			lines = append(lines, "  "+vsMuted.Render(wl))
		}
	}
	return lines
}

func (m vmSnapUIModel) viewSnapOutput(w int) []string {
	var lines []string
	if m.outErr != nil {
		lines = append(lines, "  "+vsRed.Render("✗  "+m.outTitle))
		for _, wl := range wrapToWidth(m.outErr.Error(), w-4) {
			lines = append(lines, "  "+vsDim.Render(wl))
		}
	} else {
		lines = append(lines, "  "+vsGreen.Render("✓  "+m.outTitle))
	}
	if len(m.liveLines) > 0 {
		lines = append(lines, "")
		for _, l := range m.liveLines {
			for _, wl := range wrapToWidth(l, w-4) {
				lines = append(lines, "  "+vsMuted.Render(wl))
			}
		}
	}
	lines = append(lines, "", "  "+vsDim.Render("Press enter or esc to refresh the snapshot list."))
	return lines
}

func (m vmSnapUIModel) viewList(w int) []string {
	var lines []string
	for i, vm := range m.data.VMs {
		isCurVM := i == m.vmCursor
		lines = append(lines, m.renderVMListRow(vm, isCurVM))
		if isCurVM {
			lines = append(lines, m.renderVMSnapshots(vm)...)
		}
	}
	return lines
}

func vmRoleStyle(role string) lipgloss.Style {
	switch role {
	case "CP":
		return lipgloss.NewStyle().Foreground(clrAccent)
	case "Worker":
		return lipgloss.NewStyle().Foreground(clrBlue)
	case "LB":
		return lipgloss.NewStyle().Foreground(clrAmber)
	default:
		return vsMuted
	}
}

func (m vmSnapUIModel) renderVMListRow(vm vmSnapInfo, isCurVM bool) string {
	prefix := "   "
	if isCurVM {
		prefix = vsAccent.Render("▶  ")
	}
	roleStr := vmRoleStyle(vm.Role).Render(fmt.Sprintf("[%-6s]", vm.Role))
	nameStr := vsMuted.Render(vm.VMName)
	if isCurVM {
		nameStr = vsSelected.Render(vm.VMName)
	}
	snapCount := fmt.Sprintf(" — %d snapshot(s)", len(vm.Snapshots))
	if vm.Err != nil {
		snapCount = vsRed.Render(" — error: " + vm.Err.Error())
	}
	return "  " + prefix + roleStr + " " + nameStr + vsDim.Render(snapCount)
}

func (m vmSnapUIModel) renderVMSnapshots(vm vmSnapInfo) []string {
	if vm.Err != nil {
		return nil
	}
	if len(vm.Snapshots) == 0 {
		return []string{
			"        " + vsDim.Render("(no snapshots)"),
			"",
		}
	}
	var lines []string
	for j, snap := range vm.Snapshots {
		snapPfx := "        "
		snapStyle := vsDim
		if j == m.snapCursor {
			snapPfx = "      " + vsAccent.Render("→ ")
			snapStyle = vsSnapName
		}
		timeStr := snapTimeFmt(snap.SnapTime)
		desc := strings.TrimSpace(snap.Description)
		if desc != "" {
			desc = "  " + vsDim.Render(desc)
		}
		lines = append(lines, "  "+snapPfx+snapStyle.Render(snap.Name)+"  "+vsDim.Render(timeStr)+desc)
	}
	return append(lines, "")
}

func (m vmSnapUIModel) viewActions() []string {
	vmName := ""
	snapName := ""
	if m.vmCursor < len(m.data.VMs) {
		vm := m.data.VMs[m.vmCursor]
		vmName = vm.VMName
		if m.snapCursor < len(vm.Snapshots) {
			snapName = vm.Snapshots[m.snapCursor].Name
		}
	}

	actions := []struct {
		key   string
		label string
		sty   lipgloss.Style
	}{
		{"1", "Snapshot All VMs  (name: auto-generated)", vsAccent},
		{"2", "Rollback " + vmName + " → " + snapName, vsAmber},
		{"3", "Delete snapshot " + snapName + " from " + vmName, vsRed},
	}

	lines := make([]string, 0, 2+len(actions))
	lines = append(lines, "  "+vsAccent.Render("Select action:"), "")
	for _, a := range actions {
		lines = append(lines,
			"  "+vsDim.Render("["+a.key+"]")+"  "+a.sty.Render(a.label))
	}
	return lines
}

func (m vmSnapUIModel) viewConfirm(action string, sty lipgloss.Style) []string {
	if m.vmCursor >= len(m.data.VMs) {
		return nil
	}
	vm := m.data.VMs[m.vmCursor]
	snapName := ""
	if m.snapCursor < len(vm.Snapshots) {
		snapName = vm.Snapshots[m.snapCursor].Name
	}
	return []string{
		"  " + sty.Render("⚠  Confirm "+action+"?"),
		"",
		"  " + vsMuted.Render("VM:       "+vm.VMName),
		"  " + vsMuted.Render("Snapshot: "+snapName),
		"",
		"  " + vsRed.Render("This operation cannot be undone."),
		"",
		"  " + sty.Render("Press y to confirm, n or esc to cancel."),
	}
}
