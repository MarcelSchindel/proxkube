package mcpserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Level is what the user has allowed in proxkube Desktop.
type Level int

// The levels build on each other.
const (
	Off     Level = iota
	Read          // look at the cluster
	Change        // install, back up, add workers
	Confirm       // dangerous actions too, each one confirmed in the app
)

// State is written by proxkube Desktop: what is allowed and how to run the engine.
type State struct {
	Level  Level             `json:"level"`
	Engine string            `json:"engine"`
	Config string            `json:"config"`
	Env    map[string]string `json:"env"`
}

// request asks proxkube Desktop to do something. The app decides: it checks the
// level itself, asks the user when needed and runs the command.
type request struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	Args    []string  `json:"args"`
	Created time.Time `json:"created"`
}

// status is the answer of the app, updated until the action has ended.
type status struct {
	State string `json:"state"` // waiting | running | done | failed | denied
	Text  string `json:"text,omitempty"`
}

func (s status) ended() bool { return s.State == "done" || s.State == "failed" || s.State == "denied" }

// control is the folder over which this process and the app talk.
type control struct {
	dir    string
	pickup time.Duration // how long the app may take to react
	wait   time.Duration // how long a call waits before it returns the job
}

func (c control) state() (State, error) {
	var s State
	b, err := os.ReadFile(filepath.Join(c.dir, "state.json"))
	if errors.Is(err, os.ErrNotExist) {
		return s, fmt.Errorf("access is not enabled. The user can do so in proxkube Desktop under Einstellungen → Claude (Settings → Claude in the English app), or in the terminal interface under Settings → Claude")
	}
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(b, &s)
}

func (c control) submit(ctx context.Context, title string, args []string) (string, error) {
	raw := make([]byte, 6)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	r := request{ID: hex.EncodeToString(raw), Title: title, Args: args, Created: time.Now().UTC()}
	b, err := json.Marshal(r)
	if err != nil {
		return "", err
	}
	// complete before the app sees it
	file := filepath.Join(c.dir, r.ID+".request.json")
	if err := os.WriteFile(file+".tmp", b, 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(file+".tmp", file); err != nil {
		return "", err
	}
	for deadline := time.Now().Add(c.pickup); ; {
		if _, err := c.status(r.ID); err == nil {
			return r.ID, nil
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			_ = os.Remove(file)
			return "", fmt.Errorf("proxkube does not answer. proxkube Desktop or the terminal interface has to be open with this cluster, in the background is enough. Nothing was changed")
		}
		time.Sleep(200 * time.Millisecond)
	}
}

var validID = regexp.MustCompile(`^[0-9a-f]{12}$`)

func (c control) status(id string) (status, error) {
	var s status
	if !validID.MatchString(id) {
		return s, fmt.Errorf("invalid job id %q", id)
	}
	b, err := os.ReadFile(filepath.Join(c.dir, id+".status.json"))
	if err != nil {
		return s, fmt.Errorf("unknown job %s", id)
	}
	return s, json.Unmarshal(b, &s)
}

// follow waits until the job has ended or the waiting time is over.
func (c control) follow(ctx context.Context, id string) (string, error) {
	var s status
	for deadline := time.Now().Add(c.wait); ; time.Sleep(300 * time.Millisecond) {
		now, err := c.status(id)
		if err == nil {
			s = now
		} else if s.State == "" {
			return "", err
		}
		if s.ended() || time.Now().After(deadline) || ctx.Err() != nil {
			break
		}
	}
	var b strings.Builder
	switch s.State {
	case "waiting":
		b.WriteString("The user has to confirm this in proxkube.")
	case "running":
		b.WriteString("Still running.")
	case "done":
		b.WriteString("Done.")
	case "denied":
		b.WriteString("Not done, the user or the settings do not allow it.")
	default:
		b.WriteString("Failed.")
	}
	if s.Text != "" {
		b.WriteString(" " + s.Text)
	}
	if !s.ended() {
		fmt.Fprintf(&b, " Call job_status with job_id %s to follow it.", id)
	}
	if log, err := os.ReadFile(filepath.Join(c.dir, id+".log")); err == nil && len(log) > 0 {
		b.WriteString("\n\n" + tail(string(log), 12000))
	}
	return b.String(), nil
}

func tail(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	s = s[len(s)-limit:]
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	return "… (beginning left out)\n" + s
}
