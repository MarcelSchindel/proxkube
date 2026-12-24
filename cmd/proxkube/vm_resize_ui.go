package main

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
)

// ── sub-states ────────────────────────────────────────────────────────────────

type vmResizeSubState int

const (
	vmResizeLoading  vmResizeSubState = iota
	vmResizeList                      // pick which node to resize
	vmResizeInputCPU                  // type new core count
	vmResizeInputMem                  // type new memory (MiB)
	vmResizeConfirm
	vmResizeRunning
	vmResizeOutput
)

// ── model ─────────────────────────────────────────────────────────────────────

type vmResizeUIModel struct {
	cfg          runtimeConfig
	sub          vmResizeSubState
	width        int
	height       int
	spinFrame    int
	nodes        []vmResizeNodeInfo
	loadErr      error
	cursor       int    // which node is selected
	inputCPU     string // user-typed core count
	inputMem     string // user-typed memory in MiB
	newCores     int
	newMemoryMB  int
	liveLines    []string
	streamReader tea.Cmd
	outTitle     string
	outErr       error
	scroll       int
	backToMenu   bool
}

func newVMResizeUIModel(cfg runtimeConfig) vmResizeUIModel {
	return vmResizeUIModel{cfg: cfg, sub: vmResizeLoading}
}

// ── messages ──────────────────────────────────────────────────────────────────

type vmResizeDataMsg struct {
	nodes []vmResizeNodeInfo
	err   error
}

type vmResizeLiveLineMsg string

type vmResizeDoneMsg struct {
	err error
}

// ── commands ──────────────────────────────────────────────────────────────────

func (m vmResizeUIModel) loadCmd() tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		nodes, err := gatherVMResizeNodes(cfg)
		return vmResizeDataMsg{nodes: nodes, err: err}
	}
}

func vmResizeRunCmd(cfg runtimeConfig, node vmResizeNodeInfo, cores, memMB int) tea.Cmd {
	lineCh := make(chan string, 64)
	doneCh := make(chan error, 1)
	go func() {
		err := resizeVMNode(cfg, node, cores, memMB, func(l string) { lineCh <- l })
		close(lineCh)
		doneCh <- err
	}()
	return func() tea.Msg {
		if l, ok := <-lineCh; ok {
			return vmResizeLiveLineMsg(l)
		}
		return vmResizeDoneMsg{err: <-doneCh}
	}
}

// ── update ────────────────────────────────────────────────────────────────────

func (m vmResizeUIModel) update(msg tea.Msg) (vmResizeUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case vmResizeDataMsg:
		m.nodes = msg.nodes
		m.loadErr = msg.err
		m.sub = vmResizeList

	case vmResizeLiveLineMsg:
		m.liveLines = append(m.liveLines, string(msg))
		if m.streamReader != nil {
			return m, m.streamReader
		}

	case vmResizeDoneMsg:
		m.streamReader = nil
		m.outErr = msg.err
		if msg.err != nil {
			m.outTitle = "VM Resize Failed"
		} else {
			m.outTitle = "VM Resize Complete"
		}
		m.scroll = 0
		m.sub = vmResizeOutput

	case tea.KeyMsg:
		switch m.sub {
		case vmResizeLoading:
			if msg.String() == "ctrl+c" || msg.String() == "esc" {
				m.backToMenu = true
			}
		case vmResizeList:
			return m.handleListKey(msg)
		case vmResizeInputCPU:
			return m.handleInputKey(msg, &m.inputCPU, vmResizeInputMem)
		case vmResizeInputMem:
			return m.handleInputKey(msg, &m.inputMem, vmResizeConfirm)
		case vmResizeConfirm:
			return m.handleConfirmKey(msg)
		case vmResizeRunning:
			// no-op
		case vmResizeOutput:
			return m.handleOutputKey(msg)
		}
	}
	return m, nil
}

func (m vmResizeUIModel) handleConfirmKey(msg tea.KeyMsg) (vmResizeUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q", "esc", "backspace", "n", "N":
		m.sub = vmResizeList
	case "y", "Y", "enter":
		if m.cursor < len(m.nodes) {
			m.sub = vmResizeRunning
			m.liveLines = nil
			m.outTitle = "Resizing VM…"
			m.streamReader = vmResizeRunCmd(m.cfg, m.nodes[m.cursor], m.newCores, m.newMemoryMB)
			return m, m.streamReader
		}
	}
	return m, nil
}

func (m vmResizeUIModel) handleOutputKey(msg tea.KeyMsg) (vmResizeUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q", "esc", "backspace", "enter":
		m.backToMenu = true
		return m, nil
	}
	m.handleOutputScroll(msg)
	return m, nil
}

