package main

import (
	"fmt"

	"github.com/MarcelSchindel/proxkube/internal/tui"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// ── sub-states ────────────────────────────────────────────────────────────────

type scaleSubState int

const (
	scaleLoading          scaleSubState = iota
	scaleMenu                           // Add / Remove / Replace / Maintenance / Prune choice
	scaleAddInput                       // type how many workers to add
	scaleRemoveList                     // pick which worker to remove
	scaleConfirmRemove                  // confirm single removal
	scaleReplaceList                    // pick which worker to replace
	scaleConfirmReplace                 // confirm replacement (destructive)
	scaleNodeList                       // all nodes for drain/cordon
	scaleNodeActions                    // cordon / uncordon / drain picker
	scaleNodeConfirmDrain               // confirm drain (destructive)
	scalePruneList                      // shows orphan VMs about to be destroyed
	scaleRunning                        // streaming progress
	scaleOutput                         // result panel
)

// ── model ─────────────────────────────────────────────────────────────────────

type scaleUIModel struct {
	cfg           runtimeConfig
	sub           scaleSubState
	width         int
	height        int
	spinFrame     int
	data          scaleData
	menuCursor    int    // 0=Add, 1=Remove, 2=Replace, 3=Maintenance, 4=Prune Orphans
	addInput      string // number typed by user
	rmCursor      int    // which worker to remove
	replaceCursor int    // which worker to replace
	// maintenance
	allNodes      []nodeMaintenanceInfo
	nodeCursor    int
	nodeActionCur int // 0=Cordon 1=Uncordon 2=Drain
	// prune
	orphans    []orphanVM
	liveLines  []string
	outTitle   string
	outErr     error
	backToMenu bool
}

func newScaleUIModel(cfg runtimeConfig) scaleUIModel {
	return scaleUIModel{cfg: cfg, sub: scaleLoading}
}

// ── messages ──────────────────────────────────────────────────────────────────

type scaleDataMsg struct {
	data scaleData
	err  error
}

type scaleDoneMsg struct {
	title string
	err   error
}

type scaleNodesLoadedMsg struct {
	nodes []nodeMaintenanceInfo
	err   error
}

type scalePruneLoadedMsg struct {
	orphans []orphanVM
	err     error
}

// ── commands ──────────────────────────────────────────────────────────────────

func (m scaleUIModel) loadCmd() tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		data, err := gatherScaleData(cfg)
		return scaleDataMsg{data: data, err: err}
	}
}

func scaleAddCmd(cfg runtimeConfig, count int) tea.Cmd {
	return func() tea.Msg {
		var lines []string
		err := scaleOutWorkers(cfg, count, func(l string) {
			lines = append(lines, l)
		})
		title := fmt.Sprintf("Added %d Worker(s)", count)
		if err != nil {
			title = "Scale-Out Failed"
		}
		return scaleDoneMsg{title: title, err: err}
	}
}

func scaleLoadNodesCmd(cfg runtimeConfig) tea.Cmd {
	return func() tea.Msg {
		nodes, err := allNodeInfos(cfg)
		return scaleNodesLoadedMsg{nodes: nodes, err: err}
	}
}

func scaleNodeActionCmd(cfg runtimeConfig, nodeName, action string) tea.Cmd {
	return func() tea.Msg {
		var args []string
		switch action {
		case "cordon":
			args = []string{"cordon", nodeName}
		case "uncordon":
			args = []string{"uncordon", nodeName}
		case "drain":
			args = []string{"drain", nodeName,
				"--ignore-daemonsets", "--delete-emptydir-data",
				"--grace-period=30", "--timeout=5m"}
		}
		_, err := kubectlRun(cfg, args...)
		title := "Node " + action + ": " + nodeName
		if err != nil {
			title = action + " failed"
		}
		return scaleDoneMsg{title: title, err: err}
	}
}

