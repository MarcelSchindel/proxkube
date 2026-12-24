package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/tui"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type podLogsSubState int

const (
	podLogsNsLoading  podLogsSubState = iota
	podLogsNsList                     // pick namespace
	podLogsPodLoading                 // fetching pods in ns
	podLogsPodList                    // pick pod
	podLogsContList                   // pick container (if >1)
	podLogsStreaming                  // live log stream
)

type podLogLine string
type podLogDoneMsg struct{ err error }

type podLogsNsMsg struct {
	namespaces []string
	err        error
}

type podLogsPodMsg struct {
	pods []podLogEntry
	err  error
}

type podLogEntry struct {
	namespace  string
	name       string
	status     string
	containers []string
}

type podLogsUIModel struct {
	cfg        runtimeConfig
	sub        podLogsSubState
	width      int
	height     int
	spinFrame  int
	backToMenu bool

	namespaces []string
	nsCursor   int
	nsScroll   int

	pods      []podLogEntry
	podCursor int
	podScroll int

	containers []string
	contCursor int

	selectedNS   string
	selectedPod  string
	selectedCont string

	logLines   []string
	logScroll  int
	streamRead tea.Cmd

	err error
}

func newPodLogsUIModel(cfg runtimeConfig) podLogsUIModel {
	return podLogsUIModel{cfg: cfg, sub: podLogsNsLoading}
}

var activePodLogProc *exec.Cmd

func stopActivePodLog() {
	if activePodLogProc != nil && activePodLogProc.Process != nil {
		_ = activePodLogProc.Process.Kill()
		activePodLogProc = nil
	}
}

func (m podLogsUIModel) fetchNsCmd() tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		client, err := newKubernetesClient(cfg)
		if err != nil {
			return podLogsNsMsg{err: err}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		nsList, err := client.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
		if err != nil {
			return podLogsNsMsg{err: err}
		}
		var ns []string
		for _, n := range nsList.Items {
			ns = append(ns, n.Name)
		}
		return podLogsNsMsg{namespaces: ns}
	}
}

func (m podLogsUIModel) fetchPodsCmd(namespace string) tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		client, err := newKubernetesClient(cfg)
		if err != nil {
			return podLogsPodMsg{err: err}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		list, err := client.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{})
		if err != nil {
			return podLogsPodMsg{err: err}
		}
		var pods []podLogEntry
		for _, p := range list.Items {
			entry := podLogEntry{
				namespace: p.Namespace,
				name:      p.Name,
				status:    string(p.Status.Phase),
			}
			for _, c := range p.Spec.Containers {
				entry.containers = append(entry.containers, c.Name)
			}
			pods = append(pods, entry)
		}
		return podLogsPodMsg{pods: pods}
	}
}

func streamLogsCmd(cfg runtimeConfig, ns, pod, container string) tea.Cmd {
	stopActivePodLog()
	args := kubectlArgs(cfg, "logs", "-f", "--tail=300", "-n", ns, pod)
	if container != "" {
		args = append(args, "-c", container)
	}
	cmd := exec.Command("kubectl", args...)
	activePodLogProc = cmd

	pr, pw, err := os.Pipe()
	if err != nil {
		return func() tea.Msg { return podLogDoneMsg{err: err} }
	}
	cmd.Stdout = pw
	cmd.Stderr = pw
	if err := cmd.Start(); err != nil {
		_ = pw.Close()
		return func() tea.Msg { return podLogDoneMsg{err: err} }
	}
	go func() {
		_ = cmd.Wait()
		_ = pw.Close()
	}()

	scanner := bufio.NewScanner(pr)
	scanner.Buffer(make([]byte, 512*1024), 512*1024)

	var readFn tea.Cmd
	readFn = func() tea.Msg {
		if scanner.Scan() {
			return podLogLine(scanner.Text())
		}
		_ = pr.Close()
		return podLogDoneMsg{}
	}
	return readFn
}