func (m vmResizeUIModel) handleListKey(msg tea.KeyMsg) (vmResizeUIModel, tea.Cmd) {
	total := len(m.nodes)
	switch msg.String() {
	case "ctrl+c", "q", "esc", "backspace":
		m.backToMenu = true
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < total-1 {
			m.cursor++
		}
	case "enter", " ":
		if m.cursor < total && m.nodes[m.cursor].vmid > 0 {
			n := m.nodes[m.cursor]
			m.inputCPU = strconv.Itoa(n.cores)
			m.inputMem = strconv.Itoa(n.memory)
			m.sub = vmResizeInputCPU
		}
	}
	return m, nil
}

func (m vmResizeUIModel) handleInputKey(msg tea.KeyMsg, input *string, next vmResizeSubState) (vmResizeUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q":
		m.backToMenu = true
	case "esc", "backspace":
		if next == vmResizeInputMem {
			m.sub = vmResizeList
		} else {
			m.sub = vmResizeInputCPU
		}
	case "enter":
		return m.handleInputEnter(input, next)
	default:
		applyDigitInput(msg, input)
	}
	return m, nil
}

func (m vmResizeUIModel) handleInputEnter(input *string, next vmResizeSubState) (vmResizeUIModel, tea.Cmd) {
	v, err := strconv.Atoi(strings.TrimSpace(*input))
	if err != nil || v < 1 {
		return m, nil
	}
	if next == vmResizeInputMem {
		m.newCores = v
		m.sub = vmResizeInputMem
	} else {
		m.newMemoryMB = v
		m.sub = vmResizeConfirm
	}
	return m, nil
}

func applyDigitInput(msg tea.KeyMsg, input *string) {
	if msg.Type == tea.KeyBackspace {
		if len(*input) > 0 {
			*input = (*input)[:len(*input)-1]
		}
		return
	}
	for _, r := range msg.String() {
		if unicode.IsDigit(r) {
			*input += string(r)
		}
	}
}

