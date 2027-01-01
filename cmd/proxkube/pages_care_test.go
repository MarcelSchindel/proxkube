package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/MarcelSchindel/proxkube/internal/advisor"
	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/mcpserver"
)

func startTUI(t *testing.T) (*tuiRun, string) {
	t.Helper()
	cfg, path := demoCluster(t)
	r := newTUI(t, cfg, path, true, 112, 31)
	r.settle()
	return r, path
}

func TestFlowProblems(t *testing.T) {
	r, _ := startTUI(t)
	r.want("The image of") // on the first page
	r.openPage("problems")
	r.want("cannot be loaded", "the registry does not answer", "→")
	r.press("enter")
	r.want("Start it again", "Show all details", "Go to the add-ons")
	r.press("esc")
}

// Every kind of help leads somewhere.
func TestIssueActions(t *testing.T) {
	kinds := []string{advisor.Logs, advisor.LogsPrev, advisor.Describe, advisor.Restart, advisor.Nodes, advisor.Addons, advisor.Config, advisor.Unseal, advisor.Disks}
	for i, a := range issueActions(advisor.Issue{Help: kinds}) {
		if a.label == "" || a.do == nil || a.do() == nil {
			t.Errorf("%s does nothing", kinds[i])
		}
	}
	for _, page := range []string{"nodes", "addons", "config", "vault", "load"} {
		if _, ok := entryFor(page); !ok {
			t.Errorf("no page %s", page)
		}
	}
}

func TestFlowHistory(t *testing.T) {
	r, path := startTUI(t)
	if err := core.SetConfigValues(path, map[string]string{"GRAFANA_ADMIN_PASSWORD": "very-secret-1"}); err != nil {
		t.Fatal(err)
	}
	r.s.reloadConfig(path)
	r.do(openJob(jobSpec{title: "Say it", fn: func(say func(string)) error { say("the password is very-secret-1 !"); return nil }}))
	r.settle()
	r.press("esc")
	r.do(openJob(jobSpec{title: "Private one", private: true, fn: func(say func(string)) error { say("fresh-token"); return os.ErrClosed }}))
	r.settle()
	r.press("esc")
	r.openPage("history")
	r.want("Say it", "Private one", "failed", "done")
	r.press("down", "enter")
	r.settle()
	r.want("the password is •••• !")
	files, _ := filepath.Glob(filepath.Join(historyDir(), "*.log"))
	for _, f := range files {
		if b, _ := os.ReadFile(f); strings.Contains(string(b), "very-secret") || strings.Contains(string(b), "fresh-token") {
			t.Error("a password was written down")
		}
		if st, _ := os.Stat(f); st.Mode().Perm() != 0o600 {
			t.Error("others can read it")
		}
	}
}

func TestFlowVersions(t *testing.T) {
	r, path := startTUI(t)
	if err := core.SetConfigValues(path, map[string]string{"WORKER_COUNT": "5"}); err != nil {
		t.Fatal(err)
	}
	r.s.reloadConfig(path)
	r.openPage("versions")
	r.want("WORKER_COUNT")
	r.press("enter", "enter")
	r.settle()
	r.want("Then", "Now", "3", "5")
	r.press("esc")
	r.settle()
	r.press("enter", "down", "enter")
	r.settle()
	r.press("enter")
	r.settle()
	r.want("✓  Done")
	if r.s.cfg.WorkerCount != 3 {
		t.Error("not restored:", r.s.cfg.WorkerCount)
	}
}