func scalePruneLoadCmd(cfg runtimeConfig) tea.Cmd {
	return func() tea.Msg {
		orphans, err := findOrphanVMs(cfg)
		return scalePruneLoadedMsg{orphans: orphans, err: err}
	}
}

func scalePruneRunCmd(cfg runtimeConfig) tea.Cmd {
	return func() tea.Msg {
		var lines []string
		orphans, err := scalePruneOrphans(cfg, false, func(l string) {
			lines = append(lines, l)
		})
		title := fmt.Sprintf("Prune complete — %d orphan VM(s) removed", len(orphans))
		if err != nil {
			title = "Prune Failed"
		}
		return scaleDoneMsg{title: title, err: err}
	}
}

func scaleRemoveCmd(cfg runtimeConfig, worker workerNodeInfo) tea.Cmd {
	return func() tea.Msg {
		var lines []string
		err := scaleInWorker(cfg, worker, false, func(l string) {
			lines = append(lines, l)
		})
		title := "Worker Removed: " + worker.Name
		if err != nil {
			title = "Remove Failed"
		}
		return scaleDoneMsg{title: title, err: err}
	}
}

func scaleReplaceCmd(cfg runtimeConfig, worker workerNodeInfo) tea.Cmd {
	return func() tea.Msg {
		var lines []string
		say := func(l string) { lines = append(lines, l) }
		err := scaleInWorker(cfg, worker, false, say)
		if err == nil {
			err = scaleOutWorkers(cfg, 1, say)
		}
		title := "Worker Replaced: " + worker.Name
		if err != nil {
			title = "Replace Failed"
		}
		return scaleDoneMsg{title: title, err: err}
	}
}

// ── update ────────────────────────────────────────────────────────────────────

func (m scaleUIModel) update(msg tea.Msg) (scaleUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case scaleDataMsg:
		m.data = msg.data
		m.rmCursor = 0
		if msg.err != nil {
			m.outTitle = "Load Error"
			m.outErr = msg.err
			m.sub = scaleOutput
		} else {
			m.sub = scaleMenu
		}

	case scaleDoneMsg:
		m.outTitle = msg.title
		m.outErr = msg.err
		m.sub = scaleOutput

	case scaleNodesLoadedMsg:
		m.allNodes = msg.nodes
		m.nodeCursor = 0
		if msg.err != nil {
			m.outTitle = "Load Error"
			m.outErr = msg.err
			m.sub = scaleOutput
		} else {
			m.sub = scaleNodeList
		}

	case scalePruneLoadedMsg:
		m.orphans = msg.orphans
		if msg.err != nil {
			m.outTitle = "Load Error"
			m.outErr = msg.err
			m.sub = scaleOutput
		} else {
			m.sub = scalePruneList
		}

	case tea.KeyMsg:
		switch m.sub {
		case scaleMenu:
			return m.handleMenuKey(msg)
		case scaleAddInput:
			return m.handleAddInputKey(msg)
		case scaleRemoveList:
			return m.handleRemoveListKey(msg)
		case scaleConfirmRemove:
			return m.handleConfirmKey(msg)
		case scaleReplaceList:
			return m.handleReplaceListKey(msg)
		case scaleConfirmReplace:
			return m.handleConfirmReplaceKey(msg)
		case scaleNodeList:
			return m.handleNodeListKey(msg)
		case scaleNodeActions:
			return m.handleNodeActionsKey(msg)
		case scaleNodeConfirmDrain:
			return m.handleNodeConfirmDrainKey(msg)
		case scalePruneList:
			return m.handlePruneListKey(msg)
		case scaleRunning:
			// no-op
		case scaleOutput:
			switch msg.String() {
			case "ctrl+c", "q", "esc", "backspace", "enter":
				m.sub = scaleLoading
				return m, m.loadCmd()
			}
		}
	}
	return m, nil
}

