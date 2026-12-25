package main

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/core"

	"github.com/MarcelSchindel/proxkube/internal/install"
	tea "github.com/charmbracelet/bubbletea"
	"golang.org/x/term"
)

// installer_ui_reporter.go — reporter interface + tee/plain/bubble impls.

// ── installReporter interface ─────────────────────────────────────────────────

type installReporter interface {
	Header(configPath string, debug, trace bool)
	StepStart(idx, total int, id, name string, timeout time.Duration)
	StepEvent(msg string)
	StepDone(name string, elapsed time.Duration)
	StepFailed(name string, elapsed time.Duration, err error)
	Done(statePath, kubeconfigPath string)
	Close()
}

var activeInstallReporter installReporter = &plainInstallReporter{}

func setInstallReporter(r installReporter) {
	if r == nil {
		activeInstallReporter = &plainInstallReporter{}
		return
	}
	activeInstallReporter = r
}

func installEventf(format string, args ...any) {
	activeInstallReporter.StepEvent(fmt.Sprintf(format, args...))
}

func newInstallReporter(steps []installStep) installReporter {
	var base installReporter
	if !term.IsTerminal(int(os.Stdout.Fd())) ||
		strings.EqualFold(strings.TrimSpace(os.Getenv("PKGO_TUI")), "false") {
		pr := &plainInstallReporter{steps: steps}
		if os.Getenv("PROXKUBE_EVENTS") == "1" {
			pr.events = install.NewEventWriter(os.Stdout)
		}
		base = pr
	} else {
		base = newBubbleInstallReporter(steps)
	}
	f, err := os.OpenFile(installLogFile, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return base // log file not writable — silently fall back to base reporter
	}
	fmt.Fprintf(f, "proxkube install log — %s\n%s\n", time.Now().Format(time.RFC3339), strings.Repeat("─", 60))
	return &teeInstallReporter{base: base, f: f}
}

// teeInstallReporter mirrors every reporter call to both the real reporter and
// a plain-text log file so the full output is always available at installLogFile.
type teeInstallReporter struct {
	base installReporter
	f    *os.File
}

func (t *teeInstallReporter) Header(configPath string, debug, trace bool) {
	t.base.Header(configPath, debug, trace)
	fmt.Fprintf(t.f, "[header] config=%s debug=%t trace=%t\n", configPath, debug, trace)
}
func (t *teeInstallReporter) StepStart(idx, total int, id, name string, timeout time.Duration) {
	t.base.StepStart(idx, total, id, name, timeout)
	fmt.Fprintf(t.f, "[step %d/%d] %s (timeout %s)\n", idx, total, name, timeout.Round(time.Second))
}
func (t *teeInstallReporter) StepEvent(msg string) {
	t.base.StepEvent(msg)
	fmt.Fprintln(t.f, msg)
}
func (t *teeInstallReporter) StepDone(name string, elapsed time.Duration) {
	t.base.StepDone(name, elapsed)
	fmt.Fprintf(t.f, "✓ %s (%s)\n", name, elapsed.Round(time.Millisecond))
}
func (t *teeInstallReporter) StepFailed(name string, elapsed time.Duration, err error) {
	t.base.StepFailed(name, elapsed, err)
	fmt.Fprintf(t.f, "✗ %s (%s): %v\n", name, elapsed.Round(time.Millisecond), err)
}
func (t *teeInstallReporter) Done(statePath, kubeconfigPath string) {
	t.base.Done(statePath, kubeconfigPath)
	fmt.Fprintf(t.f, "🎉 install complete. state: %s\n", statePath)
}

// Emit forwards machine-readable events to the base reporter only – the log
// file stays human-readable.
func (t *teeInstallReporter) Emit(ev install.Event) { install.Emit(t.base, ev) }

func (t *teeInstallReporter) Close() {
	t.base.Close()
	t.f.Close()
}

// ── plain reporter (non-TTY / CI) ─────────────────────────────────────────────

type plainInstallReporter struct {
	steps  []installStep
	events *install.EventWriter // nil unless PROXKUBE_EVENTS=1 (set by the Desktop app)
}

