package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/MarcelSchindel/proxkube/internal/ui"
)

// tui_browser.go – a page with a table. Enter shows what can be done with the
// chosen row.

type rowAction struct {
	key    string // "" : only in the menu of the row
	label  string
	note   string
	danger bool
	do     func() tea.Cmd
}

type browserRow struct {
	cells   []string
	detail  string // below the table, for the chosen row
	actions []rowAction
}

// browserData is what the loader brings.
type browserData struct {
	sub     string
	notice  string // above the table
	columns []ui.Column
	rows    []browserRow
	actions []rowAction // of the page, with a key
	empty   string
}

type browserMsg struct {
	data browserData
	err  error
}

type browserUIModel struct {
	screenBase
	title   string
	what    string // "Looking for apps …"
	load    func() (browserData, error)
	data    browserData
	err     error
	loading bool
	cursor  int
	from    int
	menu    bool
	choice  int
}

// browse is a page that loads a table.
func browse(title, what string, load func(cfg runtimeConfig, path string) (browserData, error)) openFunc {
	return func(cfg runtimeConfig, path string) (screen, tea.Cmd) {
		m := browserUIModel{title: title, what: what, loading: true, load: func() (browserData, error) { return load(cfg, path) }}
		return newScreen(m), m.fetch()
	}
}

func (m browserUIModel) fetch() tea.Cmd {
	return func() tea.Msg {
		d, err := m.load()
		return browserMsg{data: d, err: err}
	}
}

func (m browserUIModel) update(msg tea.Msg) (browserUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case browserMsg:
		m.loading, m.data, m.err = false, msg.data, msg.err
		m.cursor = max(min(m.cursor, len(m.data.rows)-1), 0)
	case resumedMsg:
		m.loading = true
		return m, m.fetch()
	case tea.KeyPressMsg:
		if m.menu {
			return m.menuKey(msg.String())
		}
		return m.key(msg.String())
	}
	return m, nil
}

func (m browserUIModel) row() (browserRow, bool) {
	if m.cursor < len(m.data.rows) {
		return m.data.rows[m.cursor], true
	}
	return browserRow{}, false
}

func (m browserUIModel) key(k string) (browserUIModel, tea.Cmd) {
	if isBack(k) {
		m.backToMenu = true
		return m, nil
	}
	if k == "r" && !m.loading {
		m.loading = true
		return m, m.fetch()
	}
	if m.loading && m.data.rows == nil {
		return m, nil
	}
	row, ok := m.row()
	for _, a := range append(row.actions[:len(row.actions):len(row.actions)], m.data.actions...) {
		if a.key == k {
			return m, a.do()
		}
	}
	if k == "enter" && ok && len(row.actions) > 0 {
		if len(row.actions) == 1 {
			return m, row.actions[0].do()
		}
		m.menu, m.choice = true, 0
		return m, nil
	}
	vis := m.tableHeight() - 1
	m.cursor = moveCursor(k, m.cursor, len(m.data.rows), vis)
	m.from = ui.Keep(m.cursor, m.from, vis, len(m.data.rows))
	return m, nil
}

func (m browserUIModel) menuKey(k string) (browserUIModel, tea.Cmd) {
	row, _ := m.row()
	switch {
	case isBack(k):
		m.menu = false
	case k == "enter" && m.choice < len(row.actions):
		m.menu = false
		return m, row.actions[m.choice].do()
	default:
		m.choice = moveCursor(k, m.choice, len(row.actions), 5)
	}
	return m, nil
}

// detail is the text below the table, in lines that fit.
func (m browserUIModel) detail(r browserRow) string {
	return lipgloss.Wrap(r.detail, max(m.width-4, 10), " ")
}

func (m browserUIModel) detailHeight() int {
	n := 0
	for _, r := range m.data.rows {
		if r.detail != "" {
			n = max(n, strings.Count(m.detail(r), "\n")+3)
		}
	}
	if m.height-n < 7 {
		return 0
	}
	return n
}

func (m browserUIModel) tableHeight() int {
	h := m.height
	if m.data.notice != "" {
		h -= len(ui.Wrap(m.data.notice, m.width)) + 1
	}
	if d := m.detailHeight(); d > 0 {
		h -= d + 1
	}
	return max(h, 3)
}

func (m browserUIModel) keys(row browserRow, ok bool) []ui.Key {
	keys := []ui.Key{keySelect}
	if ok && len(row.actions) > 0 {
		does := "what can be done"
		if len(row.actions) == 1 {
			does = row.actions[0].label
		}
		keys = append(keys, ui.Key{Key: "⏎", Does: does})
	}
	for _, a := range append(row.actions[:len(row.actions):len(row.actions)], m.data.actions...) {
		if a.key != "" {
			keys = append(keys, ui.Key{Key: a.key, Does: a.label})
		}
	}
	return append(keys, keyRefresh, keyBack)
}

func (m browserUIModel) page() ui.Page {
	p := ui.Page{Title: m.title, Sub: m.data.sub}
	if m.loading {
		if m.data.rows == nil {
			p.Body, p.Keys = ui.Loading(m.spinFrame, m.what), []ui.Key{keyBack}
			return p
		}
		p.Right = ui.Spin(m.spinFrame)
	}
	if m.err != nil {
		p.Body = ui.Result(false, "That did not work", m.err.Error(), m.width)
		p.Keys = []ui.Key{keyRefresh, keyBack}
		return p
	}
	row, ok := m.row()
	p.Keys = m.keys(row, ok)
	out := make([]string, 0, 5)
	if m.data.notice != "" {
		for _, l := range ui.Wrap(m.data.notice, m.width) {
			out = append(out, ui.C(ui.Dim, l))
		}
		out = append(out, "")
	}
	if len(m.data.rows) == 0 {
		out = append(out, ui.C(ui.Dim, m.data.empty))
		p.Body = strings.Join(out, "\n")
		return p
	}
	t := ui.Table{Columns: m.data.columns, Cursor: m.cursor, From: m.from}
	for _, r := range m.data.rows {
		t.Rows = append(t.Rows, r.cells)
	}
	out = append(out, t.Render(m.width, m.tableHeight()))
	if d := m.detailHeight(); d > 0 && row.detail != "" {
		out = append(out, "", ui.Card(m.width, "", m.detail(row)))
	}
	p.Body = strings.Join(out, "\n")
	if m.menu {
		list := make([]ui.Choice, len(row.actions))
		for i, a := range row.actions {
			list[i] = ui.Choice{Label: a.label, Note: a.note, Danger: a.danger}
		}
		w := min(66, m.width)
		p.Dialog = ui.Dialog(w, ansiFree(row.cells[0]), ui.Choices(list, m.choice, w-6), keySelect, ui.Key{Key: "⏎", Does: "do it"}, keyBack)
	}
	return p
}

func ansiFree(s string) string { return strings.TrimSpace(stripANSI(s)) }
