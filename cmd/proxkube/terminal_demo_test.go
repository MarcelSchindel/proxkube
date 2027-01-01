package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// terminal_demo_test.go – makes the terminal on the website: it uses the real
// interface with the demo cluster, keeps every picture it reaches, and which
// key leads to which one.
//
//	scripts/terminal-demo.sh

type demoRecorder struct {
	styles map[string]int
	lines  map[string]int
	out    struct {
		W      int              `json:"w"`
		H      int              `json:"h"`
		Styles [][3]string      `json:"styles"` // colour, background, "b" for bold
		Lines  [][]any          `json:"lines"`  // style, text, style, text …
		Frames [][]int          `json:"frames"` // numbers of lines
		Keys   []map[string]int `json:"keys"`   // key → frame, "~": by itself
	}
	seen map[string]int
}

var sgr = regexp.MustCompile(`\x1b\[([0-9;:]*)m`)

// line cuts a line with colours into styles and texts.
func (d *demoRecorder) line(s string) int {
	if n, ok := d.lines[s]; ok {
		return n
	}
	st := [3]string{}
	var runs []any
	add := func(text string) {
		if text == "" {
			return
		}
		key := strings.Join(st[:], ",")
		n, ok := d.styles[key]
		if !ok {
			n = len(d.out.Styles)
			d.styles[key] = n
			d.out.Styles = append(d.out.Styles, st)
		}
		if k := len(runs); k > 0 && runs[k-2] == n {
			runs[k-1] = runs[k-1].(string) + text
			return
		}
		runs = append(runs, n, text)
	}
	pos := 0
	for _, m := range sgr.FindAllStringSubmatchIndex(s, -1) {
		add(s[pos:m[0]])
		pos = m[1]
		p := regexp.MustCompile("[;:]").Split(s[m[2]:m[3]], -1)
		for i := 0; i < len(p); i++ {
			switch c := p[i]; {
			case c == "" || c == "0":
				st = [3]string{}
			case c == "1":
				st[2] = "b"
			case c == "22":
				st[2] = ""
			case c == "39":
				st[0] = ""
			case c == "49":
				st[1] = ""
			case (c == "38" || c == "48") && i+4 < len(p):
				hex := "#"
				for _, x := range p[i+2 : i+5] {
					n, _ := strconv.Atoi(x)
					hex += fmt.Sprintf("%02x", n)
				}
				st[map[string]int{"38": 0, "48": 1}[c]] = hex
				i += 4
			}
		}
	}
	add(s[pos:])
	d.lines[s] = len(d.out.Lines)
	d.out.Lines = append(d.out.Lines, runs)
	return d.lines[s]
}

// frame keeps a picture and says whether it is new.
func (d *demoRecorder) frame(content string) (int, bool) {
	if n, ok := d.seen[content]; ok {
		return n, false
	}
	n := len(d.out.Frames)
	d.seen[content] = n
	var f []int
	for _, l := range strings.Split(content, "\n") {
		f = append(f, d.line(l))
	}
	d.out.Frames = append(d.out.Frames, f)
	d.out.Keys = append(d.out.Keys, map[string]int{})
	return n, true
}

func (d *demoRecorder) link(from int, key string, to int) {
	if from != to {
		d.out.Keys[from][key] = to
	}
}

var footerKey = regexp.MustCompile(`(?:^|\s{3})([a-z])\s`)

// demoKeys are the keys worth trying in a picture.
func demoKeys(r *tuiRun) []string {
	txt := r.text()
	if r.s.find.open {
		return []string{"up", "down", "enter", "esc"}
	}
	if m := regexp.MustCompile(`Type (\S+) to confirm`).FindStringSubmatch(txt); m != nil {
		keys := []string{"esc"}
		if p := r.s.find1(r.s.active); p != nil {
			if h, ok := p.scr.(*holder[jobUIModel, *jobUIModel]); ok {
				if rest := strings.TrimPrefix(m[1], h.m.typed); rest != "" {
					return append(keys, "*"+rest[:1]) // any key types the right letter
				}
			}
		}
		return append(keys, "enter")
	}
	if p := r.s.find1(r.s.active); p != nil {
		if h, ok := p.scr.(*holder[configUIModel, *configUIModel]); ok {
			f, _ := h.m.current()
			switch {
			case h.m.editing:
				return []string{"esc"}
			case h.m.inGroup && f.Type == cfgBool:
				return []string{"up", "down", "esc"} // it would change the file
			}
			return []string{"up", "down", "enter", "esc"}
		}
	}
	lines := strings.Split(txt, "\n")
	keys := []string{"up", "down", "enter", "esc"}
	for _, m := range footerKey.FindAllStringSubmatch(strings.TrimLeft(lines[len(lines)-1], " "), -1) {
		if !slices.Contains([]string{"r", "q", "e", "c"}, m[1]) { // refresh, quit, editor, copy
			keys = append(keys, m[1])
		}
	}
	return keys
}