// Emit prints ev as an "@@EV {json}" line when events are enabled.
func (p *plainInstallReporter) Emit(ev install.Event) {
	if p.events != nil {
		p.events.Write(ev)
	}
}

func (p *plainInstallReporter) Header(configPath string, debug, trace bool) {
	fmt.Println("proxkube — Native Cluster Installer")
	fmt.Printf("  config: %s  debug: %t  trace: %t\n", configPath, debug, trace)
	for i, s := range p.steps {
		fmt.Printf("[plan %d/%d] %s\n", i+1, len(p.steps), s.Name)
	}
}
func (p *plainInstallReporter) StepStart(idx, total int, id, name string, timeout time.Duration) {
	fmt.Printf("[%d/%d] %s ...\n", idx, total, name)
}
func (p *plainInstallReporter) StepEvent(msg string) { fmt.Println(msg) }
func (p *plainInstallReporter) StepDone(name string, elapsed time.Duration) {
	fmt.Printf("  ✓ %s (%s)\n", name, elapsed.Round(time.Millisecond))
}
func (p *plainInstallReporter) StepFailed(name string, elapsed time.Duration, err error) {
	fmt.Printf("  ✗ %s (%s): %v\n", name, elapsed.Round(time.Millisecond), err)
}
func (p *plainInstallReporter) Done(statePath, kubeconfigPath string) {
	fmt.Printf("✓ installer complete. state: %s\n", statePath)
	if kubeconfigPath != "" {
		fmt.Printf("\n%s\n", core.KubeconfigCommand(runtime.GOOS, kubeconfigPath))
	}
}
func (p *plainInstallReporter) Close() {}

// ── bubble reporter ───────────────────────────────────────────────────────────

type bubbleInstallReporter struct {
	p    *tea.Program
	done chan struct{}
}

func newBubbleInstallReporter(steps []installStep) *bubbleInstallReporter {
	s := make([]tuiStepState, 0, len(steps))
	for _, st := range steps {
		s = append(s, tuiStepState{ID: st.ID, Name: st.Name, Status: "pending"})
	}
	w, h, _ := term.GetSize(int(os.Stdout.Fd()))
	if w < 80 {
		w = 80
	}
	if h < 24 {
		h = 24
	}
	m := installerModel{
		steps:  s,
		events: make([]string, 0, 200),
		width:  w,
		height: h,
	}
	p := tea.NewProgram(m, tea.WithAltScreen())
	r := &bubbleInstallReporter{p: p, done: make(chan struct{})}
	go func() {
		_, _ = p.Run()
		close(r.done)
	}()
	return r
}

func (r *bubbleInstallReporter) Header(configPath string, debug, trace bool) {
	r.p.Send(headerMsg{configPath: configPath, debug: debug, trace: trace})
}
func (r *bubbleInstallReporter) StepStart(idx, total int, id, name string, timeout time.Duration) {
	r.p.Send(stepStartMsg{idx: idx, total: total, id: id, name: name, timeout: timeout})
}
func (r *bubbleInstallReporter) StepEvent(msg string) { r.p.Send(stepEventMsg(msg)) }
func (r *bubbleInstallReporter) StepDone(name string, elapsed time.Duration) {
	r.p.Send(stepDoneMsg{name: name, elapsed: elapsed})
}
func (r *bubbleInstallReporter) StepFailed(name string, elapsed time.Duration, err error) {
	r.p.Send(stepFailedMsg{name: name, elapsed: elapsed, err: err})
}
func (r *bubbleInstallReporter) Done(statePath, kubeconfigPath string) {
	r.p.Send(doneMsg{statePath: statePath, kubeconfigPath: kubeconfigPath})
}
func (r *bubbleInstallReporter) Close() {
	// On success the celebration screen is shown; we wait for the user to
	// press any key (which sends tea.Quit from Update). On failure the user
	// sees the error state and presses q themselves.  Either way we just
	// block until the program exits naturally.
	<-r.done
}
