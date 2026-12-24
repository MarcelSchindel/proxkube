package install

import (
	"encoding/json"
	"io"
	"strings"
	"sync"

	"github.com/MarcelSchindel/proxkube/internal/cluster"
)

// EventPrefix starts every machine-readable event line. The Desktop app sets
// PROXKUBE_EVENTS=1, reads these lines for its live view and keeps them out of
// the log it shows; the human-readable lines stay exactly as they were.
const EventPrefix = "@@EV "

// Event is one machine-readable progress event. T says which fields matter:
//
//	step  Idx, Total, ID, Name, State (start|done|failed), MS, Error
//	hosts Nodes                         – Proxmox nodes the cluster uses
//	vm    Name, VMID, Node, Role, IP, State
//	      (cloning|migrating|created|started|reachable|prepared|removed)
//	vip   IP, Pair                      – Pair: keepalived pair is complete
//	done  State (ok|failed)
type Event struct {
	T     string   `json:"t"`
	Idx   int      `json:"idx,omitempty"`
	Total int      `json:"total,omitempty"`
	ID    string   `json:"id,omitempty"`
	Name  string   `json:"name,omitempty"`
	State string   `json:"state,omitempty"`
	MS    int64    `json:"ms,omitempty"`
	Error string   `json:"error,omitempty"`
	VMID  int      `json:"vmid,omitempty"`
	Node  string   `json:"node,omitempty"`
	Role  string   `json:"role,omitempty"`
	IP    string   `json:"ip,omitempty"`
	Nodes []string `json:"nodes,omitempty"`
	Pair  bool     `json:"pair,omitempty"`
}

// EventSink is implemented by reporters that forward events. Reporters
// without it (tests, LineReporter, the TUI) simply drop them.
type EventSink interface {
	Emit(Event)
}

// Emit sends ev to r when r accepts events.
func Emit(r Reporter, ev Event) {
	if s, ok := r.(EventSink); ok {
		s.Emit(ev)
	}
}

// EmitVM sends a vm event for the planned VM p.
func EmitVM(r Reporter, p VMPlan, state string) {
	Emit(r, Event{T: "vm", Name: p.Name, VMID: p.VMID, Node: p.Node, Role: string(p.Role), IP: p.IP, State: state})
}

// RoleFromName guesses the node role from the VM name for callers that only
// know the name (migration, removal).
func RoleFromName(name string) string {
	switch {
	case strings.Contains(name, "-lb"):
		return string(cluster.RoleLB)
	case strings.Contains(name, "-worker"):
		return string(cluster.RoleWorker)
	default:
		return string(cluster.RoleCP)
	}
}

// EventWriter writes events as single EventPrefix lines; safe for concurrent
// use (VMs are created in parallel).
type EventWriter struct {
	mu sync.Mutex
	w  io.Writer
}

// NewEventWriter returns an EventWriter on w.
func NewEventWriter(w io.Writer) *EventWriter { return &EventWriter{w: w} }

// Write emits ev as one line.
func (e *EventWriter) Write(ev Event) {
	b, err := json.Marshal(ev)
	if err != nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	_, _ = io.WriteString(e.w, EventPrefix+string(b)+"\n")
}