// clone copies the interface as it is now. The pages are values, so a copy
// goes its own way.
func clone(r *tuiRun) *tuiRun {
	s := *r.s
	s.hubAt, s.hubFrom = maps.Clone(s.hubAt), maps.Clone(s.hubFrom)
	s.pages = make([]*running, len(r.s.pages))
	for i, p := range r.s.pages {
		c := *p
		v := reflect.New(reflect.TypeOf(p.scr).Elem())
		v.Elem().Set(reflect.ValueOf(p.scr).Elem())
		c.scr = v.Interface().(screen)
		s.pages[i] = &c
	}
	return &tuiRun{t: r.t, s: &s, msgs: make(chan tea.Msg, 1000)}
}

// job plays a command that is running, picture by picture.
func (d *demoRecorder) job(r *tuiRun, from int, key string) bool {
	p := r.s.find1(r.s.active)
	if p == nil {
		return false
	}
	h, ok := p.scr.(*holder[jobUIModel, *jobUIModel])
	if !ok || h.m.state != jobAsks || h.m.typed != h.m.spec.word || h.m.spec.args == nil {
		return false
	}
	name := strings.Join(h.m.spec.args, " ")
	out := demoOutput(name)
	h.m.live = newLiveView(r.s.cfg) // not the one of the other copies
	h.m.state, h.m.proc = jobRuns, &jobProcess{wake: make(chan struct{}, 1)}
	sec := 0
	show := func() {
		h.m.started = time.Now().Add(-time.Duration(sec) * time.Second)
		h.m.took = time.Duration(sec) * time.Second
		r.s.frame++
		p.scr.base().spinFrame = r.s.frame
		n, _ := d.frame(r.s.View().Content)
		d.link(from, key, n)
		from, key = n, "~"
	}
	show()
	for _, l := range out {
		h.m = h.m.line(l)
		if strings.HasPrefix(l, "@@EV") && !strings.Contains(l, `"step"`) && !strings.Contains(l, `"hatest"`) && !strings.Contains(l, `"vm"`) {
			continue
		}
		sec += 7
		show()
	}
	h.m, _ = h.m.update(jobEndMsg{})
	show()
	return true
}

// calm waits for a page that has nothing to show yet. One that only looks
// again would show the same.
func (r *tuiRun) calm() {
	for r.busy > 0 {
		if r.s.active == 0 && r.s.over.data != nil {
			r.s.over.loading = false
			return
		}
		if p := r.s.find1(r.s.active); p != nil {
			if h, ok := p.scr.(*holder[browserUIModel, *browserUIModel]); ok && h.m.data.rows != nil {
				h.m.loading = false
				return
			}
			if h, ok := p.scr.(*holder[reportUIModel, *reportUIModel]); ok && h.m.data.draw != nil {
				h.m.loading = false
				return
			}
		}
		r.handle(<-r.msgs)
		r.busy--
	}
}

// explore follows every key from the overview on.
func (d *demoRecorder) explore(t *testing.T, cfg runtimeConfig, path string) {
	type state struct {
		id    int
		depth int
		r     *tuiRun
	}
	start := newTUI(t, cfg, path, true, d.out.W, d.out.H)
	start.settle()
	first, _ := d.frame(start.s.View().Content)
	todo := []state{{id: first, r: start}}
	for len(todo) > 0 && len(d.out.Frames) < 6000 {
		st := todo[0]
		todo = todo[1:]
		keys := demoKeys(st.r)
		if st.depth == 0 {
			keys = append(keys, "2", "3", "4", "5", "6", "7", "?", "ctrl+k")
		}
		for _, k := range keys {
			r := clone(st.r)
			if k == "enter" && d.job(r, st.id, k) {
				n, _ := d.frame(r.s.View().Content)
				d.link(n, "enter", first)
				d.link(n, "esc", first)
				continue
			}
			r.press(strings.TrimPrefix(k, "*"))
			r.calm()
			r.s.toast = toastMsg{}
			if r.quit {
				continue
			}
			n, fresh := d.frame(r.s.View().Content)
			if k[0] == '*' {
				k = "*"
			}
			d.link(st.id, k, n)
			if fresh {
				todo = append(todo, state{n, st.depth + 1, r})
			}
		}
	}
}

func TestTerminalDemo(t *testing.T) {
	dir := os.Getenv("TERMINAL_DEMO")
	if dir == "" {
		t.Skip("only for the website")
	}
	cfg, path := demoCluster(t) // in /home/you, so that the paths look real
	var wg sync.WaitGroup
	for name, size := range map[string][2]int{"wide": {104, 32}, "narrow": {46, 34}} {
		wg.Go(func() {
			d := &demoRecorder{styles: map[string]int{}, lines: map[string]int{}, seen: map[string]int{}}
			d.out.W, d.out.H = size[0], size[1]
			d.explore(t, cfg, path)
			b, err := json.Marshal(d.out)
			if err != nil {
				t.Error(err)
			}
			s := string(b)
			if err := os.WriteFile(filepath.Join(dir, "terminal-"+name+".json"), []byte(s), 0o644); err != nil { //nolint:gosec // for the website
				t.Error(err)
			}
			t.Logf("%s: %d pictures, %d lines, %d KB", name, len(d.out.Frames), len(d.out.Lines), len(s)/1024)
		})
	}
	wg.Wait()
}