func (m podLogsUIModel) update(msg tea.Msg) (podLogsUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case podLogsNsMsg:
		m.err = msg.err
		m.namespaces = msg.namespaces
		m.nsCursor = 0
		m.nsScroll = 0
		m.sub = podLogsNsList

	case podLogsPodMsg:
		m.err = msg.err
		m.pods = msg.pods
		m.podCursor = 0
		m.podScroll = 0
		m.sub = podLogsPodList

	case podLogLine:
		m.logLines = append(m.logLines, string(msg))
		const maxLines = 2000
		if len(m.logLines) > maxLines {
			m.logLines = m.logLines[len(m.logLines)-maxLines:]
		}
		// auto-scroll to bottom
		vis := m.logVisLines()
		if len(m.logLines) > vis {
			m.logScroll = len(m.logLines) - vis
		}
		return m, m.streamRead

	case podLogDoneMsg:
		m.streamRead = nil
		if msg.err != nil {
			m.logLines = append(m.logLines, "--- stream ended: "+msg.err.Error()+" ---")
		} else {
			m.logLines = append(m.logLines, "--- stream ended ---")
		}

	case tea.KeyMsg:
		switch m.sub {
		case podLogsNsList:
			return m.handleNsKey(msg)
		case podLogsPodList:
			return m.handlePodKey(msg)
		case podLogsContList:
			return m.handleContKey(msg)
		case podLogsStreaming:
			return m.handleStreamKey(msg)
		}
	}
	return m, nil
}

func (m podLogsUIModel) handleNsKey(msg tea.KeyMsg) (podLogsUIModel, tea.Cmd) {
	n := len(m.namespaces)
	vis := m.listVisLines()
	switch msg.String() {
	case "ctrl+c", "q", "esc", "backspace":
		m.backToMenu = true
	case "up", "k":
		if m.nsCursor > 0 {
			m.nsCursor--
			if m.nsCursor < m.nsScroll {
				m.nsScroll = m.nsCursor
			}
		}
	case "down", "j":
		if m.nsCursor < n-1 {
			m.nsCursor++
			if m.nsCursor >= m.nsScroll+vis {
				m.nsScroll = m.nsCursor - vis + 1
			}
		}
	case "enter", " ":
		if n > 0 {
			m.selectedNS = m.namespaces[m.nsCursor]
			m.sub = podLogsPodLoading
			return m, m.fetchPodsCmd(m.selectedNS)
		}
	}
	return m, nil
}

func (m podLogsUIModel) handlePodKey(msg tea.KeyMsg) (podLogsUIModel, tea.Cmd) {
	n := len(m.pods)
	vis := m.listVisLines()
	switch msg.String() {
	case "esc", "backspace":
		m.sub = podLogsNsList
	case "ctrl+c", "q":
		m.backToMenu = true
	case "up", "k":
		if m.podCursor > 0 {
			m.podCursor--
			if m.podCursor < m.podScroll {
				m.podScroll = m.podCursor
			}
		}
	case "down", "j":
		if m.podCursor < n-1 {
			m.podCursor++
			if m.podCursor >= m.podScroll+vis {
				m.podScroll = m.podCursor - vis + 1
			}
		}
	case "enter", " ":
		if n > 0 {
			p := m.pods[m.podCursor]
			m.selectedPod = p.name
			m.containers = p.containers
			m.contCursor = 0
			if len(p.containers) <= 1 {
				cont := ""
				if len(p.containers) == 1 {
					cont = p.containers[0]
				}
				m.selectedCont = cont
				m.logLines = nil
				m.logScroll = 0
				m.sub = podLogsStreaming
				m.streamRead = streamLogsCmd(m.cfg, m.selectedNS, m.selectedPod, cont)
				return m, m.streamRead
			}
			m.sub = podLogsContList
		}
	}
	return m, nil
}

func (m podLogsUIModel) handleContKey(msg tea.KeyMsg) (podLogsUIModel, tea.Cmd) {
	n := len(m.containers)
	switch msg.String() {
	case "esc", "backspace":
		m.sub = podLogsPodList
	case "ctrl+c", "q":
		m.backToMenu = true
	case "up", "k":
		if m.contCursor > 0 {
			m.contCursor--
		}
	case "down", "j":
		if m.contCursor < n-1 {
			m.contCursor++
		}
	case "enter", " ":
		if n > 0 {
			m.selectedCont = m.containers[m.contCursor]
			m.logLines = nil
			m.logScroll = 0
			m.sub = podLogsStreaming
			m.streamRead = streamLogsCmd(m.cfg, m.selectedNS, m.selectedPod, m.selectedCont)
			return m, m.streamRead
		}
	}
	return m, nil
}