func TestFlowTransfer(t *testing.T) {
	r, path := startTUI(t)
	fill := func(values ...string) {
		for _, v := range values {
			r.typed(v)
			r.press("enter")
		}
		r.press("enter")
		r.settle()
	}
	r.openPage("transfer")
	r.press("e")
	r.settle()
	r.fits("export")
	fill("", "long enough", "long enouhg")
	if !strings.Contains(r.s.toast.text, "not the same") {
		t.Error("two different passwords:", r.s.toast.text)
	}
	r.press("esc")
	r.settle()
	r.press("e")
	r.settle()
	fill("", "long enough", "long enough")
	r.want("✓  Done", "1 cluster in proxkube.pkbackup")

	// another computer, where nothing is configured
	t.Setenv("HOME", t.TempDir())
	n := newTUI(t, runtimeConfig{}, "", false, 112, 31)
	n.openPage("transfer")
	n.press("i")
	n.settle()
	r = n
	fill("proxkube.pkbackup", "wrong password")
	if !strings.Contains(r.s.toast.text, "wrong password") {
		t.Error(r.s.toast.text)
	}
	r.press("esc")
	r.settle()
	r.press("i")
	r.settle()
	fill("proxkube.pkbackup", "long enough")
	r.want("✓  Done")
	if r.s.cfg.ClusterName != "homelab" || r.s.cfgPath == path {
		t.Error("the configuration is not used:", r.s.cfgPath)
	}
}

func TestFlowFits(t *testing.T) {
	r, _ := startTUI(t)
	r.openPage("fits")
	r.want("are free in the cluster")
	r.press("enter")
	r.settle()
	r.want("●", "are left then")
	for range 40 {
		r.press("down", "enter")
		r.settle()
	}
	rows := []fitRow{{name: "a", label: "A", mib: 4000, on: true}}
	for free, want := range map[int64]string{2000: "is too much", 4800: "just fits", 9000: "✓"} {
		if d := fitsPage(rows, free); !strings.Contains(d.notice, want) {
			t.Errorf("%d free: %s", free, d.notice)
		}
	}
}

func TestFlowPicture(t *testing.T) {
	r, _ := startTUI(t)
	r.openPage("diagram")
	r.press("s")
	r.settle()
	r.press("enter", "enter")
	r.settle()
	r.want("✓  Done")
	b, err := os.ReadFile("homelab.svg")
	if err != nil || !strings.HasPrefix(string(b), "<svg ") || !strings.HasSuffix(string(b), "</svg>\n") || strings.Contains(string(b), "\x1b") {
		t.Errorf("%v %.200s", err, b)
	}
	if dir := os.Getenv("TUI_OUT"); dir != "" {
		_ = os.WriteFile(filepath.Join(dir, "picture.svg"), b, 0o600)
	}
}

// ── maintenance ───────────────────────────────────────────────────────────────

func TestMaintenanceSteps(t *testing.T) {
	names := func(s []maintenanceStep) (out []string) {
		for _, x := range s {
			out = append(out, strings.Join(x.args[:2], " "))
			if _, ok := cmdRegistry[x.args[0]]; !ok {
				t.Error("no command", x.args[0])
			}
		}
		return out
	}
	base := []string{"vm-snap create", "etcd-snap create", "etcd-snap verify"}
	if got := names(maintenanceSteps(time.Now(), []certStatusEntry{{Kind: "kubeadm", Days: 200}, {Kind: "tls", Days: 3}, {Kind: "kubeadm", Days: -1}}, []outdatedEntry{{Addon: "x"}}, []appUpdate{{App: "a"}})); !slices.Equal(got, base) {
		t.Error(got)
	}
	if got := names(maintenanceSteps(time.Now(), []certStatusEntry{{Kind: "kubeadm", Days: 9}, {Kind: "kubeadm", Days: 9}}, []outdatedEntry{{Addon: "x", Outdated: true}}, []appUpdate{{App: "a", New: true}})); !slices.Equal(got, append(base, "cert-rotate --yes", "addon upgrade", "app update")) {
		t.Error(got)
	}
}

