package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	installpkg "github.com/MarcelSchindel/proxkube/internal/install"
	"github.com/MarcelSchindel/proxkube/internal/ui"
)

// tui_job.go – runs one proxkube command and shows how it gets on. The command
// runs as its own process, like in the Windows app: what it prints is the same
// everywhere, and it can be stopped.

// jobSpec says what to run.
type jobSpec struct {
	title string
	args  []string
	more  [][]string                   // commands to run after that
	fn    func(say func(string)) error // instead of a command, for what has none
	snap  string                       // offers a snapshot of all VMs first, under this name
	env   []string
	stdin string
	// ask is shown before the start, with the word to type if there is one
	ask    string
	word   string
	danger bool
	reload bool   // the config was changed
	path   string // the config to use from now on, empty: the same
	done   string // what to do next, shown at the end
	// private: the output contains a password and is not kept
	private bool
	// watch hears every line, and with a state instead how it goes
	watch func(state, line string)
}

func (s jobSpec) tell(state, line string) {
	if s.watch != nil {
		s.watch(state, line)
	}
}

type jobState int

const (
	jobAsks jobState = iota
	jobRuns
	jobOK
	jobFailed
)

type jobLineMsg struct{ lines []string }

type jobEndMsg struct{ err error }

type jobUIModel struct {
	screenBase
	spec      jobSpec
	state     jobState
	typed     string
	lines     []string
	up        int // lines scrolled up from the end
	live      *liveView
	showLog   bool
	askStop   bool
	err       error
	started   time.Time
	took      time.Duration
	proc      *jobProcess
	queue     [][]string
	snap      bool
	cfg       runtimeConfig
	cfgPath   string
	exeForTry string // tests
}

// jobProcess collects the output, so that a fast program does not fill the
// interface with messages.
type jobProcess struct {
	cmd   *exec.Cmd
	mu    sync.Mutex
	lines []string
	ended bool
	err   error
	wake  chan struct{}
}

func job(spec jobSpec) openFunc {
	return func(cfg runtimeConfig, path string) (screen, tea.Cmd) {
		m := jobUIModel{spec: spec, cfg: cfg, cfgPath: path, live: newLiveView(cfg), snap: spec.snap != ""}
		if spec.ask != "" {
			return newScreen(m), nil
		}
		m, cmd := m.begin()
		return newScreen(m), cmd
	}
}

// openJob runs a job on top of the current page.
func openJob(spec jobSpec) tea.Cmd { return open("job", job(spec)) }

// begin runs the first command, with the snapshot before it.
func (m jobUIModel) begin() (jobUIModel, tea.Cmd) {
	m.started = time.Now()
	m.spec.tell("running", "")
	m.queue = append([][]string{m.spec.args}, m.spec.more...)
	if m.snap {
		name := "pre-" + m.spec.snap + "-" + time.Now().Format("060102-1504")
		m.queue = append([][]string{{"vm-snap", "create", name, "--keep-pre", "3"}}, m.queue...)
	}
	return m.start()
}

func (m jobUIModel) start() (jobUIModel, tea.Cmd) {
	args := m.queue[0]
	m.queue = m.queue[1:]
	m.state = jobRuns
	p := &jobProcess{wake: make(chan struct{}, 1)}
	m.proc = p
	if args == nil {
		go func() { p.end(m.spec.fn(p.say)) }()
		return m, p.next
	}
	exe := m.exeForTry
	if exe == "" {
		var err error
		if exe, err = os.Executable(); err != nil {
			m.state, m.err = jobFailed, err
			return m, nil
		}
	}
	if m.cfgPath != "" {
		args = append([]string{"--config", m.cfgPath}, args...)
	}
	cmd := exec.Command(exe, args...) //nolint:gosec // our own program with our own arguments
	cmd.Env = append(append(os.Environ(), "PROXKUBE_EVENTS=1", "PKGO_TUI=false"), m.spec.env...)
	cmd.Stdin = strings.NewReader(m.spec.stdin)
	r, w, err := os.Pipe()
	if err != nil {
		m.state, m.err = jobFailed, err
		return m, nil
	}
	cmd.Stdout, cmd.Stderr = w, w
	p.cmd = cmd
	if err := cmd.Start(); err != nil {
		w.Close()
		r.Close()
		m.state, m.err = jobFailed, err
		return m, nil
	}
	w.Close()
	go p.read(r)
	return m, p.next
}

