package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/MarcelSchindel/proxkube/internal/ui"
)

// tui_catalog.go – everything the interface can do. The lists of the sections
// and the search (ctrl+k) come from here.

type openFunc = func(runtimeConfig, string) (screen, tea.Cmd)

type entry struct {
	section  int    // index into ui.Sections
	group    string // card in the list of the section
	title    string
	desc     string
	action   string
	also     string // more words for the search
	needsCfg bool
	looks    bool // changes nothing, allowed while something else runs
	danger   bool
	open     openFunc
}

const (
	secOverview = iota
	secCluster
	secApps
	secHealth
	secBackups
	secLogs
	secSettings
)

func entryFor(action string) (entry, bool) {
	for _, e := range catalog() {
		if e.action == action && action != "" {
			return e, true
		}
	}
	return entry{}, false
}

func sectionEntries(section int) []entry {
	var out []entry
	for _, e := range catalog() {
		if e.section == section {
			out = append(out, e)
		}
	}
	return out
}

// ── list of a section ─────────────────────────────────────────────────────────

type hubCard struct {
	title       string
	first       int // index of its first entry
	entries     []entry
	col, y      int
	width, from int
}

// hubCards places the groups of a section, in two columns when there is room.
func hubCards(section, w int) []hubCard {
	var cards []hubCard
	for i, e := range sectionEntries(section) {
		if len(cards) == 0 || cards[len(cards)-1].title != e.group {
			cards = append(cards, hubCard{title: e.group, first: i})
		}
		c := &cards[len(cards)-1]
		c.entries = append(c.entries, e)
	}
	cols := 1
	if w >= 104 && len(cards) > 1 {
		cols = 2
	}
	widths := ui.Split(w, cols, 2)
	heights := make([]int, cols)
	half := 0
	for _, c := range cards {
		half += len(c.entries) + 3
	}
	col := 0
	for i := range cards {
		if cols == 2 && col == 0 && heights[0] > 0 && heights[0]+len(cards[i].entries)/2 >= half/2 {
			col = 1
		}
		cards[i].col, cards[i].y, cards[i].width = col, heights[col], widths[col]
		cards[i].from = col * (widths[0] + 2)
		heights[col] += len(cards[i].entries) + 3
	}
	return cards
}

func (s *shell) hubPage(g ui.Geometry) ui.Page {
	p := ui.Page{Title: ui.Sections[s.section], Sub: sectionSubs[s.section], Keys: []ui.Key{keySelect, keyOpen, {Key: "1-7", Does: "page"}, {Key: "ctrl+k", Does: "find"}, keyBack}}
	at := s.hubAt[s.section]
	cards := hubCards(s.section, g.W)
	total, line := 0, 0
	for _, c := range cards {
		total = max(total, c.y+len(c.entries)+2)
		if at >= c.first && at < c.first+len(c.entries) {
			line = c.y + 1 + at - c.first
		}
	}
	w := g.W
	canvas := ui.NewCanvas(w, total, nil)
	for _, c := range cards {
		list := make([]ui.Choice, len(c.entries))
		for i, e := range c.entries {
			list[i] = ui.Choice{Label: e.title, Note: e.desc, Danger: e.danger, Off: e.needsCfg && !s.cfgLoaded}
		}
		canvas.Draw(c.from, c.y, ui.Card(c.width, c.title, ui.Choices(list, at-c.first, c.width-4)))
	}
	from := 0
	if total > g.H {
		from = max(min(line-g.H/2, total-g.H), 0)
	}
	s.hubFrom[s.section] = from
	p.Body = strings.Join(strings.Split(canvas.String(), "\n")[from:min(from+g.H, total)], "\n")
	return p
}

// hubHit returns the entry at a place on the page, -1 for none.
func hubHit(section, x, y, w int) int {
	for _, c := range hubCards(section, w) {
		if x >= c.from && x < c.from+c.width && y > c.y && y <= c.y+len(c.entries) {
			return c.first + y - c.y - 1
		}
	}
	return -1
}

func hubMove(key string, at, section, w int) int {
	if key != "left" && key != "h" && key != "right" && key != "l" {
		return moveCursor(key, at, len(sectionEntries(section)), 8)
	}
	col, line := 0, 0
	cards := hubCards(section, w)
	for _, c := range cards {
		if at >= c.first && at < c.first+len(c.entries) {
			col, line = c.col, c.y+at-c.first
		}
	}
	want := 1
	if key == "left" || key == "h" {
		want = 0
	}
	if want == col {
		return at
	}
	best, dist := at, 1<<30
	for _, c := range cards {
		for i := range c.entries {
			if d := max(c.y+i-line, line-c.y-i); c.col == want && d < dist {
				best, dist = c.first+i, d
			}
		}
	}
	return best
}

var sectionSubs = []string{"", "Set it up, change it, upgrade it", "What runs on your cluster", "Is everything all right?", "Get back to where you were", "What the programs say", "The configuration and this program"}