func (m scaleUIModel) handleMenuKey(msg tea.KeyMsg) (scaleUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q", "esc", "backspace":
		m.backToMenu = true
	case "up", "k":
		if m.menuCursor > 0 {
			m.menuCursor--
		}
	case "down", "j":
		if m.menuCursor < 4 {
			m.menuCursor++
		}
	case "enter", " ":
		switch m.menuCursor {
		case 0:
			m.sub = scaleAddInput
			m.addInput = "1"
		case 1:
			m.sub = scaleRemoveList
			m.rmCursor = 0
		case 2:
			m.sub = scaleReplaceList
			m.replaceCursor = 0
		case 3:
			m.sub = scaleLoading
			return m, scaleLoadNodesCmd(m.cfg)
		case 4:
			m.sub = scaleLoading
			return m, scalePruneLoadCmd(m.cfg)
		}
	}
	return m, nil
}

func (m scaleUIModel) handlePruneListKey(msg tea.KeyMsg) (scaleUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q", "esc", "backspace", "n", "N":
		m.sub = scaleMenu
	case "y", "Y", "enter":
		if len(m.orphans) > 0 {
			m.sub = scaleRunning
			m.liveLines = nil
			m.outTitle = fmt.Sprintf("Pruning %d orphan VM(s)…", len(m.orphans))
			return m, scalePruneRunCmd(m.cfg)
		}
		m.sub = scaleMenu
	}
	return m, nil
}

func (m scaleUIModel) handleReplaceListKey(msg tea.KeyMsg) (scaleUIModel, tea.Cmd) {
	n := len(m.data.Workers)
	switch msg.String() {
	case "ctrl+c", "q", "esc", "backspace":
		m.sub = scaleMenu
	case "up", "k":
		if m.replaceCursor > 0 {
			m.replaceCursor--
		}
	case "down", "j":
		if m.replaceCursor < n-1 {
			m.replaceCursor++
		}
	case "enter", " ":
		if m.replaceCursor < n {
			m.sub = scaleConfirmReplace
		}
	}
	return m, nil
}

func (m scaleUIModel) handleConfirmReplaceKey(msg tea.KeyMsg) (scaleUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "esc", "n", "N", "backspace":
		m.sub = scaleReplaceList
	case "y", "Y", "enter":
		if m.replaceCursor < len(m.data.Workers) {
			w := m.data.Workers[m.replaceCursor]
			m.sub = scaleRunning
			m.liveLines = nil
			return m, scaleReplaceCmd(m.cfg, w)
		}
	}
	return m, nil
}

func (m scaleUIModel) handleNodeListKey(msg tea.KeyMsg) (scaleUIModel, tea.Cmd) {
	n := len(m.allNodes)
	switch msg.String() {
	case "ctrl+c", "q", "esc", "backspace":
		m.sub = scaleMenu
	case "up", "k":
		if m.nodeCursor > 0 {
			m.nodeCursor--
		}
	case "down", "j":
		if m.nodeCursor < n-1 {
			m.nodeCursor++
		}
	case "r", "R":
		return m, scaleLoadNodesCmd(m.cfg)
	case "enter", " ":
		if n > 0 {
			m.nodeActionCur = 0
			m.sub = scaleNodeActions
		}
	}
	return m, nil
}

func (m scaleUIModel) handleNodeActionsKey(msg tea.KeyMsg) (scaleUIModel, tea.Cmd) {
	switch msg.String() {
	case "esc", "backspace":
		m.sub = scaleNodeList
	case "ctrl+c", "q":
		m.backToMenu = true
	case "up", "k":
		if m.nodeActionCur > 0 {
			m.nodeActionCur--
		}
	case "down", "j":
		if m.nodeActionCur < 2 {
			m.nodeActionCur++
		}
	case "enter", " ":
		if m.nodeCursor >= len(m.allNodes) {
			break
		}
		node := m.allNodes[m.nodeCursor]
		switch m.nodeActionCur {
		case 0: // cordon
			m.sub = scaleRunning
			m.liveLines = nil
			m.outTitle = "Cordoning " + node.Name + "…"
			return m, scaleNodeActionCmd(m.cfg, node.Name, "cordon")
		case 1: // uncordon
			m.sub = scaleRunning
			m.liveLines = nil
			m.outTitle = "Uncordoning " + node.Name + "…"
			return m, scaleNodeActionCmd(m.cfg, node.Name, "uncordon")
		case 2: // drain — confirm first
			m.sub = scaleNodeConfirmDrain
		}
	}
	return m, nil
}

