package mcpserver

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// desk.go – the other side of the folder: the program the user sits at. The
// terminal interface uses this, proxkube Desktop has the same in McpBridge.cs.

// Desk takes the requests of Claude out of a folder.
type Desk struct{ Dir string }

// Request is something Claude wants to be done.
type Request struct {
	ID   string
	Args []string
	Need Level
}

const requestAge = 10 * time.Minute

// Needs is the level a command needs, ok is false if Claude never gets it.
func Needs(args []string) (need Level, ok bool) {
	if len(args) < 2 {
		return 0, false
	}
	for _, a := range args {
		if a == "--force" || !safeArg.MatchString(a) {
			return 0, false
		}
	}
	switch args[0] + " " + args[1] {
	case "etcd-snap create", "etcd-snap verify", "vm-snap create", "app install", "addon install", "addon upgrade", "scale add":
		return Change, true
	case "etcd-snap restore", "ha test", "cert-rotate --yes", "upgrade --to", "app remove", "scale remove":
		return Confirm, true
	}
	return 0, false
}

var safeArg = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,130}$`)

// State is what was allowed, all zero if nothing was ever set.
func (d Desk) State() (State, error) {
	var s State
	b, err := os.ReadFile(filepath.Join(d.Dir, "state.json"))
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(b, &s)
}

// Allow writes down what Claude may do from now on, and with which cluster.
func (d Desk) Allow(s State) error {
	if err := os.MkdirAll(d.Dir, 0o700); err != nil {
		return err
	}
	return d.write("state.json", s)
}

func (d Desk) write(name string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	file := filepath.Join(d.Dir, name) // never half a file for the reader
	if err := os.WriteFile(file+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(file+".tmp", file)
}

// Take returns the requests that are allowed now and removes them, so that
// nobody else takes them too. All others are answered with no.
func (d Desk) Take(level Level, now time.Time) []Request {
	files, _ := filepath.Glob(filepath.Join(d.Dir, "*.request.json"))
	var out []Request
	for _, f := range files {
		id, _, _ := strings.Cut(filepath.Base(f), ".")
		mine := f + ".taken"
		if !validID.MatchString(id) || os.Rename(f, mine) != nil {
			continue
		}
		b, err := os.ReadFile(mine)
		_ = os.Remove(mine)
		var r request
		if err != nil || json.Unmarshal(b, &r) != nil {
			d.Answer(id, "denied", "")
			continue
		}
		need, ok := Needs(r.Args)
		if !ok || need > level || now.Sub(r.Created) > requestAge {
			d.Answer(id, "denied", "")
			continue
		}
		out = append(out, Request{ID: id, Args: r.Args, Need: need})
	}
	return out
}

// Answer tells Claude how it goes: waiting, running, done, failed or denied.
func (d Desk) Answer(id, state, text string) {
	_ = d.write(id+".status.json", status{State: state, Text: text})
}

// Log adds a line of the output.
func (d Desk) Log(id, line string) {
	f, err := os.OpenFile(filepath.Join(d.Dir, id+".log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, _ = f.WriteString(line + "\n")
	_ = f.Close()
}

// Clean removes what is older than a week.
func (d Desk) Clean(now time.Time) {
	list, _ := os.ReadDir(d.Dir)
	for _, e := range list {
		id, _, _ := strings.Cut(e.Name(), ".")
		if info, err := e.Info(); err == nil && validID.MatchString(id) && now.Sub(info.ModTime()) > 7*24*time.Hour {
			_ = os.Remove(filepath.Join(d.Dir, e.Name()))
		}
	}
}
