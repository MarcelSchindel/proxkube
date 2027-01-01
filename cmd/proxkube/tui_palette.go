package main

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/MarcelSchindel/proxkube/internal/ui"
)

// palette finds an entry by typing (ctrl+k).
type palette struct {
	open   bool
	query  string
	cursor int
}

const paletteRows = 9

// matches returns the entries for the query, the best first.
func (p palette) matches() []entry {
	type hit struct {
		e     entry
		score int
	}
	var hits []hit
	words := strings.Fields(strings.ToLower(p.query))
	for _, e := range catalog() {
		title, all := strings.ToLower(ui.T(e.title)), strings.ToLower(strings.Join([]string{e.title, e.desc, e.also, e.action, ui.T(e.title), ui.T(e.desc)}, " "))
		score, ok := 0, true
		for _, w := range words {
			switch {
			case strings.HasPrefix(title, w):
				score += 4
			case strings.Contains(title, w):
				score += 3
			case strings.Contains(all, w):
				score++
			default:
				ok = false
			}
		}
		if ok {
			hits = append(hits, hit{e, score})
		}
	}
	slices.SortStableFunc(hits, func(a, b hit) int { return b.score - a.score })
	out := make([]entry, len(hits))
	for i, h := range hits {
		out[i] = h.e
	}
	return out
}

func (s *shell) findKey(msg tea.KeyPressMsg) tea.Cmd {
	p := &s.find
	switch k := msg.String(); k {
	case "esc", "ctrl+k", "ctrl+c", "ctrl+p":
		p.open = false
	case "up", "down", "pgup", "pgdown", "home", "end":
		p.cursor = moveCursor(k, p.cursor, len(p.matches()), paletteRows)
	case "backspace":
		if r := []rune(p.query); len(r) > 0 {
			p.query, p.cursor = string(r[:len(r)-1]), 0
		}
	case "enter":
		if m := p.matches(); p.cursor < len(m) {
			p.open = false
			return s.run(m[p.cursor])
		}
	default:
		if msg.Text != "" {
			p.query, p.cursor = p.query+msg.Text, 0
		}
	}
	return nil
}

func (p palette) render(w, h int) string {
	rows := max(min(paletteRows, h-9), 3)
	m := p.matches()
	list := make([]ui.Choice, len(m))
	for i, e := range m {
		list[i] = ui.Choice{Label: e.title, Note: ui.Sections[e.section], Danger: e.danger}
	}
	lines := []string{ui.C(ui.Dim, "Nothing found")}
	if len(list) > 0 {
		lines = strings.Split(ui.Choices(list, p.cursor, w-8), "\n")
	}
	from := ui.Keep(p.cursor, 0, rows, len(lines))
	body := ui.Scroll(lines, from, w-6, rows)
	for strings.Count(body, "\n") < rows-1 {
		body += "\n"
	}
	head := ui.B(ui.Soft, "›") + " " + ui.Input(p.query, len([]rune(p.query)), w-8)
	return ui.Dialog(w, "What do you want to do?", head+"\n"+ui.Rule(w-6)+"\n"+body,
		keySelect, ui.Key{Key: "⏎", Does: "open"}, ui.Key{Key: "esc", Does: "close"})
}