func (p *jobProcess) read(r io.ReadCloser) {
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		p.say(sc.Text())
	}
	_, _ = io.Copy(io.Discard, r)
	r.Close()
	p.end(p.cmd.Wait())
}

func (p *jobProcess) say(line string) {
	p.mu.Lock()
	p.lines = append(p.lines, strings.Split(line, "\n")...)
	p.mu.Unlock()
	p.signal()
}

func (p *jobProcess) end(err error) {
	p.mu.Lock()
	p.ended, p.err = true, err
	p.mu.Unlock()
	p.signal()
}

func (p *jobProcess) signal() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// next waits for output and brings all there is.
func (p *jobProcess) next() tea.Msg {
	<-p.wake
	time.Sleep(50 * time.Millisecond)
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.lines) == 0 && p.ended {
		return jobEndMsg{err: p.err}
	}
	if p.ended {
		p.signal()
	}
	lines := p.lines
	p.lines = nil
	return jobLineMsg{lines: lines}
}

func (m jobUIModel) stop() {
	if m.state == jobAsks {
		m.spec.tell("denied", "")
	}
	if m.state == jobRuns && m.proc != nil && m.proc.cmd != nil && m.proc.cmd.Process != nil {
		if m.proc.cmd.Process.Signal(os.Interrupt) != nil {
			_ = m.proc.cmd.Process.Kill()
		}
	}
}

func (m jobUIModel) update(msg tea.Msg) (jobUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case jobLineMsg:
		for _, l := range msg.lines {
			m = m.line(l)
		}
		return m, m.proc.next
	case jobEndMsg:
		if msg.err == nil && len(m.queue) > 0 {
			return m.start()
		}
		m.took = time.Since(m.started)
		m.state, m.err = jobOK, msg.err
		if msg.err != nil {
			m.state = jobFailed
		}
		m.live.ended(msg.err == nil)
		m.spec.tell(map[bool]string{true: "done", false: "failed"}[msg.err == nil], "")
		if err := keepHistory(m.cfg, m); err != nil {
			m.lines = append(m.lines, "(not kept under “What was done”: "+err.Error()+")")
		}
		if msg.err == nil && m.spec.reload {
			path := firstNonEmpty(m.spec.path, m.cfgPath)
			return m, func() tea.Msg { return configMsg{path: path} }
		}
	case tea.KeyPressMsg:
		return m.key(msg)
	}
	return m, nil
}

func (m jobUIModel) line(l string) jobUIModel {
	if raw, ok := strings.CutPrefix(l, installpkg.EventPrefix); ok {
		m.live.event(raw)
		return m
	}
	l = strings.TrimRight(stripANSI(l), "\r ")
	m.lines = append(m.lines, l)
	m.spec.tell("", l)
	if len(m.lines) > 20000 {
		m.lines = m.lines[5000:]
	}
	if m.up > 0 {
		m.up++
	}
	m.live.line(l)
	return m
}

