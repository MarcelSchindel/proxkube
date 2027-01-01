package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/MarcelSchindel/proxkube/internal/ui"
)

// tui_form.go – a page with fields to fill in.

type field struct {
	label   string
	note    string
	value   string
	options []string // choose one instead of typing
	need    bool
	hide    bool // a password
	check   func(string) string
}

type formUIModel struct {
	screenBase
	title, sub string
	intro      string
	fields     []field
	at         int
	cursor     int
	problem    string
	send       func(values []string) tea.Cmd
	button     string
}

// form is a page with fields. send gets the values when all are fine.
func form(title, sub, intro, button string, fields []field, send func([]string) tea.Cmd) openFunc {
	return func(runtimeConfig, string) (screen, tea.Cmd) {
		m := formUIModel{title: title, sub: sub, intro: intro, fields: append([]field(nil), fields...), send: send, button: button}
		m.cursor = len([]rune(m.fields[0].value))
		return newScreen(m), nil
	}
}

func (m formUIModel) move(by int) formUIModel {
	n := len(m.fields) + 1
	m.at = (m.at + by + n) % n
	if m.at < len(m.fields) {
		m.cursor = len([]rune(m.fields[m.at].value))
	}
	return m
}

func (m formUIModel) update(msg tea.Msg) (formUIModel, tea.Cmd) {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	m.problem = ""
	switch k.String() {
	case "esc":
		m.backToMenu = true
		return m, nil
	case "up", "shift+tab":
		return m.move(-1), nil
	case "down", "tab":
		return m.move(1), nil
	case "enter":
		if m.at < len(m.fields) {
			return m.move(1), nil
		}
		return m.submit()
	}
	if m.at < len(m.fields) {
		f := &m.fields[m.at]
		if f.options != nil {
			f.value = pick(f.options, f.value, k.String())
		} else {
			f.value, m.cursor = editText(f.value, m.cursor, k)
		}
	}
	return m, nil
}

func (m formUIModel) submit() (formUIModel, tea.Cmd) {
	values := make([]string, len(m.fields))
	for i, f := range m.fields {
		values[i] = strings.TrimSpace(f.value)
		problem := ""
		if f.need && values[i] == "" {
			problem = f.label + " is missing"
		} else if f.check != nil && values[i] != "" {
			problem = f.check(values[i])
		}
		if problem != "" {
			m = m.move(i - m.at)
			m.problem = problem
			return m, nil
		}
	}
	return m, m.send(values)
}

// pick moves to the next or previous option.
func pick(options []string, value, key string) string {
	at := 0
	for i, o := range options {
		if o == value {
			at = i
		}
	}
	switch key {
	case "left", "h":
		at--
	case "right", "l", "space":
		at++
	}
	return options[(at+len(options))%len(options)]
}

// editText changes a text by one key.
func editText(value string, cursor int, k tea.KeyPressMsg) (string, int) {
	r := []rune(value)
	cursor = min(max(cursor, 0), len(r))
	switch k.String() {
	case "left":
		return value, max(cursor-1, 0)
	case "right":
		return value, min(cursor+1, len(r))
	case "home", "ctrl+a":
		return value, 0
	case "end", "ctrl+e":
		return value, len(r)
	case "backspace", "ctrl+h":
		if cursor == 0 {
			return value, 0
		}
		return string(r[:cursor-1]) + string(r[cursor:]), cursor - 1
	case "delete", "ctrl+d":
		if cursor == len(r) {
			return value, cursor
		}
		return string(r[:cursor]) + string(r[cursor+1:]), cursor
	case "ctrl+u":
		return string(r[cursor:]), 0
	case "ctrl+w":
		from := cursor
		for from > 0 && r[from-1] == ' ' {
			from--
		}
		for from > 0 && r[from-1] != ' ' {
			from--
		}
		return string(r[:from]) + string(r[cursor:]), from
	}
	if k.Text == "" {
		return value, cursor
	}
	return string(r[:cursor]) + k.Text + string(r[cursor:]), cursor + len([]rune(k.Text))
}

func (m formUIModel) page() ui.Page {
	p := ui.Page{Title: m.title, Sub: m.sub, Typing: true, Keys: []ui.Key{{Key: "↑↓", Does: "field"}, {Key: "⏎", Does: "next"}, {Key: "esc", Does: "cancel"}}}
	labelW := 0
	for _, f := range m.fields {
		labelW = max(labelW, ui.Width(f.label))
	}
	w := min(m.width, 96)
	inputW := min(max(w-labelW-8, 16), 46)
	var out []string
	if m.intro != "" {
		for _, l := range ui.Wrap(m.intro, w) {
			out = append(out, ui.C(ui.Dim, l))
		}
		out = append(out, "")
	}
	line, focus := 0, 0
	dense := len(out)+len(m.fields)*3+3 > m.height
	var rows []string
	for i, f := range m.fields {
		if i == m.at {
			focus = len(rows)
		}
		label := ui.C(ui.Dim, ui.Pad(f.label, labelW))
		if i == m.at {
			label = ui.B(ui.White, ui.Pad(f.label, labelW))
		}
		rows = append(rows, label+"  "+m.control(i, f, inputW))
		if !dense || i == m.at {
			rows = append(rows, strings.Repeat(" ", labelW+3)+ui.C(ui.Dim, f.note))
		}
		if !dense {
			rows = append(rows, "")
		}
	}
	line = focus
	btn := ui.Chip(ui.Dim, ui.Line, m.button)
	if m.at == len(m.fields) {
		btn, line = ui.Chip(ui.White, ui.Violet, m.button+"  ⏎"), len(rows)
		p.Keys[1].Does = strings.ToLower(m.button[:1]) + m.button[1:]
	}
	rows = append(rows, btn)
	h := max(m.height-len(out)-2, 3)
	out = append(out, ui.Scroll(rows, ui.Keep(min(line+1, len(rows)-1), 0, h, len(rows)), w, h))
	if m.problem != "" {
		out = append(out, "", ui.B(ui.Red, "✗  "+m.problem))
	}
	p.Body = strings.Join(out, "\n")
	return p
}

func (m formUIModel) control(i int, f field, w int) string {
	on := i == m.at
	if f.options != nil {
		v := ui.C(ui.Text, f.value)
		if on {
			return ui.B(ui.Soft, "‹") + " " + ui.B(ui.White, f.value) + " " + ui.B(ui.Soft, "›")
		}
		return " " + v
	}
	v := f.value
	if f.hide {
		v = strings.Repeat("•", len([]rune(v)))
	}
	if on {
		return ui.Input(v, m.cursor, w)
	}
	if v == "" {
		return ui.C(ui.Line, strings.Repeat("╌", max(w, 0)))
	}
	return " " + ui.C(ui.Text, ui.Cut(v, w-1))
}
