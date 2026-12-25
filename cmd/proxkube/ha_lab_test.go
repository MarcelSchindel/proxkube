package main

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/MarcelSchindel/proxkube/internal/ha"
)

// A node that was switched off keeps the condition Ready for almost a minute;
// the drill must not take it for healthy and switch off the next one.
func TestFreshNodes(t *testing.T) {
	node := func(name string, ready corev1.ConditionStatus) corev1.Node {
		return corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: name}, Status: corev1.NodeStatus{Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: ready}}}}
	}
	now := time.Now().Add(-3 * time.Hour) // the clocks differ
	seen := map[string]time.Time{"a": now, "off": now.Add(-40 * time.Second), "late": now.Add(-9 * time.Second), "sick": now}
	nodes := []corev1.Node{node("a", corev1.ConditionTrue), node("off", corev1.ConditionTrue), node("late", corev1.ConditionTrue), node("sick", corev1.ConditionFalse), node("new", corev1.ConditionTrue)}
	if ready, total := freshNodes(nodes, seen); ready != 2 || total != 5 {
		t.Errorf("ready %d of %d, want 2 of 5", ready, total)
	}
}

func TestHASummary(t *testing.T) {
	good := ha.Result{Scenario: ha.Scenario{Name: "pve1"}, Moved: 70 * time.Second}
	bad := ha.Result{Scenario: ha.Scenario{Name: "pve2"}, Err: errors.New("gone")}
	skipped := ha.Result{Scenario: ha.Scenario{Name: "pve3", Skip: "would stop it"}}
	if err := haSummary([]ha.Result{good}); err != nil {
		t.Error(err)
	}
	if err := haSummary([]ha.Result{good, bad, skipped}); err == nil || !strings.Contains(err.Error(), "1 of 3") || !strings.Contains(err.Error(), "pve2, pve3") {
		t.Errorf("err = %v", err)
	}
	if l := resultLine(good); !strings.Contains(l, "moved within 1m10s") {
		t.Error(l)
	}
}

func TestHAEvent(t *testing.T) {
	s := ha.Scenario{ID: "host", Name: "pve1", Host: "pve1", Stop: []ha.Member{{Name: "cp-1"}, {Name: "worker-1"}}}
	b, err := json.Marshal(newHAEvent(3, 6, s, "failed", &ha.Result{Outage: 3400 * time.Millisecond, Err: errors.New("boom")}))
	if want := `{"t":"hatest","idx":4,"total":6,"id":"host","name":"pve1","host":"pve1","vms":["cp-1","worker-1"],"state":"failed","outage":3,"error":"boom"}`; err != nil || string(b) != want {
		t.Errorf("%s (%v)", b, err)
	}
}

func TestTestAppMayMove(t *testing.T) {
	d := testApp("app-1", "worker-1").Spec.Template.Spec
	if d.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution != nil || len(d.Tolerations) != 2 || *d.Tolerations[0].TolerationSeconds > 30 {
		t.Error("the test app could not move quickly to another worker")
	}
}
