package upgrade

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// osLab is a cluster whose nodes get a new boot id with every restart.
type osLab struct {
	log    []string
	boots  map[string]int
	reboot map[string]bool
	fail   string
}

func (l *osLab) do(s string) error {
	l.log = append(l.log, s)
	if s == l.fail {
		return errors.New("broken")
	}
	return nil
}

func (l *osLab) update() error {
	l.boots = map[string]int{}
	return l.pipeline().updateOS()
}

func (l *osLab) pipeline() *pipeline {
	return &pipeline{onLine: func(string) {}, emit: func(Event) {}, actions: actions{
		nodes: func() ([]NodeInfo, error) {
			return []NodeInfo{{Name: "cp1", IP: "cp1", Role: "control-plane", Version: "v1"}, {Name: "w1", IP: "w1", Role: "worker", Version: "v1"}, {Name: "w2", IP: "w2", Role: "worker", Version: "v1"}}, nil
		},
		kubectl: func(args ...string) error { return l.do(args[0] + " " + args[1]) },
		run: func(ip, script string, _ time.Duration, line func(string)) error {
			switch script {
			case updateScript:
				if l.reboot[ip] {
					line("REBOOT")
				}
				return l.do("packages " + ip)
			case bootIDScript:
				line(strings.Repeat("x", l.boots[ip]+1))
				return nil
			case rebootScript:
				l.boots[ip]++
				return l.do("restart " + ip)
			}
			return l.do("control-plane " + ip)
		},
		ready:  func(name, _ string) error { return l.do("ready " + name) },
		copies: func() error { return l.do("copies") },
		pause:  func(time.Duration) {},
	}}
}

func TestOSUpdateOrder(t *testing.T) {
	l := &osLab{reboot: map[string]bool{"w1": true, "cp1": true}}
	if err := l.update(); err != nil {
		t.Fatal(err)
	}
	want := "copies, packages w1, drain w1, restart w1, ready w1, copies, uncordon w1, packages w2, packages cp1, drain cp1, restart cp1, control-plane cp1, ready cp1, copies, uncordon cp1"
	if got := strings.Join(l.log, ", "); got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
}

// A node that does not come back must stop everything: the next one would be
// the second that is missing.
func TestOSUpdateStops(t *testing.T) {
	for _, fail := range []string{"copies", "packages w1", "drain w1", "restart w1", "ready w1"} {
		l := &osLab{reboot: map[string]bool{"w1": true, "w2": true}, fail: fail}
		if err := l.update(); err == nil {
			t.Errorf("%s failed, but the update went on", fail)
		}
		log := strings.Join(l.log, ", ")
		if strings.Contains(log, "w2") || strings.Contains(log, "cp1") {
			t.Errorf("%s failed, still touched another node: %s", fail, log)
		}
		if strings.Contains(log, "drain w1") && !strings.Contains(log, "uncordon w1") {
			t.Errorf("%s failed and w1 stays closed: %s", fail, log)
		}
	}
	if out, err := exec.Command("bash", "-n", "-c", updateScript).CombinedOutput(); err != nil {
		t.Errorf("%v %s", err, out)
	}
}
