package upgrade

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// fakeCluster records what the pipeline does and applies it to its nodes.
type fakeCluster struct {
	nodes    []NodeInfo
	log      []string
	scripts  []string
	fail     string // log entry that fails
	cordoned map[string]bool
	events   []Event
}

func (f *fakeCluster) do(entry string) error {
	f.log = append(f.log, entry)
	if entry == f.fail {
		return errors.New("broken")
	}
	return nil
}

func (f *fakeCluster) run(t *testing.T, target string) error {
	t.Helper()
	f.cordoned = map[string]bool{}
	p := &pipeline{target: target, onLine: func(string) {}, emit: func(e Event) { f.events = append(f.events, e) }, actions: actions{
		nodes:  func() ([]NodeInfo, error) { return append([]NodeInfo(nil), f.nodes...), nil },
		pause:  func(time.Duration) {},
		copies: func() error { return nil },
		kubectl: func(args ...string) error {
			f.cordoned[args[1]] = args[0] == "drain"
			return f.do(args[0] + " " + args[1])
		},
		run: func(ip, script string, _ time.Duration, _ func(string)) error {
			f.scripts = append(f.scripts, script)
			what := "kubelet"
			switch {
			case strings.Contains(script, "upgrade apply "+target):
				what = "apply"
			case strings.Contains(script, "upgrade node"):
				what = "node"
			}
			return f.do(what + " " + ip)
		},
		ready: func(name, version string) error {
			for i := range f.nodes {
				if f.nodes[i].Name == name {
					f.nodes[i].Version = version
				}
			}
			return f.do("ready " + name)
		},
	}}
	return p.execute()
}

func haCluster(version string) *fakeCluster {
	return &fakeCluster{nodes: []NodeInfo{
		{Name: "w1", IP: "w1", Role: "worker", Version: version}, {Name: "cp1", IP: "cp1", Role: "control-plane", Version: version},
		{Name: "cp2", IP: "cp2", Role: "control-plane", Version: version}, {Name: "w2", IP: "w2", Role: "worker", Version: version},
	}}
}

func TestUpgradeOrderAndVersion(t *testing.T) {
	f := haCluster("v1.37.2")
	if err := f.run(t, "v1.38.0"); err != nil {
		t.Fatal(err)
	}
	want := "apply cp1, drain cp1, kubelet cp1, ready cp1, uncordon cp1, " +
		"node cp2, drain cp2, kubelet cp2, ready cp2, uncordon cp2, " +
		"node w1, drain w1, kubelet w1, ready w1, uncordon w1, " +
		"node w2, drain w2, kubelet w2, ready w2, uncordon w2"
	if got := strings.Join(f.log, ", "); got != want {
		t.Errorf("order:\n got %s\nwant %s", got, want)
	}
	for i, s := range f.scripts {
		// Every node gets the new version, not the one it already has.
		if !strings.Contains(s, "1.38.0-*") || strings.Contains(s, "1.37") {
			t.Errorf("script %d installs the wrong version:\n%s", i, s)
		}
		if out, err := exec.Command("bash", "-n", "-c", s).CombinedOutput(); err != nil {
			t.Errorf("script %d: %v %s", i, err, out)
		}
	}
	if !strings.Contains(f.scripts[0], "core:/stable:/v1.38/deb/") {
		t.Error("the package source still belongs to the old minor version")
	}
	if last := f.events[len(f.events)-1]; last.State != "done" || last.Name != "w2" || last.Idx != 4 || last.From != "v1.37.2" {
		t.Errorf("last event = %+v", last)
	}
}

func TestUpgradeFailureLeavesNoNodeClosed(t *testing.T) {
	for _, fail := range []string{"apply cp1", "drain cp1", "kubelet cp1", "node w1", "drain w1", "kubelet w1", "ready w1"} {
		f := haCluster("v1.38.0")
		f.fail = fail
		if err := f.run(t, "v1.38.2"); err == nil {
			t.Errorf("%s: no error", fail)
		}
		for n, closed := range f.cordoned {
			if closed {
				t.Errorf("%s: %s stays closed", fail, n)
			}
		}
		if strings.HasPrefix(fail, "apply") && len(f.log) != 1 {
			t.Errorf("a workload was moved although kubeadm failed: %v", f.log)
		}
		if last := f.events[len(f.events)-1]; last.State != "failed" || last.Error == "" {
			t.Errorf("%s: last event = %+v", fail, last)
		}
		// Started again, it finishes and does not repeat what is done.
		f.fail, f.log = "", nil
		if err := f.run(t, "v1.38.2"); err != nil {
			t.Errorf("%s: second run: %v", fail, err)
		}
		if strings.HasSuffix(fail, "w1") && strings.Contains(strings.Join(f.log, " "), "cp1") {
			t.Errorf("%s: cp1 was upgraded twice: %v", fail, f.log)
		}
	}
}

func TestUpgradeWithoutAnotherNode(t *testing.T) {
	single := &fakeCluster{nodes: []NodeInfo{{Name: "cp1", IP: "cp1", Role: "control-plane", Version: "v1.38.0"}}}
	if err := single.run(t, "v1.38.1"); err != nil || strings.Join(single.log, ", ") != "apply cp1, kubelet cp1, ready cp1" {
		t.Errorf("%v: %v", err, single.log)
	}
}

func TestCheckTarget(t *testing.T) {
	nodes := []NodeInfo{{Name: "a", Version: "v1.37.4"}, {Name: "b", Version: "v1.36.9"}}
	for target, ok := range map[string]bool{"v1.37.4": true, "v1.37.9": true, "v1.38.0": false, "v1.36.9": false, "1.37.4": false, "v1.37": false, "v1.37.4; reboot": false, "v2.0.0": false} {
		if err := CheckTarget(nodes, target); (err == nil) != ok {
			t.Errorf("%s: %v", target, err)
		}
	}
	if err := CheckTarget(nodes[:1], "v1.37.4"); !errors.Is(err, ErrUpToDate) {
		t.Errorf("same version: %v", err)
	}
}

func TestTargets(t *testing.T) {
	channels := map[string]string{"stable-1.37": "v1.37.4", "stable-1.38": "v1.38.0"}
	newest := func(c string) string { return channels[c] }
	for have, want := range map[string]string{"v1.37.2": "[v1.37.4 v1.38.0]", "v1.37.4": "[v1.38.0]", "v1.38.0": "[]", "v1.36.1": "[v1.37.4]"} {
		if got := fmt.Sprint(targets([]NodeInfo{{Version: have}}, newest)); got != want {
			t.Errorf("%s → %s, want %s", have, got, want)
		}
	}
}
