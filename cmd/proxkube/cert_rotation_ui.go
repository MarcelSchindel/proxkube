package main

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// ── sub-states ────────────────────────────────────────────────────────────────

type certRotSubState int

const (
	certRotLoading certRotSubState = iota
	certRotConfirm
	certRotRunning
	certRotOutput
)

// ── model ─────────────────────────────────────────────────────────────────────

type certRotUIModel struct {
	cfg          runtimeConfig
	sub          certRotSubState
	width        int
	height       int
	spinFrame    int
	snaps        []certExpirySnapshot
	liveLines    []string
	streamReader tea.Cmd
	outTitle     string
	outErr       error
	scroll       int
	backToMenu   bool
}

func newCertRotUIModel(cfg runtimeConfig) certRotUIModel {
	return certRotUIModel{cfg: cfg, sub: certRotLoading}
}

// ── messages ──────────────────────────────────────────────────────────────────

type certRotSnapsMsg struct {
	snaps []certExpirySnapshot
	err   error
}

type certRotLiveLineMsg string

type certRotDoneMsg struct {
	title string
	err   error
}

// ── commands ──────────────────────────────────────────────────────────────────

func (m certRotUIModel) loadCmd() tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		s, err := gatherCertExpirySnapshot(cfg)
		return certRotSnapsMsg{snaps: s, err: err}
	}
}

func certRotRunCmd(cfg runtimeConfig) tea.Cmd {
	lineCh := make(chan string, 64)
	doneCh := make(chan error, 1)
	go func() {
		err := rotateKubeadmCerts(cfg, func(l string) {
			lineCh <- l
		})
		close(lineCh)
		doneCh <- err
	}()
	title := "Certificates Renewed"
	return func() tea.Msg {
		if l, ok := <-lineCh; ok {
			return certRotLiveLineMsg(l)
		}
		err := <-doneCh
		if err != nil {
			title = "Cert Rotation Failed"
		}
		return certRotDoneMsg{title: title, err: err}
	}
}

// ── update ────────────────────────────────────────────────────────────────────

func (m certRotUIModel) update(msg tea.Msg) (certRotUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case certRotSnapsMsg:
		m.snaps = msg.snaps
		m.sub = certRotConfirm

	case certRotLiveLineMsg:
		m.liveLines = append(m.liveLines, string(msg))
		if m.streamReader != nil {
			return m, m.streamReader
		}

	case certRotDoneMsg:
		m.streamReader = nil
		m.outTitle = msg.title
		m.outErr = msg.err
		m.scroll = 0
		m.sub = certRotOutput

	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m certRotUIModel) handleKey(msg tea.KeyMsg) (certRotUIModel, tea.Cmd) {
	switch m.sub {
	case certRotConfirm:
		return m.handleConfirmKey(msg)
	case certRotRunning:
		// no-op; rotation cannot be safely cancelled mid-flight
	case certRotOutput:
		return m.handleOutputKey(msg)
	case certRotLoading:
		if msg.String() == "ctrl+c" || msg.String() == "esc" {
			m.backToMenu = true
		}
	}
	return m, nil
}

func (m certRotUIModel) handleConfirmKey(msg tea.KeyMsg) (certRotUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q", "esc", "backspace", "n", "N":
		m.backToMenu = true
	case "y", "Y", "enter":
		m.sub = certRotRunning
		m.liveLines = nil
		m.outTitle = "Renewing certificates…"
		m.streamReader = certRotRunCmd(m.cfg)
		return m, m.streamReader
	}
	return m, nil
}

func (m certRotUIModel) handleOutputKey(msg tea.KeyMsg) (certRotUIModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q", "esc", "backspace", "enter":
		m.backToMenu = true
		return m, nil
	}
	vis := m.outputVisLines()
	total := len(m.buildOutputLines(m.outputInnerWidth()))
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
	return m, nil
}

// ── view ──────────────────────────────────────────────────────────────────────

func (m certRotUIModel) outputInnerWidth() int {
	w := m.width
	if w < 80 {
		w = 80
	}
	return w - 4
}

func (m certRotUIModel) outputVisLines() int {
	h := m.height
	if h < 12 {
		h = 12
	}
	// 4 rows header (blank, title, border, blank) + 2 rows footer (border, hint)
	v := h - 6
	if v < 1 {
		v = 1
	}
	return v
}