func (m jobUIModel) key(msg tea.KeyPressMsg) (jobUIModel, tea.Cmd) {
	k := msg.String()
	if m.state == jobAsks {
		switch {
		case k == "esc":
			m.backToMenu = true
		case k == "enter" && m.typed == m.spec.word:
			return m.begin()
		case k == "tab" && m.spec.snap != "":
			m.snap = !m.snap
		case k == "backspace" && m.typed != "":
			r := []rune(m.typed)
			m.typed = string(r[:len(r)-1])
		case m.spec.word != "" && msg.Text != "":
			m.typed += msg.Text
		}
		return m, nil
	}
	if m.askStop {
		m.askStop = false
		if k == "y" {
			m.stop()
		}
		return m, nil
	}
	switch k {
	case "x":
		m.askStop = m.state == jobRuns && m.proc.cmd != nil
	case "l":
		m.showLog = !m.showLog
	case "up", "k", "pgup", "home", "g", "down", "j", "pgdown", "end", "G":
		step := map[string]int{"up": 1, "k": 1, "pgup": m.height, "home": 1 << 20, "g": 1 << 20, "down": -1, "j": -1, "pgdown": -m.height, "end": -1 << 20, "G": -1 << 20}[k]
		m.up = min(max(m.up+step, 0), max(len(m.lines)-3, 0))
	case "c":
		return m, copyText("Output", strings.Join(m.lines, "\n"))
	case "enter", "esc", "q", "backspace":
		if m.state != jobRuns {
			m.backToMenu = true
		} else if k == "esc" {
			return m, toast("It is still running. Press 1-7 to go to another page, it continues")
		}
	}
	return m, nil
}

func (m jobUIModel) page() ui.Page {
	p := ui.Page{Title: m.spec.title}
	if m.state == jobAsks {
		return m.askPage(p)
	}
	took := m.took
	if m.state == jobRuns {
		took = time.Since(m.started)
		p.Busy, p.Progress = m.spec.title, m.live.progress()
	}
	p.Right = ui.C(ui.Dim, clock(took))
	graphic := m.live.active() && !m.showLog
	p.Keys = []ui.Key{keyScroll, {Key: "c", Does: "copy the output"}}
	if m.live.active() {
		does := "show the output"
		if m.showLog {
			does = "show the picture"
		}
		p.Keys = append(p.Keys, ui.Key{Key: "l", Does: does})
	}
	var head string
	switch m.state {
	case jobRuns:
		head = ui.Spin(m.spinFrame) + "  " + ui.C(ui.Text, m.live.now("Working …"))
		if m.proc != nil && m.proc.cmd != nil {
			p.Keys = append(p.Keys, ui.Key{Key: "x", Does: "stop"})
		}
		p.Keys = append(p.Keys, ui.Key{Key: "1-7", Does: "go on in the background"})
	case jobOK:
		head = ui.B(ui.Green, "✓  Done")
		if m.spec.done != "" {
			head += "  " + ui.C(ui.Dim, m.spec.done)
		}
		p.Keys = append(p.Keys, ui.Key{Key: "⏎", Does: "back"})
	case jobFailed:
		head = ui.B(ui.Red, "✗  "+m.failure())
		p.Keys = append(p.Keys, ui.Key{Key: "⏎", Does: "back"})
	}
	if graphic {
		p.Body = m.live.render(m.width, m.height, m.spinFrame, m.state, head, m.lines)
	} else {
		p.Body = head + "\n\n" + ui.Card(m.width, "Output", ui.Tail(m.lines, m.up, m.width-4, max(m.height-4, 3)))
	}
	if m.askStop {
		p.Dialog = ui.Danger(min(60, m.width), "Stop it?", "What is half done stays half done. Most things can be started again and go on where they stopped.",
			ui.Key{Key: "y", Does: "stop"}, ui.Key{Key: "any other key", Does: "go on"})
	}
	return p
}

// failure is the last error the program printed.
func (m jobUIModel) failure() string {
	for i := len(m.lines) - 1; i >= 0; i-- {
		if l, ok := strings.CutPrefix(m.lines[i], "proxkube: "); ok {
			return ui.Cut(l, m.width-4)
		}
	}
	var exit *exec.ExitError
	if m.err != nil && !errors.As(m.err, &exit) {
		return m.err.Error()
	}
	return "It did not work, see the output"
}