func (m podLogsUIModel) handleStreamKey(msg tea.KeyMsg) (podLogsUIModel, tea.Cmd) {
	vis := m.logVisLines()
	maxScroll := len(m.logLines) - vis
	if maxScroll < 0 {
		maxScroll = 0
	}
	switch msg.String() {
	case "esc", "backspace":
		stopActivePodLog()
		m.streamRead = nil
		m.sub = podLogsPodList
	case "ctrl+c", "q":
		stopActivePodLog()
		m.backToMenu = true
	case "up", "k":
		if m.logScroll > 0 {
			m.logScroll--
		}
	case "down", "j":
		if m.logScroll < maxScroll {
			m.logScroll++
		}
	case "G", "end":
		m.logScroll = maxScroll
	case "g", "home":
		m.logScroll = 0
	case "pgup":
		m.logScroll -= vis
		if m.logScroll < 0 {
			m.logScroll = 0
		}
	case "pgdown":
		m.logScroll += vis
		if m.logScroll > maxScroll {
			m.logScroll = maxScroll
		}
	}
	return m, nil
}

func (m podLogsUIModel) listVisLines() int {
	v := m.height - 9
	if v < 1 {
		v = 1
	}
	return v
}

func (m podLogsUIModel) logVisLines() int {
	v := m.height - 7
	if v < 1 {
		v = 1
	}
	return v
}

var (
	plTitleStyle  = lipgloss.NewStyle().Foreground(clrTitle).Bold(true)
	plDimStyle    = lipgloss.NewStyle().Foreground(clrDim)
	plMutedStyle  = lipgloss.NewStyle().Foreground(clrMuted)
	plAccentStyle = lipgloss.NewStyle().Foreground(clrAccent).Bold(true)
	plGreenStyle  = lipgloss.NewStyle().Foreground(clrGreen)
	plAmberStyle  = lipgloss.NewStyle().Foreground(clrAmber)
	plRedStyle    = lipgloss.NewStyle().Foreground(clrRed)
	plCursorStyle = lipgloss.NewStyle().Foreground(clrAccent).Bold(true)
	plSelStyle    = lipgloss.NewStyle().Foreground(tui.ColorSelect)
	plLogStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("#94a3b8"))
)

func (m podLogsUIModel) view() string {
	w := m.width
	if w < 80 {
		w = 80
	}

	// breadcrumb
	crumb := "Namespaces"
	if m.selectedNS != "" {
		crumb += " › " + m.selectedNS
	}
	if m.selectedPod != "" {
		crumb += " › " + m.selectedPod
	}
	if m.selectedCont != "" {
		crumb += " › " + m.selectedCont
	}

	title := plTitleStyle.Render("  📜  Pod Logs") + "  " + plDimStyle.Render(crumb)
	border := plDimStyle.Render("  " + strings.Repeat("─", w-4))

	var lines []string
	lines = append(lines, "", title, border, "")

	switch m.sub {
	case podLogsNsLoading, podLogsPodLoading:
		lines = append(lines, m.viewLoading()...)
	case podLogsNsList:
		lines = append(lines, m.viewNsList()...)
	case podLogsPodList:
		lines = append(lines, m.viewPodList()...)
	case podLogsContList:
		lines = append(lines, m.viewContList()...)
	case podLogsStreaming:
		lines = append(lines, m.viewStreaming(w, border)...)
		return strings.Join(lines, "\n")
	}

	hint := ""
	switch m.sub {
	case podLogsNsList:
		hint = "↑↓ / j k  navigate    enter select    esc back"
	case podLogsPodList:
		hint = "↑↓ / j k  navigate    enter select    esc namespace"
	case podLogsContList:
		hint = "↑↓ / j k  navigate    enter select    esc pod"
	}

	for len(lines) < m.height-3 {
		lines = append(lines, "")
	}
	lines = append(lines, border, "  "+plDimStyle.Render(hint))
	return strings.Join(lines, "\n")
}

func (m podLogsUIModel) viewLoading() []string {
	label := "Loading namespaces…"
	if m.sub == podLogsPodLoading {
		label = "Loading pods in " + m.selectedNS + "…"
	}
	spin := plAccentStyle.Render(spinnerFrames[m.spinFrame%len(spinnerFrames)])
	return []string{"  " + spin + "  " + plMutedStyle.Render(label)}
}

