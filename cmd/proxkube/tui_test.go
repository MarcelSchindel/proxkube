package main

import (
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// tuiRun drives the interface like a terminal does, without one.
type tuiRun struct {
	t    testing.TB
	s    *shell
	msgs chan tea.Msg
	busy int
	quit bool
}

func newTUI(t testing.TB, cfg runtimeConfig, path string, loaded bool, w, h int) *tuiRun {
	r := &tuiRun{t: t, s: newShell(cfg, path, loaded), msgs: make(chan tea.Msg, 1000)}
	r.s.Update(tea.WindowSizeMsg{Width: w, Height: h})
	r.do(r.s.over.load())
	return r
}

func (r *tuiRun) do(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	r.busy++
	go func() { r.msgs <- cmd() }()
}

func (r *tuiRun) handle(msg tea.Msg) {
	switch m := msg.(type) {
	case nil:
		return
	case tea.QuitMsg:
		r.quit = true
		return
	case tea.BatchMsg:
		for _, c := range m {
			r.do(c)
		}
		return
	}
	if v := reflect.ValueOf(msg); v.Kind() == reflect.Slice && v.Type().Name() == "sequenceMsg" {
		for i := range v.Len() {
			r.do(v.Index(i).Interface().(tea.Cmd))
		}
		return
	}
	_, cmd := r.s.Update(msg)
	r.do(cmd)
}

// settle waits until nothing is loading any more.
func (r *tuiRun) settle() {
	r.t.Helper()
	limit := time.After(40 * time.Second)
	for r.busy > 0 {
		select {
		case m := <-r.msgs:
			r.busy--
			r.handle(m)
		case <-limit:
			r.t.Fatalf("still loading: %s", r.text())
		}
	}
}

func (r *tuiRun) press(keys ...string) {
	for _, k := range keys {
		m := tea.KeyPressMsg{Text: k}
		switch k {
		case "enter":
			m = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "esc":
			m = tea.KeyPressMsg{Code: tea.KeyEscape}
		case "up":
			m = tea.KeyPressMsg{Code: tea.KeyUp}
		case "down":
			m = tea.KeyPressMsg{Code: tea.KeyDown}
		case "tab":
			m = tea.KeyPressMsg{Code: tea.KeyTab}
		case "ctrl+k":
			m = tea.KeyPressMsg{Code: 'k', Mod: tea.ModCtrl}
		case "backspace":
			m = tea.KeyPressMsg{Code: tea.KeyBackspace}
		default:
			m.Code = []rune(k)[0]
		}
		_, cmd := r.s.Update(m)
		r.do(cmd)
	}
}

func (r *tuiRun) typed(s string) {
	for _, c := range s {
		r.press(string(c))
	}
}

func (r *tuiRun) text() string { return stripANSI(r.s.View().Content) }

// fits checks that the picture fills the terminal exactly.
func (r *tuiRun) fits(where string) {
	r.t.Helper()
	lines := strings.Split(r.s.View().Content, "\n")
	if len(lines) != r.s.h {
		r.t.Errorf("%s at %dx%d: %d lines", where, r.s.w, r.s.h, len(lines))
	}
	for i, l := range lines {
		if w := lipgloss.Width(l); w != r.s.w {
			r.t.Errorf("%s at %dx%d: line %d is %d wide: %q", where, r.s.w, r.s.h, i, w, stripANSI(l))
			return
		}
	}
}

func (r *tuiRun) size(w, h int) { r.s.Update(tea.WindowSizeMsg{Width: w, Height: h}) }

var tuiSizes = [][2]int{{80, 24}, {112, 31}, {160, 50}, {60, 16}, {46, 34}, {40, 12}}

// save writes the picture for a look at it, when TUI_OUT names a folder.
func (r *tuiRun) save(name string) {
	if dir := os.Getenv("TUI_OUT"); dir != "" {
		if err := os.WriteFile(filepath.Join(dir, name+".ans"), []byte(r.s.View().Content), 0o600); err != nil {
			r.t.Fatal(err)
		}
	}
}

func TestEveryPage(t *testing.T) {
	cfg, path := demoCluster(t)
	r := newTUI(t, cfg, path, true, 112, 31)
	r.settle()
	check := func(name string) {
		t.Helper()
		for _, s := range tuiSizes {
			r.size(s[0], s[1])
			r.fits(name)
		}
		r.size(112, 31)
		r.save(name)
	}
	check("0-overview")
	for i := 1; i < 7; i++ {
		r.press(string(rune('1' + i)))
		check("0-section-" + string(rune('1'+i)))
	}
	for _, e := range catalog() {
		t.Run(e.action, func(t *testing.T) {
			r.t = t
			r.do(r.s.run(e))
			if p := r.s.find1(r.s.active); p != nil {
				r.fits(e.action + " while loading")
			}
			r.settle()
			if r.s.active == 0 {
				t.Fatalf("the page did not open: %s", r.s.toast.text)
			}
			check(e.action)
			if txt := r.text(); strings.Contains(txt, "That did not work") || strings.Contains(txt, "panic") || strings.Contains(txt, "%!") {
				t.Errorf("an error is shown:\n%s", txt)
			}
			r.press("down", "down", "up")
			r.settle()
			r.fits(e.action + " after moving")
			for range 6 {
				if r.s.active == 0 {
					break
				}
				r.press("esc")
				r.settle()
			}
			if r.s.active != 0 {
				t.Error("esc does not leave the page")
			}
		})
	}
}

func (r *tuiRun) want(parts ...string) {
	r.t.Helper()
	txt := r.text()
	for _, p := range parts {
		if !strings.Contains(txt, p) {
			r.t.Fatalf("%q is missing:\n%s", p, txt)
		}
	}
}

func (r *tuiRun) openPage(action string) {
	r.t.Helper()
	e, ok := entryFor(action)
	if !ok {
		r.t.Fatalf("no page %s", action)
	}
	r.do(r.s.run(e))
	r.settle()
}

func TestFlowInstall(t *testing.T) {
	cfg, path := demoCluster(t)
	r := newTUI(t, cfg, path, true, 112, 31)
	r.openPage("install")
	r.want("pve3:  cp-3, worker-3")
	r.press("enter")
	for _, s := range tuiSizes {
		r.size(s[0], s[1])
		r.fits("install at the start")
	}
	r.size(112, 31)
	r.settle()
	r.want("✓  Done", "100 %", "worker-3")
	for _, s := range tuiSizes {
		r.size(s[0], s[1])
		r.fits("install at the end")
	}
	r.size(112, 31)
	r.save("flow-install")
	r.press("l")
	r.want("[11/11]")
	r.press("esc")
	if r.s.active != 0 {
		t.Error("esc does not leave a finished job")
	}
}

func TestFlowFailureTest(t *testing.T) {
	cfg, path := demoCluster(t)
	r := newTUI(t, cfg, path, true, 112, 31)
	r.openPage("ha-test")
	r.want("Server pve2")
	r.press("enter")
	r.settle()
	r.press("enter")
	r.want("Type homelab to confirm") // nothing starts without the word
	r.typed("homelab")
	r.press("enter")
	r.settle()
	r.want("Control plane homelab-cp-2", "survived")
	r.save("flow-ha-test")
}

func TestFlowRemoveWorker(t *testing.T) {
	cfg, path := demoCluster(t)
	r := newTUI(t, cfg, path, true, 112, 31)
	r.openPage("nodes")
	r.press("G", "enter")
	r.want("Remove from the cluster", "Move all apps away")
	r.fits("menu of a node")
	r.save("flow-node-menu")
	r.press("G", "enter")
	r.settle()
	r.want("Type homelab-worker-3 to confirm", "Take a snapshot of all VMs first")
	r.save("flow-remove-ask")
	r.press("tab") // without the snapshot
	r.typed("homelab-worker-2")
	r.press("enter")
	r.want("to confirm") // the wrong name
	r.press("backspace")
	r.typed("3")
	r.press("enter")
	r.settle()
	r.want("✓  Done", "VM 212 deleted")
	r.press("enter")
	r.settle()
	r.want("homelab-worker-3") // back in the list
}

func TestFlowFailedJob(t *testing.T) {
	t.Setenv("DEMO_FAIL", "1")
	cfg, path := demoCluster(t)
	r := newTUI(t, cfg, path, true, 112, 31)
	r.openPage("maintenance")
	r.press("n")
	r.settle()
	r.press("enter")
	r.settle()
	r.want("✗  snapshot status: the file is damaged")
}

func TestFlowSearch(t *testing.T) {
	cfg, path := demoCluster(t)
	r := newTUI(t, cfg, path, true, 112, 31)
	r.settle()
	r.press("ctrl+k")
	r.typed("hetz")
	r.want("Servers and costs")
	r.fits("search")
	r.save("flow-search")
	r.press("esc", "ctrl+k")
	r.typed("raspberry")
	r.press("enter")
	r.settle()
	r.want("homelab-worker-3")
}

func TestFlowConfig(t *testing.T) {
	cfg, path := demoCluster(t)
	r := newTUI(t, cfg, path, true, 112, 31)
	r.openPage("config")
	r.press("/")
	r.typed("metallb")
	r.press("enter", "enter")
	r.settle()
	r.want("● on")
	r.press("down", "enter")
	r.typed("192.168.1.240-192.168.1.250")
	r.save("flow-config")
	r.press("enter")
	r.settle()
	got, err := loadRuntimeConfig(path)
	if err != nil || got.RawEnv["ADDON_METALLB"] != "true" || got.RawEnv["METALLB_IP_RANGE"] != "192.168.1.240-192.168.1.250" || got.ClusterName != "homelab" {
		t.Errorf("%v %v", err, got.RawEnv)
	}
}

func TestFlowFirstSetup(t *testing.T) {
	cfg, path := demoCluster(t)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	r := newTUI(t, runtimeConfig{}, "", false, 112, 31)
	r.want("Welcome", "There is no configuration yet")
	r.fits("welcome")
	r.save("flow-welcome")
	r.press("enter")
	r.settle()
	r.want("Your Proxmox server")
	r.typed("192.168.1.11")
	r.press("enter")
	r.want("Connect")
	// the terminal would be handed to ssh here
	r.do(open("connect", connectPage("192.168.1.11")))
	m := <-r.msgs
	r.busy--
	r.s.push(m.(openMsg).id, m.(openMsg).make, r.s.active)
	r.do(func() tea.Msg { return fromScreen{id: r.s.active, msg: keyDoneMsg{}} })
	r.settle()
	r.want("Size of the cluster", "local-lvm", "192.168.1.200")
	r.fits("sizes")
	r.save("flow-sizes")
	for range 6 {
		r.press("down")
	}
	r.press("enter")
	r.settle()
	r.want("✓  Done")
	got, err := loadRuntimeConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.ProxmoxHost != "192.168.1.11" || got.CPIPStart != "192.168.1.200" || got.ProxmoxTokenSecret != "demo-secret" || got.ClusterName != "homelab" {
		t.Errorf("%+v", got)
	}
	if strings.Contains(r.text(), "demo-secret") {
		t.Error("the secret is on the screen")
	}
	if r.s.cfg.ClusterName != "homelab" {
		t.Error("the new configuration is not used")
	}
	_ = cfg
}

func TestFlowQuitWhileRunning(t *testing.T) {
	cfg, path := demoCluster(t)
	r := newTUI(t, cfg, path, true, 112, 31)
	r.settle()
	done := make(chan struct{})
	r.do(openPageOf(jobSpec{title: "Long job", fn: func(func(string)) error { <-done; return nil }}))
	for r.s.active == 0 {
		r.busy--
		r.handle(<-r.msgs)
	}
	r.press("1")
	r.want("Long job") // in the bar at the top, while the overview is open
	r.press("q")
	r.want("Quit although something is running?")
	r.press("n")
	if r.quit {
		t.Error("it quit")
	}
	close(done)
	r.settle()
	r.press("q")
	r.settle()
	if !r.quit {
		t.Error("it does not quit")
	}
}

func openPageOf(s jobSpec) tea.Cmd { return openJob(s) }

// What “Needs attention” offers must exist.
func TestAttentionOpensPages(t *testing.T) {
	var all []attention
	for _, d := range []*overviewData{{nodes: 2, badPods: 1}, {kubeErr: os.ErrClosed, pveErr: os.ErrClosed}} {
		m := overviewModel{cfgLoaded: true, data: d}
		all = append(all, m.attention()...)
	}
	all = append(all, (&overviewModel{}).attention()...)
	all = append(all, attentionFrom([]hSection{{title: "Backup Posture", items: []hItem{{status: hWarn}}}, {title: "x", items: []hItem{{status: hFail}}}}, "health")...)
	for _, a := range all {
		if _, ok := entryFor(a.action); !ok {
			t.Errorf("%q opens %q, which does not exist", a.what, a.action)
		}
	}
}

func TestGitValuesAreChecked(t *testing.T) {
	f := filepath.Join(t.TempDir(), "x", "a.yaml")
	if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
		t.Fatal(err)
	}
	m := gitValuesUIModel{addon: "a", old: "a: 1\n", file: f}
	for text, want := range map[string]string{"a: 1\n": "Nothing was changed.", " \n": "empty", "a: [1\n": "not valid"} {
		if err := os.WriteFile(f, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		n, cmd := m.edited(nil)
		got := n.done
		if n.err != nil {
			got = n.err.Error()
		}
		if cmd != nil || !strings.Contains(got, want) {
			t.Errorf("%q: %q", text, got)
		}
	}
	m.stop()
	if _, err := os.Stat(f); err == nil {
		t.Error("the copy is still there")
	}
}

// A monkey presses any key anywhere, in windows of any size. Nothing may crash
// and every picture must fill the window.
func TestMonkey(t *testing.T) {
	cfg, path := demoCluster(t)
	keys := []string{"up", "down", "down", "enter", "enter", "enter", "esc", "tab", "backspace", "G", "g", "1", "2", "3", "4", "5", "6", "7", "?", "ctrl+k", "/", "a", "b", "c", "i", "j", "l", "n", "o", "p", "s", "t", "u", "v", "x", "y", "7", "ä"}
	seeds := 6
	if n, err := strconv.Atoi(os.Getenv("MONKEYS")); err == nil {
		seeds = n
	}
	for seed := range seeds {
		rnd := rand.New(rand.NewPCG(uint64(seed), 7)) //nolint:gosec // repeatable on purpose
		r := newTUI(t, cfg, path, true, 112, 31)
		r.settle()
		var walk []string
		for range 250 {
			k := keys[rnd.IntN(len(keys))]
			walk = append(walk, k)
			if rnd.IntN(12) == 0 {
				r.size(40+rnd.IntN(130), 12+rnd.IntN(45))
			}
			r.press(k)
			if rnd.IntN(3) > 0 {
				r.settle()
			}
			r.fits(strings.Join(walk[max(len(walk)-8, 0):], " "))
			if t.Failed() {
				t.Fatalf("seed %d, %s", seed, r.text())
			}
			if r.quit {
				break
			}
		}
		r.settle()
	}
}