func (m scaleUIModel) handleNodeConfirmDrainKey(msg tea.KeyMsg) (scaleUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "esc", "n", "N", "backspace":
		m.sub = scaleNodeActions
	case "y", "Y", "enter":
		if m.nodeCursor < len(m.allNodes) {
			node := m.allNodes[m.nodeCursor]
			m.sub = scaleRunning
			m.liveLines = nil
			m.outTitle = "Draining " + node.Name + "…"
			return m, scaleNodeActionCmd(m.cfg, node.Name, "drain")
		}
	}
	return m, nil
}

func (m scaleUIModel) handleAddInputKey(msg tea.KeyMsg) (scaleUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "esc", "backspace":
		m.sub = scaleMenu
	case "ctrl+h", "delete":
		if len(m.addInput) > 0 {
			m.addInput = m.addInput[:len(m.addInput)-1]
		}
	case "enter":
		count := 0
		_, _ = fmt.Sscanf(m.addInput, "%d", &count)
		if count > 0 {
			m.sub = scaleRunning
			m.liveLines = nil
			return m, scaleAddCmd(m.cfg, count)
		}
	default:
		ch := msg.String()
		if len(ch) == 1 && ch[0] >= '0' && ch[0] <= '9' {
			m.addInput += ch
		}
	}
	return m, nil
}

func (m scaleUIModel) handleRemoveListKey(msg tea.KeyMsg) (scaleUIModel, tea.Cmd) {
	n := len(m.data.Workers)
	switch msg.String() {
	case "ctrl+c", "q", "esc", "backspace":
		m.sub = scaleMenu
	case "up", "k":
		if m.rmCursor > 0 {
			m.rmCursor--
		}
	case "down", "j":
		if m.rmCursor < n-1 {
			m.rmCursor++
		}
	case "enter", " ":
		if m.rmCursor < n {
			m.sub = scaleConfirmRemove
		}
	}
	return m, nil
}

func (m scaleUIModel) handleConfirmKey(msg tea.KeyMsg) (scaleUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "esc", "n", "N", "backspace":
		m.sub = scaleRemoveList
	case "y", "Y", "enter":
		if m.rmCursor < len(m.data.Workers) {
			w := m.data.Workers[m.rmCursor]
			m.sub = scaleRunning
			m.liveLines = nil
			return m, scaleRemoveCmd(m.cfg, w)
		}
	}
	return m, nil
}

// ── styles ────────────────────────────────────────────────────────────────────

var (
	scTitle  = lipgloss.NewStyle().Foreground(clrTitle).Bold(true)
	scDim    = lipgloss.NewStyle().Foreground(clrDim)
	scMuted  = lipgloss.NewStyle().Foreground(clrMuted)
	scAccent = lipgloss.NewStyle().Foreground(clrAccent).Bold(true)
	scGreen  = lipgloss.NewStyle().Foreground(clrGreen)
	scAmber  = lipgloss.NewStyle().Foreground(clrAmber)
	scRed    = lipgloss.NewStyle().Foreground(clrRed)
	scInput  = lipgloss.NewStyle().Foreground(clrWhite).Bold(true).
			Background(tui.ColorPanelDim).Padding(0, 1)
	scSelected = lipgloss.NewStyle().Foreground(tui.ColorSelect).Bold(true)
)