func (m podLogsUIModel) viewNsList() []string {
	if m.err != nil {
		return []string{"  " + plRedStyle.Render("Error: "+m.err.Error())}
	}
	lines := []string{"  " + plDimStyle.Render("Select namespace:"), ""}
	vis := m.listVisLines()
	start := m.nsScroll
	end := start + vis
	if end > len(m.namespaces) {
		end = len(m.namespaces)
	}
	for i := start; i < end; i++ {
		cursor, st := "   ", plMutedStyle
		if i == m.nsCursor {
			cursor = plCursorStyle.Render("▶  ")
			st = plSelStyle
		}
		lines = append(lines, "  "+cursor+st.Render(m.namespaces[i]))
	}
	return lines
}

func (m podLogsUIModel) viewPodList() []string {
	if m.err != nil {
		return []string{"  " + plRedStyle.Render("Error: "+m.err.Error())}
	}
	if len(m.pods) == 0 {
		return []string{"  " + plMutedStyle.Render("No pods in this namespace.")}
	}
	lines := []string{"  " + plDimStyle.Render("Select pod:"), ""}
	vis := m.listVisLines()
	start := m.podScroll
	end := start + vis
	if end > len(m.pods) {
		end = len(m.pods)
	}
	for i := start; i < end; i++ {
		p := m.pods[i]
		cursor, st := "   ", plMutedStyle
		if i == m.podCursor {
			cursor = plCursorStyle.Render("▶  ")
			st = plSelStyle
		}
		statusStyle := plGreenStyle
		switch p.status {
		case "Pending":
			statusStyle = plAmberStyle
		case "Failed", "Unknown":
			statusStyle = plRedStyle
		}
		statusDot := statusStyle.Render("●")
		lines = append(lines, "  "+cursor+statusDot+" "+st.Render(fmt.Sprintf("%-36s", strTrunc(p.name, 36)))+
			plDimStyle.Render(" ["+strings.Join(p.containers, ", ")+"]"))
	}
	return lines
}

func (m podLogsUIModel) viewContList() []string {
	lines := make([]string, 0, 2+len(m.containers))
	lines = append(lines, "  "+plDimStyle.Render("Select container:"), "")
	for i, c := range m.containers {
		cursor, st := "   ", plMutedStyle
		if i == m.contCursor {
			cursor = plCursorStyle.Render("▶  ")
			st = plSelStyle
		}
		lines = append(lines, "  "+cursor+st.Render(c))
	}
	return lines
}

func (m podLogsUIModel) viewStreaming(w int, border string) []string {
	var lines []string
	vis := m.logVisLines()
	start := m.logScroll
	end := start + vis
	if end > len(m.logLines) {
		end = len(m.logLines)
	}
	for _, l := range m.logLines[start:end] {
		rendered := colorizePodLogLine(l)
		if len(l) > w-4 {
			l = l[:w-4]
			rendered = colorizePodLogLine(l)
		}
		lines = append(lines, "  "+rendered)
	}
	for len(lines) < m.height-4 {
		lines = append(lines, "")
	}
	scroll := ""
	if len(m.logLines) > vis {
		scroll = plDimStyle.Render(fmt.Sprintf("  [line %d/%d]", m.logScroll+vis, len(m.logLines)))
	}
	streaming := ""
	if m.streamRead != nil {
		streaming = plAccentStyle.Render(spinnerFrames[m.spinFrame%len(spinnerFrames)]) + " "
	}
	lines = append(lines, border, "  "+streaming+plDimStyle.Render("↑↓ / pgup / pgdn  scroll    G end    g top    esc back")+scroll)
	return lines
}

func colorizePodLogLine(l string) string {
	ll := strings.ToLower(l)
	switch {
	case strings.Contains(ll, "error") || strings.Contains(ll, "fatal") || strings.Contains(ll, "panic"):
		return lipgloss.NewStyle().Foreground(clrRed).Render(l)
	case strings.Contains(ll, "warn"):
		return lipgloss.NewStyle().Foreground(clrAmber).Render(l)
	case strings.Contains(ll, "info"):
		return plMutedStyle.Render(l)
	case strings.HasPrefix(ll, "---"):
		return plDimStyle.Render(l)
	default:
		return plLogStyle.Render(l)
	}
}