func (m *vmResizeUIModel) handleOutputScroll(msg tea.KeyMsg) {
	vis := m.visLines()
	total := len(m.buildOutputLines(m.innerWidth()))
	maxScroll := total - vis
	if maxScroll < 0 {
		maxScroll = 0
	}
	switch msg.String() {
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
}

// ── view ──────────────────────────────────────────────────────────────────────

func (m vmResizeUIModel) innerWidth() int {
	w := m.width - 4
	if w < 60 {
		w = 60
	}
	return w
}

func (m vmResizeUIModel) visLines() int {
	h := m.height
	if h < 12 {
		h = 12
	}
	v := h - 6
	if v < 1 {
		v = 1
	}
	return v
}

func (m vmResizeUIModel) buildOutputLines(inner int) []string {
	var lines []string
	if m.outErr != nil {
		lines = append(lines, "  "+etcdRedStyle.Render("✗  "+m.outTitle))
		for _, wl := range wrapToWidth(m.outErr.Error(), inner) {
			lines = append(lines, "  "+etcdDimStyle.Render(wl))
		}
		lines = append(lines, "")
	} else {
		lines = append(lines, "  "+etcdGreenStyle.Render("✓  "+m.outTitle))
		lines = append(lines, "")
	}
	for _, l := range m.liveLines {
		for _, wl := range wrapToWidth(l, inner) {
			lines = append(lines, "  "+etcdMutedStyle.Render(wl))
		}
	}
	return lines
}

func (m vmResizeUIModel) view() string {
	w := m.width
	if w < 80 {
		w = 80
	}
	inner := w - 4
	title := etcdTitleStyle.Render("  ⚙  VM Resize — " + m.cfg.ClusterName)
	border := etcdDimStyle.Render("  " + strings.Repeat("─", inner))

	var lines []string
	lines = append(lines, "", title, border, "")

	switch m.sub {
	case vmResizeLoading:
		spin := spinnerFrames[m.spinFrame%len(spinnerFrames)]
		lines = append(lines, "  "+etcdAmberStyle.Render(spin)+"  "+
			etcdMutedStyle.Render("Fetching node list from Proxmox…"))

	case vmResizeList:
		lines = append(lines, m.viewList(inner)...)

	case vmResizeInputCPU:
		lines = append(lines,
			"  "+etcdHeaderStyle.Render("New CPU cores for "+m.nodes[m.cursor].name),
			"",
			"  "+etcdMutedStyle.Render("Current: "+strconv.Itoa(m.nodes[m.cursor].cores)+" vCPU"),
			"",
			"  → "+etcdAmberStyle.Render(m.inputCPU)+"█",
		)

	case vmResizeInputMem:
		lines = append(lines,
			"  "+etcdHeaderStyle.Render("New memory (MiB) for "+m.nodes[m.cursor].name),
			"",
			"  "+etcdMutedStyle.Render(fmt.Sprintf("Current: %d MiB  (%.1f GiB)",
				m.nodes[m.cursor].memory, float64(m.nodes[m.cursor].memory)/1024)),
			"",
			"  → "+etcdAmberStyle.Render(m.inputMem)+"█",
		)

	case vmResizeConfirm:
		if m.cursor < len(m.nodes) {
			n := m.nodes[m.cursor]
			lines = append(lines,
				"  "+etcdHeaderStyle.Render("Confirm resize"),
				"",
				fmt.Sprintf("  Node   : %s  (%s)", etcdAmberStyle.Render(n.name), n.role),
				fmt.Sprintf("  VMID   : %d", n.vmid),
				fmt.Sprintf("  CPU    : %d → %s vCPU", n.cores, etcdGreenStyle.Render(strconv.Itoa(m.newCores))),
				fmt.Sprintf("  Memory : %d → %s MiB", n.memory, etcdGreenStyle.Render(strconv.Itoa(m.newMemoryMB))),
				"",
				"  "+etcdAmberStyle.Render("The VM will be stopped and restarted."),
				"  "+etcdAmberStyle.Render("Press y to confirm, n / esc to go back."),
			)
		}

	case vmResizeRunning:
		lines = append(lines, m.viewRunning(inner)...)

	case vmResizeOutput:
		lines = append(lines, m.viewOutputSection(inner)...)
	}

	hint := ""
	switch m.sub {
	case vmResizeList:
		hint = "↑↓ / j k  select    enter  resize    esc  back"
	case vmResizeInputCPU:
		hint = "type core count    enter  confirm    esc  back"
	case vmResizeInputMem:
		hint = "type memory in MiB    enter  confirm    esc  back"
	case vmResizeConfirm:
		hint = "y  confirm    n / esc  back"
	case vmResizeOutput:
		hint = "↑↓ / j k  scroll    enter / esc  back"
	}
	if hint != "" {
		for len(lines) < m.height-3 {
			lines = append(lines, "")
		}
		lines = append(lines, border, "  "+etcdDimStyle.Render(hint))
	}
	return strings.Join(lines, "\n")
}

func (m vmResizeUIModel) viewRunning(inner int) []string {
	spin := spinnerFrames[m.spinFrame%len(spinnerFrames)]
	vis := m.visLines() - 2
	if vis < 1 {
		vis = 1
	}
	var rendered []string
	for _, l := range m.liveLines {
		for _, wl := range wrapToWidth(l, inner) {
			rendered = append(rendered, "  "+etcdMutedStyle.Render(wl))
		}
	}
	start := 0
	if len(rendered) > vis {
		start = len(rendered) - vis
	}
	lines := make([]string, 0, 2+(len(rendered)-start))
	lines = append(lines,
		"  "+etcdAmberStyle.Render(spin)+"  "+etcdAmberStyle.Render(m.outTitle),
		"",
	)
	return append(lines, rendered[start:]...)
}

func (m vmResizeUIModel) viewOutputSection(inner int) []string {
	outLines := m.buildOutputLines(inner)
	vis := m.visLines()
	total := len(outLines)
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
	return outLines[scroll:end]
}

func (m vmResizeUIModel) viewList(inner int) []string {
	var lines []string

	if m.loadErr != nil {
		lines = append(lines,
			"  "+etcdRedStyle.Render("✗  "+m.loadErr.Error()),
			"  "+etcdMutedStyle.Render("Press esc to go back."),
		)
		return lines
	}

	lines = append(lines,
		"  "+etcdHeaderStyle.Render(fmt.Sprintf("  %-32s  %-14s  %s  %s",
			"NODE", "ROLE", "vCPU", "MEMORY")),
		"  "+etcdDimStyle.Render(strings.Repeat("─", inner-2)),
	)
	for i, n := range m.nodes {
		memStr := fmt.Sprintf("%d MiB", n.memory)
		if n.memory >= 1024 {
			memStr = fmt.Sprintf("%.0f GiB", float64(n.memory)/1024)
		}
		row := fmt.Sprintf("  %-32s  %-14s  %-5d  %s",
			strTrunc(n.name, 32), n.role, n.cores, memStr)
		if i == m.cursor {
			lines = append(lines, etcdHeaderStyle.Render("▶ "+row[2:]))
		} else {
			lines = append(lines, etcdMutedStyle.Render(row))
		}
	}
	return lines
}
