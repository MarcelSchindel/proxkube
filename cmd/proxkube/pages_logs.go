package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/MarcelSchindel/proxkube/internal/ui"
)

// pages_logs.go – the section Logs.

func programsIn(ns string) openFunc {
	return func(cfg runtimeConfig, path string) (screen, tea.Cmd) { return programs(ns)(cfg, path) }
}

var openPrograms = programs("")

// programs lists the pods, of one app or of all.
func programs(ns string) openFunc {
	title := "Programs"
	if ns != "" {
		title = "Programs of " + ns
	}
	return browse(title, "Looking at all pods …", func(cfg runtimeConfig, _ string) (browserData, error) {
		client, err := newKubernetesClient(cfg)
		if err != nil {
			return browserData{}, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		list, err := client.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{})
		if err != nil {
			return browserData{}, err
		}
		slices.SortFunc(list.Items, func(a, b corev1.Pod) int {
			if a.Namespace != b.Namespace {
				return strings.Compare(a.Namespace, b.Namespace)
			}
			return strings.Compare(a.Name, b.Name)
		})
		d := browserData{sub: plural(len(list.Items), "pod"), empty: "Nothing runs here.", columns: []ui.Column{{Title: "App"}, {Title: "Pod"}, {Title: "State"}, {Title: "Node", Drop: 1}}}
		for _, p := range list.Items {
			st := ui.Dot(ui.OK) + " " + ui.C(ui.Text, podReady(p))
			if podHasProblem(p) {
				st = ui.Dot(ui.Bad) + " " + ui.C(ui.Red, podReady(p))
			} else if p.Status.Phase == corev1.PodSucceeded {
				st = ui.Dot(ui.Off) + " " + ui.C(ui.Dim, "done")
			}
			pns, name := p.Namespace, p.Name
			d.rows = append(d.rows, browserRow{cells: []string{ui.AppTile(pns) + " " + ui.Raw(ui.White, pns), name, st, p.Spec.NodeName}, actions: []rowAction{{label: "follow", do: func() tea.Cmd { return open("log", followLog(pns, name)) }}}})
		}
		return d, nil
	})
}

var openEvents = report("What happened", "Asking Kubernetes …", func(cfg runtimeConfig, _ string) (reportData, error) {
	client, err := newKubernetesClient(cfg)
	if err != nil {
		return reportData{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	list, err := client.CoreV1().Events("").List(ctx, metav1.ListOptions{Limit: 1000})
	if err != nil {
		return reportData{}, err
	}
	when := func(e corev1.Event) time.Time {
		if !e.LastTimestamp.IsZero() {
			return e.LastTimestamp.Time
		}
		if !e.EventTime.IsZero() {
			return e.EventTime.Time
		}
		return e.CreationTimestamp.Time
	}
	slices.SortFunc(list.Items, func(a, b corev1.Event) int { return when(b).Compare(when(a)) })
	return reportData{sub: "Kubernetes keeps this for an hour", draw: func(w int) []string {
		if len(list.Items) == 0 {
			return []string{ui.C(ui.Dim, "Nothing in the last hour.")}
		}
		var out []string
		for _, e := range list.Items {
			st := ui.Info
			if e.Type == corev1.EventTypeWarning {
				st = ui.Warn
			}
			head := ui.C(ui.Dim, when(e).Local().Format("15:04:05")) + "  " + ui.Dot(st) + "  " + ui.Raw(ui.White, e.InvolvedObject.Namespace+"/"+e.InvolvedObject.Name) + "  " + ui.Raw(st.Color(), e.Reason)
			out = append(out, ui.Cut(head, w))
			for _, l := range ui.WrapRaw(e.Message, w-13) {
				out = append(out, strings.Repeat(" ", 13)+ui.Raw(ui.Dim, l))
			}
		}
		return out
	}}, nil
})

var openLastInstall = report("The last installation", "", func(runtimeConfig, string) (reportData, error) {
	b, err := os.ReadFile(installLogFile)
	if os.IsNotExist(err) {
		return reportData{draw: func(int) []string {
			return []string{ui.C(ui.Dim, "No installation was started from this computer since its last restart.")}
		}}, nil
	}
	return reportData{sub: installLogFile, plain: true, draw: func(w int) []string {
		var out []string
		for _, l := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
			for _, p := range ui.WrapRaw(stripANSI(l), w) {
				out = append(out, ui.LogLine(p))
			}
		}
		return out
	}}, err
})

// ── follow a log ──────────────────────────────────────────────────────────────

type logLinesMsg struct {
	lines []string
	end   bool
	err   error
}

type logUIModel struct {
	screenBase
	ns, pod string
	lines   []string
	up      int
	filter  string
	asking  bool
	ended   bool
	err     error
	proc    *jobProcess
}

// followLog shows what a program writes, as it writes it.
func followLog(ns, pod string) openFunc {
	return func(cfg runtimeConfig, _ string) (screen, tea.Cmd) {
		m := logUIModel{ns: ns, pod: pod}
		cmd := exec.Command("kubectl", kubectlArgs(cfg, "logs", "-f", "--tail=500", "--all-containers", "-n", ns, pod)...) //nolint:gosec // names from the cluster, no shell
		r, w, err := os.Pipe()
		if err != nil {
			m.err, m.ended = err, true
			return newScreen(m), nil
		}
		cmd.Stdout, cmd.Stderr = w, w
		if err := cmd.Start(); err != nil {
			w.Close()
			r.Close()
			m.err, m.ended = err, true
			return newScreen(m), nil
		}
		w.Close()
		m.proc = &jobProcess{cmd: cmd, wake: make(chan struct{}, 1)}
		go m.proc.read(r)
		return newScreen(m), m.next()
	}
}

func (m logUIModel) next() tea.Cmd {
	p := m.proc
	return func() tea.Msg {
		switch msg := p.next().(type) {
		case jobLineMsg:
			return logLinesMsg{lines: msg.lines}
		case jobEndMsg:
			return logLinesMsg{end: true, err: msg.err}
		}
		return nil
	}
}

func (m logUIModel) stop() {
	if m.proc != nil && m.proc.cmd.Process != nil {
		_ = m.proc.cmd.Process.Kill()
	}
}

func (m logUIModel) shown() []string {
	if m.filter == "" {
		return m.lines
	}
	var out []string
	for _, l := range m.lines {
		if strings.Contains(strings.ToLower(l), strings.ToLower(m.filter)) {
			out = append(out, l)
		}
	}
	return out
}

func (m logUIModel) update(msg tea.Msg) (logUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case logLinesMsg:
		if msg.end {
			m.ended = true
			return m, nil
		}
		for _, l := range msg.lines {
			m.lines = append(m.lines, stripANSI(l))
		}
		if m.up > 0 {
			m.up += len(msg.lines)
		}
		if len(m.lines) > 10000 {
			m.lines = m.lines[len(m.lines)-8000:]
		}
		return m, m.next()
	case tea.KeyPressMsg:
		return m.key(msg)
	}
	return m, nil
}