func (m jobUIModel) askPage(p ui.Page) ui.Page {
	w := min(72, m.width)
	p.Typing = m.spec.word != ""
	body := m.spec.ask
	start := ui.Key{Key: "⏎", Does: "start"}
	if m.spec.word != "" {
		body += "\n\n" + ui.C(ui.Dim, "Type "+m.spec.word+" to confirm") + "\n" + ui.Input(m.typed, len([]rune(m.typed)), min(40, w-8))
		if m.typed != m.spec.word {
			start = ui.Key{}
		}
	}
	keys := []ui.Key{start, {Key: "esc", Does: "cancel"}}
	if m.spec.snap != "" {
		mark := ui.C(ui.Dim, "○")
		if m.snap {
			mark = ui.C(ui.Green, "●")
		}
		body += "\n\n" + mark + " " + ui.C(ui.Text, "Take a snapshot of all VMs first")
		keys = append(keys, ui.Key{Key: "tab", Does: "snapshot yes/no"})
	}
	if start.Key == "" {
		keys = keys[1:]
	}
	if m.spec.danger {
		p.Dialog = ui.Danger(w, m.spec.title, body, keys...)
	} else {
		p.Dialog = ui.Dialog(w, m.spec.title, body, keys...)
	}
	return p
}

func clock(d time.Duration) string {
	d = d.Round(time.Second)
	if d >= time.Hour {
		return fmt.Sprintf("%d:%02d:%02d", int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60)
	}
	return fmt.Sprintf("%02d:%02d", int(d.Minutes()), int(d.Seconds())%60)
}

// ── live picture ──────────────────────────────────────────────────────────────

// liveView turns the events of a command into a picture: the servers with what
// is put onto them, the stages, the VMs, or the failures that are acted out.
type liveView struct {
	cluster string
	hosts   []string
	layers  map[string]string // server → what it gets
	step    installpkg.Event
	failed  string
	fin     bool
	ok      bool
	vms     []installpkg.Event
	tests   []haEvent
	last    string
}

func newLiveView(cfg runtimeConfig) *liveView {
	return &liveView{cluster: cfg.ClusterName, layers: map[string]string{}}
}

func (v *liveView) active() bool { return v.step.Total > 0 || len(v.vms) > 0 || len(v.tests) > 0 }

func (v *liveView) line(l string) {
	if t := strings.TrimSpace(l); t != "" {
		v.last = t
	}
}

func (v *liveView) event(raw string) {
	var head struct {
		T string `json:"t"`
	}
	if json.Unmarshal([]byte(raw), &head) != nil {
		return
	}
	if head.T == "hatest" {
		var e haEvent
		if json.Unmarshal([]byte(raw), &e) == nil {
			v.test(e)
		}
		return
	}
	var e installpkg.Event
	if json.Unmarshal([]byte(raw), &e) == nil {
		v.install(e)
	}
}

func (v *liveView) install(e installpkg.Event) {
	switch e.T {
	case "step":
		if e.State == "failed" {
			v.failed = e.Name
		}
		if e.State == "start" || e.State == "failed" {
			v.step = e
		}
	case "hosts":
		v.hosts = e.Nodes
	case "vm":
		v.vm(e)
	case "server":
		if e.Name != "" {
			v.layers[e.Name] = e.ID
		}
	}
}

func (v *liveView) vm(e installpkg.Event) {
	i := slices.IndexFunc(v.vms, func(o installpkg.Event) bool { return o.Name == e.Name })
	if i < 0 {
		if e.State != "removed" {
			v.vms = append(v.vms, e)
		}
		return
	}
	e.IP, e.Node = firstNonEmpty(e.IP, v.vms[i].IP), firstNonEmpty(e.Node, v.vms[i].Node)
	v.vms[i] = e
}

