package main

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/MarcelSchindel/proxkube/internal/ui"
)

// tui_report.go – a page that only shows something and can be scrolled.

type reportData struct {
	sub   string
	right string // result in one word, coloured
	draw  func(w int) []string
	keys  []rowAction
	plain bool // selecting text matters here
}

type reportMsg struct {
	data reportData
	err  error
}

type reportUIModel struct {
	screenBase
	title   string
	what    string
	load    func() (reportData, error)
	data    reportData
	err     error
	loading bool
	scroll  int
}

// report is a page that loads something to read.
func report(title, what string, load func(cfg runtimeConfig, path string) (reportData, error)) openFunc {
	return func(cfg runtimeConfig, path string) (screen, tea.Cmd) {
		m := reportUIModel{title: title, what: what, loading: true, load: func() (reportData, error) { return load(cfg, path) }}
		return newScreen(m), m.fetch()
	}
}

func (m reportUIModel) fetch() tea.Cmd {
	return func() tea.Msg {
		d, err := m.load()
		return reportMsg{data: d, err: err}
	}
}

func (m reportUIModel) lines() []string {
	if m.data.draw == nil {
		return nil
	}
	return strings.Split(strings.Join(m.data.draw(m.width-2), "\n"), "\n")
}

func (m reportUIModel) update(msg tea.Msg) (reportUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case reportMsg:
		m.loading, m.data, m.err = false, msg.data, msg.err
	case resumedMsg:
		m.loading = true
		return m, m.fetch()
	case tea.KeyPressMsg:
		k := msg.String()
		for _, a := range m.data.keys {
			if a.key == k {
				return m, a.do()
			}
		}
		switch {
		case isBack(k):
			m.backToMenu = true
		case k == "r" && !m.loading:
			m.loading = true
			return m, m.fetch()
		case m.data.draw != nil:
			m.scroll = applyScrollKey(k, m.scroll, len(m.lines()), m.height)
		}
	}
	return m, nil
}

func (m reportUIModel) page() ui.Page {
	p := ui.Page{Title: m.title, Sub: m.data.sub, Right: m.data.right, Plain: m.data.plain, Keys: []ui.Key{keyScroll}}
	for _, a := range m.data.keys {
		p.Keys = append(p.Keys, ui.Key{Key: a.key, Does: a.label})
	}
	p.Keys = append(p.Keys, keyRefresh, keyBack)
	switch {
	case m.err != nil && !m.loading:
		p.Body = ui.Result(false, "That did not work", m.err.Error(), m.width)
	case m.data.draw == nil:
		p.Body = ui.Loading(m.spinFrame, m.what)
	default:
		if m.loading {
			p.Right = ui.Spin(m.spinFrame)
		}
		p.Body = ui.Scroll(m.lines(), m.scroll, m.width, m.height)
	}
	return p
}

// ── checks ────────────────────────────────────────────────────────────────────

func uiState(s hStatus) ui.State {
	switch s {
	case hOK:
		return ui.OK
	case hWarn:
		return ui.Warn
	case hFail:
		return ui.Bad
	}
	return ui.Info
}

// checkCards draws the results of checks, one card for every subject. What is
// not fine comes first.
func checkCards(sections []hSection, w int) []string {
	var bad, good []string
	for _, sec := range sections {
		card, ok := checkCard(sec, w)
		if ok {
			good = append(good, card)
		} else {
			bad = append(bad, card)
		}
	}
	return append(bad, good...)
}

func checkCard(sec hSection, w int) (card string, ok bool) {
	worst, labelW := ui.OK, 0
	for _, it := range sec.items {
		if s := uiState(it.status); s == ui.Bad || s == ui.Warn && worst != ui.Bad {
			worst = s
		}
		labelW = max(labelW, ui.Width(it.label))
	}
	labelW = min(labelW, max((w-8)/2, 20))
	var lines, parts []string
	for _, it := range sec.items {
		lines = append(lines, checkLines(it, labelW, w-4)...)
		parts = append(parts, ui.Dot(uiState(it.status))+" "+ui.C(ui.Text, it.label))
	}
	if sec.inline {
		lines = []string{strings.Join(parts, "    ")}
	}
	title, tc := sec.title, ui.White
	if sec.summary != "" {
		title += " · " + sec.summary
	}
	if worst != ui.OK {
		tc = worst.Color()
	}
	return ui.CardIn(w, ui.Line, tc, title, strings.Join(lines, "\n")), worst == ui.OK
}

func checkLines(it hItem, labelW, w int) []string {
	lead := ""
	if it.sub {
		lead = "   "
	}
	dot := lead + ui.Dot(uiState(it.status)) + "  "
	label := ui.C(ui.Text, ui.Pad(it.label, labelW))
	if it.value == "" && it.bar < 0 {
		label = ui.C(ui.Text, it.label)
	}
	if it.bar >= 0 {
		return []string{ui.Cut(dot+label+"  "+ui.Bar(16, float64(it.bar)/100, ui.Load(it.bar))+"  "+ui.C(ui.Dim, ui.Pad(fmt.Sprintf("%d %%", it.bar), 6)+it.value), w)}
	}
	note := it.value
	if it.tag != "" {
		note = ui.Pad(it.tag, 14) + " " + note
	}
	used := ui.Width(dot) + labelW + 2
	var out []string
	for i, l := range ui.Wrap(note, max(w-used, 16)) {
		if i == 0 {
			out = append(out, dot+label+"  "+ui.C(ui.Dim, l))
		} else {
			out = append(out, strings.Repeat(" ", used)+ui.C(ui.Dim, l))
		}
	}
	return out
}

func countChecks(sections []hSection) (bad, warn, all int) {
	for _, s := range sections {
		for _, it := range s.items {
			all++
			switch it.status {
			case hFail:
				bad++
			case hWarn:
				warn++
			}
		}
	}
	return bad, warn, all
}

// verdict is the result of checks in a few words.
func verdict(sections []hSection) string {
	bad, warn, all := countChecks(sections)
	switch {
	case bad > 0:
		return ui.B(ui.Red, "✗ "+plural(bad, "problem"))
	case warn > 0:
		return ui.B(ui.Amber, "▲ "+plural(warn, "warning"))
	}
	return ui.B(ui.Green, fmt.Sprintf("✓ all %d checks are fine", all))
}