func (m logUIModel) key(msg tea.KeyPressMsg) (logUIModel, tea.Cmd) {
	k := msg.String()
	if m.asking {
		switch {
		case k == "enter":
			m.asking = false
		case k == "esc":
			m.asking, m.filter = false, ""
		case k == "backspace" && m.filter != "":
			r := []rune(m.filter)
			m.filter = string(r[:len(r)-1])
		case msg.Text != "":
			m.filter += msg.Text
		}
		m.up = 0
		return m, nil
	}
	switch k {
	case "/", "f":
		m.asking = true
	case "c":
		return m, copyText("Log", strings.Join(m.shown(), "\n"))
	case "up", "k", "down", "j", "pgup", "pgdown", "g", "home", "G", "end":
		step := map[string]int{"up": 1, "k": 1, "pgup": m.height, "home": 1 << 20, "g": 1 << 20, "down": -1, "j": -1, "pgdown": -m.height, "end": -1 << 20, "G": -1 << 20}[k]
		m.up = min(max(m.up+step, 0), max(len(m.shown())-3, 0))
	default:
		if isBack(k) {
			m.backToMenu = true
		}
	}
	return m, nil
}

func (m logUIModel) page() ui.Page {
	p := ui.Page{Title: m.pod, Sub: m.ns, Typing: m.asking, Keys: []ui.Key{keyScroll, {Key: "/", Does: "search"}, {Key: "c", Does: "copy"}, {Key: "G", Does: "newest"}, keyBack}}
	switch {
	case m.ended:
		p.Right = ui.C(ui.Dim, "ended")
	case m.up > 0:
		p.Right = ui.C(ui.Amber, "▲ not the newest")
	default:
		p.Right = ui.C(ui.Green, "● live")
	}
	if m.err != nil {
		p.Body = ui.Result(false, "The log cannot be read", m.err.Error(), m.width)
		return p
	}
	h := m.height
	top := ""
	if m.asking || m.filter != "" {
		h -= 2
		field := ui.Input(m.filter, len([]rune(m.filter)), min(40, m.width-10))
		if !m.asking {
			field = ui.Raw(ui.White, m.filter)
		}
		top = ui.C(ui.Dim, "Search  ") + field + "  " + ui.C(ui.Dim, fmt.Sprintf("%d of %d lines", len(m.shown()), len(m.lines))) + "\n\n"
	}
	if len(m.lines) == 0 {
		p.Body = ui.Loading(m.spinFrame, "Waiting for the first line …")
		if m.ended {
			p.Body = ui.C(ui.Dim, "It has not written anything.")
		}
		return p
	}
	p.Body = top + ui.Card(m.width, "", ui.Tail(m.shown(), m.up, m.width-4, max(h-2, 1)))
	return p
}