func (v *liveView) test(e haEvent) {
	for i := range v.tests {
		if v.tests[i].Idx == e.Idx {
			if e.Host == "" {
				e.Host = v.tests[i].Host
			}
			if len(e.VMs) == 0 {
				e.VMs = v.tests[i].VMs
			}
			v.tests[i] = e
			return
		}
	}
	v.tests = append(v.tests, e)
}

func (v *liveView) ended(ok bool) { v.fin, v.ok = true, ok }

func (v *liveView) now(or string) string {
	if v.step.Name != "" && !v.fin {
		return v.step.Name
	}
	for _, t := range v.tests {
		if t.State == "start" || t.State == "app" || t.State == "recover" || t.State == "apps" {
			return "Failure of " + t.Name
		}
	}
	return or
}

func (v *liveView) progress() float64 {
	switch {
	case v.fin && v.ok:
		return 1
	case v.step.Total > 0:
		return float64(v.step.Idx-1)/float64(v.step.Total) + .4/float64(v.step.Total)
	case len(v.tests) > 0:
		n := 0.0
		for _, t := range v.tests {
			switch t.State {
			case "ok", "failed", "skipped":
				n++
			case "recover", "apps":
				n += .6
			case "start", "app":
				n += .3
			}
		}
		return n / float64(len(v.tests))
	}
	return 0
}

// The stages of an installation and the engine's steps in them.
var stages = []struct {
	name string
	ids  []string
}{
	{"Prepare", []string{"reinstall_cleanup", "ensure_ssh_key", "host_network", "preflight_vmid", "template_exists"}},
	{"VMs", []string{"create_vms", "start_vms", "wait_ssh"}},
	{"Network", []string{"setup_lb"}},
	{"Kubernetes", []string{"install_k8s", "init_cp", "install_cni"}},
	{"Nodes", []string{"join_cps", "join_workers", "approve_csrs", "wait_nodes", "node_meta"}},
	{"Finish", []string{"kubeconfig", "kubeconfig_pve", "helm_pve", "inventory"}},
}

func (v *liveView) stage() int {
	if v.fin && v.ok {
		return len(stages)
	}
	for i, s := range stages {
		for _, id := range s.ids {
			if id == v.step.ID {
				return i
			}
		}
	}
	return 0
}

var vmProgress = map[string]float64{"cloning": .15, "migrating": .3, "created": .4, "started": .55, "reachable": .7, "prepared": .85}

func (v *liveView) servers() []ui.Server {
	names := v.hosts
	for _, vm := range v.vms {
		known := vm.Node == ""
		for _, n := range names {
			known = known || n == vm.Node
		}
		if !known {
			names = append(names, vm.Node)
		}
	}
	var out []ui.Server
	for _, n := range names {
		s := ui.Server{Name: n, On: true}
		for _, vm := range v.vms {
			if vm.Node == n {
				s.Apps = append(s.Apps, strings.TrimPrefix(vm.Name, v.cluster+"-"))
			}
		}
		s.Sub = plural(len(s.Apps), "VM")
		if l := v.layers[n]; l != "" {
			s.Layer = l
		}
		out = append(out, s)
	}
	return out
}

func (v *liveView) render(w, h, frame int, st jobState, head string, lines []string) string {
	if len(v.tests) > 0 {
		return v.renderTests(w, h, frame, head)
	}
	names := make([]string, len(stages))
	for i, s := range stages {
		names[i] = s.name
	}
	barColor := ui.Violet
	if st == jobFailed {
		barColor = ui.Red
	} else if st == jobOK {
		barColor = ui.Green
	}
	var out []string
	if srv := v.servers(); len(srv) > 0 && h >= 16 {
		out = append(out, ui.Rack(w, srv), "")
	}
	out = append(out, ui.Between(head, ui.B(ui.White, ui.Percent(v.progress())), w), ui.Bar(w, v.progress(), barColor), "",
		ui.Steps(w, names, v.stage(), st == jobFailed), "")
	left := h - countLines(out)
	if len(v.vms) > 0 && left >= 6 {
		cards := v.vmCards(w, st == jobOK)
		if n := strings.Count(cards, "\n") + 1; n <= left {
			out = append(out, cards)
			left -= n
		}
	}
	if left >= 5 || len(v.vms) == 0 || st == jobFailed {
		out = append(out, ui.Card(w, "Output", ui.Tail(lines, 0, w-4, max(left-2, 2))))
	}
	return strings.Join(out, "\n")
}

