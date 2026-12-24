package install

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"
)

// sinkReporter collects events next to the plain lines.
type sinkReporter struct {
	nopReporter
	mu     sync.Mutex
	events []Event
}

func (s *sinkReporter) Emit(ev Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, ev)
}

func TestEventWriterWritesOnePrefixedJSONLine(t *testing.T) {
	var buf bytes.Buffer
	w := NewEventWriter(&buf)
	w.Write(Event{T: "vm", Name: "k8s-cp-1", VMID: 200, Node: "pve2", Role: "cp", State: "cloning"})
	line := buf.String()
	if !strings.HasPrefix(line, EventPrefix) || strings.Count(line, "\n") != 1 {
		t.Fatalf("line = %q", line)
	}
	var ev Event
	if err := json.Unmarshal([]byte(strings.TrimPrefix(strings.TrimSpace(line), EventPrefix)), &ev); err != nil {
		t.Fatal(err)
	}
	if ev.Name != "k8s-cp-1" || ev.VMID != 200 || ev.Node != "pve2" || ev.State != "cloning" {
		t.Errorf("round trip = %+v", ev)
	}
	if strings.Contains(line, `"idx"`) || strings.Contains(line, `"pair"`) {
		t.Errorf("empty fields must be omitted: %s", line)
	}
}

func TestEmitIgnoresReportersWithoutSink(t *testing.T) {
	Emit(nopReporter{LineReporter(func(string) {})}, Event{T: "done"}) // must not panic
}

func TestCloneToNodeEmitsMigration(t *testing.T) {
	r := &sinkReporter{nopReporter: nopReporter{LineReporter(func(string) {})}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := CloneToNode(ctx, r, &cloneFake{}, haConfig(), 211, "k8s-worker-2", "pve3"); err != nil {
		t.Fatal(err)
	}
	if len(r.events) != 1 {
		t.Fatalf("events = %+v", r.events)
	}
	if ev := r.events[0]; ev.T != "vm" || ev.State != "migrating" || ev.Node != "pve3" || ev.VMID != 211 || ev.Role != "worker" {
		t.Errorf("event = %+v", ev)
	}
}

func TestRoleFromName(t *testing.T) {
	for name, want := range map[string]string{"homelab-ha-lb-2": "lb", "homelab-ha-worker-1": "worker", "homelab-ha-cp-3": "cp"} {
		if got := RoleFromName(name); got != want {
			t.Errorf("RoleFromName(%s) = %s, want %s", name, got, want)
		}
	}
}