func (m certRotUIModel) buildOutputLines(inner int) []string {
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

func (m certRotUIModel) view() string {
	w := m.width
	if w < 80 {
		w = 80
	}
	inner := w - 4
	title := etcdTitleStyle.Render("  🔐  Cert Rotation — " + m.cfg.ClusterName)
	border := etcdDimStyle.Render("  " + strings.Repeat("─", inner))

	var lines []string
	lines = append(lines, "", title, border, "")
	lines = append(lines, m.viewBody(inner)...)

	hint := m.viewHint(inner)
	if hint != "" {
		for len(lines) < m.height-3 {
			lines = append(lines, "")
		}
		lines = append(lines, border, "  "+etcdDimStyle.Render(hint))
	}
	return strings.Join(lines, "\n")
}

func (m certRotUIModel) viewBody(inner int) []string {
	switch m.sub {
	case certRotLoading:
		spin := spinnerFrames[m.spinFrame%len(spinnerFrames)]
		return []string{"  " + etcdAmberStyle.Render(spin) + "  " +
			etcdMutedStyle.Render("Reading kubeadm certs check-expiration on each CP…")}

	case certRotConfirm:
		return m.viewConfirm(inner)

	case certRotRunning:
		return m.viewRunningBody(inner)

	case certRotOutput:
		return m.viewOutputBody(inner)
	}
	return nil
}

func (m certRotUIModel) viewRunningBody(inner int) []string {
	spin := spinnerFrames[m.spinFrame%len(spinnerFrames)]
	// tail-window: show the most recent lines so output doesn't overflow the terminal
	vis := m.outputVisLines() - 2 // reserve for spinner + blank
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

func (m certRotUIModel) viewOutputBody(inner int) []string {
	outLines := m.buildOutputLines(inner)
	vis := m.outputVisLines()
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

func (m certRotUIModel) viewHint(inner int) string {
	switch m.sub {
	case certRotConfirm:
		return "y  confirm and rotate    n / esc  cancel"
	case certRotOutput:
		total := len(m.buildOutputLines(inner))
		vis := m.outputVisLines()
		maxScroll := total - vis
		if maxScroll < 0 {
			maxScroll = 0
		}
		scroll := m.scroll
		if scroll > maxScroll {
			scroll = maxScroll
		}
		scrollInfo := ""
		if total > vis {
			scrollInfo = fmt.Sprintf("    [%d/%d]", scroll+1, total)
		}
		return "↑↓ / j k  scroll    g G  top/end    enter / esc  back" + scrollInfo
	}
	return ""
}

func (m certRotUIModel) viewConfirm(inner int) []string {
	var lines []string
	lines = append(lines,
		"  "+etcdHeaderStyle.Render("Current certificate expiry"),
		"",
	)
	if len(m.snaps) == 0 {
		lines = append(lines, "  "+etcdMutedStyle.Render("No control planes configured."))
		return lines
	}
	for _, s := range m.snaps {
		if s.HasErr {
			lines = append(lines, "  "+etcdRedStyle.Render("✗  "+s.CP+": "+s.Err))
			continue
		}
		daysStr := "?"
		st := etcdMutedStyle
		if s.Days >= 0 {
			daysStr = fmt.Sprintf("%dd", s.Days)
			switch {
			case s.Days < 30:
				st = etcdRedStyle
			case s.Days < 90:
				st = etcdAmberStyle
			default:
				st = etcdGreenStyle
			}
		}
		lines = append(lines, "  "+etcdMutedStyle.Render(s.CP)+"   "+
			st.Render("soonest expiry: "+daysStr))
	}
	lines = append(lines,
		"",
		"  "+etcdAmberStyle.Render("Rotate kubeadm-managed certificates on all control planes?"),
		"",
		"  "+etcdMutedStyle.Render("Per CP:"),
		"  "+etcdMutedStyle.Render("  • sudo kubeadm certs renew all"),
		"  "+etcdMutedStyle.Render("  • static-pod bounce (apiserver / controller-manager / scheduler / etcd)"),
		"  "+etcdMutedStyle.Render("  • systemctl restart kubelet"),
		"  "+etcdMutedStyle.Render("  • wait for /healthz to return ok"),
		"",
	)
	if m.cfg.CPCount == 1 {
		lines = append(lines,
			"  "+etcdAmberStyle.Render("⚠  Single-CP cluster: brief control-plane downtime (~10-20s) is expected."),
			"",
		)
	}
	lines = append(lines, "  "+etcdAmberStyle.Render("Press y to confirm, n or esc to cancel."))
	return lines
}