func countLines(blocks []string) int {
	n := 0
	for _, b := range blocks {
		n += strings.Count(b, "\n") + 1
	}
	return n
}

func (v *liveView) vmCards(w int, done bool) string {
	srv := v.servers()
	cols := min(max(len(srv), 1), max(w/24, 1))
	per := make([][]string, cols)
	widths := ui.Split(w, cols, 1)
	rows := 0
	for i, s := range srv {
		c := i % cols
		for _, vm := range v.vms {
			if vm.Node != s.Name {
				continue
			}
			p, state, col := vmProgress[vm.State], vm.State, ui.Violet
			if done {
				p, state, col = 1, "ready", ui.Green
			}
			in := widths[c] - 4
			per[c] = append(per[c], ui.Between(ui.C(ui.Text, strings.TrimPrefix(vm.Name, v.cluster+"-")), ui.C(ui.Soft, state), in), ui.Bar(in, p, col))
		}
		rows = max(rows, len(per[c]))
	}
	cards := make([]string, cols)
	for i := range cards {
		for len(per[i]) < rows {
			per[i] = append(per[i], "")
		}
		cards[i] = ui.Card(widths[i], "", strings.Join(per[i], "\n"))
	}
	return ui.Beside(1, cards...)
}

func (v *liveView) renderTests(w, h, frame int, head string) string {
	out := []string{ui.Between(head, ui.B(ui.White, ui.Percent(v.progress())), w), ui.Bar(w, v.progress(), ui.Violet), ""}
	var rows []string
	for _, t := range v.tests {
		what := map[string]string{"lb": "Load balancer ", "cp": "Control plane ", "worker": "Worker ", "host": "Server "}[t.ID] + t.Name
		mark, note := ui.Dot(ui.Off), ui.C(ui.Dim, strings.Join(t.VMs, ", "))
		switch t.State {
		case "start":
			mark, note = ui.Spin(frame), ui.C(ui.Red, "switched off, like in a power cut")
		case "app":
			mark, note = ui.Spin(frame), ui.C(ui.Amber, "Kubernetes moves the test app to another worker")
		case "recover":
			mark, note = ui.Spin(frame), ui.C(ui.Soft, "the VMs start again")
		case "apps":
			mark, note = ui.Spin(frame), ui.C(ui.Soft, "waiting for the apps and the copies of their data")
		case "ok":
			mark, note = ui.B(ui.Green, "✓"), ui.C(ui.Green, "survived")
			if t.Outage > 0 {
				note += ui.C(ui.Dim, fmt.Sprintf(" · control gone for %d s", t.Outage))
			}
			if t.Moved > 0 {
				note += ui.C(ui.Dim, fmt.Sprintf(" · app moved after %d s", t.Moved))
			}
		case "failed":
			mark, note = ui.B(ui.Red, "✗"), ui.C(ui.Red, t.Error)
		case "skipped":
			mark, note = ui.Dot(ui.Warn), ui.C(ui.Amber, "left out: "+t.Error)
		}
		rows = append(rows, mark+"  "+ui.Pad(ui.B(ui.White, what), 32)+"  "+note, "")
	}
	if len(rows) > h-5 { // no room for empty lines
		var dense []string
		for i, r := range rows {
			if i%2 == 0 {
				dense = append(dense, r)
			}
		}
		rows = dense
	} else if len(rows) > 0 {
		rows = rows[:len(rows)-1]
	}
	return strings.Join(append(out, ui.Card(w, "Failures", strings.Join(rows, "\n"))), "\n")
}