func TestMaintenanceIsPlannedWithCron(t *testing.T) {
	cfg, path := demoCluster(t)
	tab := func() string { b, _ := os.ReadFile("crontab"); return string(b) }
	if err := os.WriteFile("crontab", []byte("5 4 * * * /bin/mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", os.Getenv("PATH")+":/odd%dir")
	run := func(args ...string) {
		t.Helper()
		if err := runMaintenanceCLI(cfg, path, append([]string{"maintenance"}, args...)); err != nil {
			t.Fatal(err)
		}
	}
	run("on", "--day", "6", "--hour", "2", "--updates")
	run("on", "--day", "5", "--hour", "4", "--updates") // replaces the first
	p, err := readMaintenancePlan(cfg)
	if err != nil || !p.On || p.Day != 5 || p.Hour != 4 || !p.Updates {
		t.Fatalf("%+v %v", p, err)
	}
	if s := tab(); strings.Count(s, "\n") != 2 || !strings.HasPrefix(s, "5 4 * * * /bin/mine\n") || !strings.Contains(s, `/odd\%dir`) {
		t.Error(s)
	}
	run("off")
	if s := tab(); s != "5 4 * * * /bin/mine\n" {
		t.Error(s)
	}
	if runMaintenanceCLI(cfg, path, []string{"maintenance", "on", "--hour", "25"}) == nil {
		t.Error("25 o'clock was accepted")
	}
}

// What fails stops the maintenance, and the first page says so.
func TestMaintenanceStopsAndTells(t *testing.T) {
	t.Setenv("DEMO_FAIL", "1")
	cfg, path := demoCluster(t)
	if err := runMaintenanceCLI(cfg, path, []string{"maintenance"}); err == nil {
		t.Fatal("no error")
	}
	if l := lastMaintenance(cfg); l == nil || l.OK || l.Failed != "Test the backup" {
		t.Errorf("%+v", l)
	}
	r := newTUI(t, cfg, path, true, 112, 31)
	r.settle()
	r.want("The last maintenance failed")
}

// ── Claude ────────────────────────────────────────────────────────────────────

func askLikeClaude(t *testing.T, id string, args ...string) {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"id": id, "title": "x", "args": args, "created": time.Now().UTC()})
	if err := os.WriteFile(filepath.Join(claudeDesk().Dir, id+".request.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func claudeState(id string) string {
	b, _ := os.ReadFile(filepath.Join(claudeDesk().Dir, id+".status.json"))
	var s struct {
		State string `json:"state"`
	}
	_ = json.Unmarshal(b, &s)
	return s.State
}

func (r *tuiRun) lookForClaude() {
	r.s.frame = 10
	r.do(r.s.lookForClaude())
}

func TestFlowClaude(t *testing.T) {
	r, path := startTUI(t)
	r.openPage("claude")
	r.want("Claude may: nothing", "Choose first")
	r.press("w")
	r.settle()
	r.press("l", "l", "l")
	r.press("enter", "enter")
	r.settle()
	if r.s.claude != mcpserver.Confirm {
		t.Fatal("level", r.s.claude)
	}
	r.press("esc", "1")
	r.settle()

	// harmless: runs in the background
	askLikeClaude(t, "aaaaaaaaaaaa", "etcd-snap", "create")
	r.lookForClaude()
	r.settle()
	if r.s.active != 0 || claudeState("aaaaaaaaaaaa") != "done" {
		t.Error("active", r.s.active, claudeState("aaaaaaaaaaaa"))
	}
	if b, _ := os.ReadFile(filepath.Join(claudeDesk().Dir, "aaaaaaaaaaaa.log")); len(b) == 0 {
		t.Error("Claude does not get the output")
	}

	// dangerous: ⏎ alone is not enough
	askLikeClaude(t, "bbbbbbbbbbbb", "app", "remove", "jellyfin")
	r.lookForClaude()
	r.settle()
	r.want("Claude wants to run this", "proxkube app remove jellyfin", "Type allow to confirm")
	r.press("enter")
	if claudeState("bbbbbbbbbbbb") != "waiting" {
		t.Error("it did not wait:", claudeState("bbbbbbbbbbbb"))
	}
	r.press("esc")
	r.settle()
	if claudeState("bbbbbbbbbbbb") != "denied" {
		t.Error("esc:", claudeState("bbbbbbbbbbbb"))
	}
	askLikeClaude(t, "cccccccccccc", "app", "remove", "jellyfin")
	r.lookForClaude()
	r.settle()
	r.typed("allow")
	r.press("enter")
	r.settle()
	if claudeState("cccccccccccc") != "done" {
		t.Error("allowed:", claudeState("cccccccccccc"))
	}

	// never, whatever is allowed
	askLikeClaude(t, "dddddddddddd", "destroy", "--yes")
	r.lookForClaude()
	r.settle()
	if claudeState("dddddddddddd") != "denied" {
		t.Error("destroy:", claudeState("dddddddddddd"))
	}

	// another window works with another cluster
	if err := claudeDesk().Allow(mcpserver.State{Level: mcpserver.Confirm, Config: path + ".other"}); err != nil {
		t.Fatal(err)
	}
	askLikeClaude(t, "eeeeeeeeeeee", "etcd-snap", "create")
	r.lookForClaude()
	r.settle()
	if claudeState("eeeeeeeeeeee") != "" {
		t.Error("the request of another cluster was taken")
	}
}

// ── the rest ──────────────────────────────────────────────────────────────────

type answers func(*http.Request) (int, string)

// RoundTrip answers itself.
func (f answers) RoundTrip(r *http.Request) (*http.Response, error) {
	code, body := f(r)
	return &http.Response{StatusCode: code, Status: http.StatusText(code), Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r, ProtoMajor: 1, ProtoMinor: 1}, nil
}

func TestCloudflareZones(t *testing.T) {
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	for _, c := range []struct {
		code       int
		body, want string
	}{
		{200, `{"success":true,"result":[{"name":"b.net"},{"name":"a.net"}]}`, "a.net b.net"},
		{200, `{"success":true,"result":[]}`, "sees no domain"},
		{403, `{"success":false}`, "does not accept"},
		{500, `oops`, "answered with"},
	} {
		http.DefaultTransport = answers(func(r *http.Request) (int, string) {
			if r.Header.Get("Authorization") != "Bearer tok" {
				t.Error("no token")
			}
			return c.code, c.body
		})
		zones, err := cloudflareZones(t.Context(), "tok")
		got := strings.Join(zones, " ")
		if err != nil {
			got = err.Error()
		}
		if !strings.Contains(got, c.want) {
			t.Errorf("%d: %s", c.code, got)
		}
	}
}

func TestNodeCommand(t *testing.T) {
	if _, err := nodeCommand("drain", "--all"); err == nil {
		t.Error("a flag was taken as a name")
	}
	if a, err := nodeCommand("drain", "pi.home"); err != nil || !slices.Contains(a, "--ignore-daemonsets") {
		t.Error(a, err)
	}
	if _, err := nodeCommand("delete", "w1"); err == nil {
		t.Error("an unknown action was accepted")
	}
}

// Only problems that were not there before are worth a message.
func TestNewProblemsAreTold(t *testing.T) {
	m := overviewModel{cfgLoaded: true}
	got := func(titles ...string) []string {
		d := &overviewData{}
		for _, x := range titles {
			d.issues = append(d.issues, advisor.Issue{Title: x})
		}
		return m.got(overviewMsg{data: d})
	}
	if n := got("a"); n != nil {
		t.Error("told at the start:", n)
	}
	if n := got("a", "b"); !slices.Equal(n, []string{"b"}) {
		t.Error(n)
	}
	if n := got("a", "b"); n != nil {
		t.Error("told twice:", n)
	}
	if n := m.got(overviewMsg{data: &overviewData{kubeErr: os.ErrClosed}}); len(n) != 1 {
		t.Error("cluster gone:", n)
	}
}

// Quitting stops what the interface has started.
func TestQuitStopsTheCommand(t *testing.T) {
	r, _ := startTUI(t)
	r.s.push("x", func(cfg runtimeConfig, path string) (screen, tea.Cmd) {
		s, cmd := job(jobSpec{title: "Long", args: []string{"sleep"}})(cfg, path)
		return s, cmd
	}, 0)
	m := r.s.find1(r.s.active).scr.model().(jobUIModel)
	r.s.end()
	ended := make(chan struct{})
	go func() {
		for {
			if _, ok := m.proc.next().(jobEndMsg); ok {
				close(ended)
				return
			}
		}
	}()
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Error("the command still runs")
	}
}
