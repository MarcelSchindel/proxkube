package main

import (
	"reflect"

	tea "charm.land/bubbletea/v2"

	"github.com/MarcelSchindel/proxkube/internal/ui"
)

// tui_screen.go – what the shell (tui_shell.go) knows about a page.

// screenBase is embedded by every page. width and height are what the page may
// fill below its title.
type screenBase struct {
	width, height int
	spinFrame     int
	backToMenu    bool // the page is finished
}

func (b *screenBase) base() *screenBase { return b }

// screen is one page of the interface.
type screen interface {
	update(tea.Msg) tea.Cmd
	page() ui.Page
	base() *screenBase
	model() any // the page itself, for what only some pages can do
}

// pageModel is how the pages are written: update returns the changed model.
type pageModel[T any] interface {
	update(tea.Msg) (T, tea.Cmd)
	page() ui.Page
}

type holder[T pageModel[T], P interface {
	*T
	base() *screenBase
}] struct{ m T }

func (h *holder[T, P]) update(msg tea.Msg) tea.Cmd {
	m, cmd := h.m.update(msg)
	h.m = m
	return cmd
}
func (h *holder[T, P]) page() ui.Page     { return h.m.page() }
func (h *holder[T, P]) base() *screenBase { return P(&h.m).base() }
func (h *holder[T, P]) model() any        { return h.m }

// newScreen makes a page out of a model.
func newScreen[T pageModel[T], P interface {
	*T
	base() *screenBase
}](m T) screen {
	return &holder[T, P]{m: m}
}

// ── messages ──────────────────────────────────────────────────────────────────

// openMsg asks the shell to put a page on top of the current one.
type openMsg struct {
	id   string
	make func(runtimeConfig, string) (screen, tea.Cmd)
}

// resumedMsg tells a page that the one on top of it was closed: what it shows
// may have changed.
type resumedMsg struct{}

// toastMsg is a short message in the line at the bottom.
type toastMsg struct {
	text string
	bad  bool
}

// configMsg says that the config was written again.
type configMsg struct{ path string }

// fromScreen carries the answer to a command back to the page that gave it.
type fromScreen struct {
	id  int
	msg tea.Msg
}

func open(id string, f func(runtimeConfig, string) (screen, tea.Cmd)) tea.Cmd {
	return func() tea.Msg { return openMsg{id: id, make: f} }
}

func toast(text string) tea.Cmd { return func() tea.Msg { return toastMsg{text: text} } }

// copyText puts text into the clipboard of the user's terminal, also over SSH.
func copyText(what, text string) tea.Cmd {
	return tea.Batch(tea.SetClipboard(text), toast(what+" copied"))
}

// tagged makes the messages of a command find their page again. Messages of
// Bubble Tea itself, and ours to the shell, stay as they are.
func tagged(id int, cmd tea.Cmd) tea.Cmd {
	if cmd == nil {
		return nil
	}
	return func() tea.Msg {
		msg := cmd()
		switch m := msg.(type) {
		case nil, openMsg, toastMsg, configMsg, claudeMsg, languageMsg:
			return msg
		case tea.BatchMsg:
			out := make(tea.BatchMsg, len(m))
			for i := range m {
				out[i] = tagged(id, m[i])
			}
			return out
		}
		if t := reflect.TypeOf(msg); t.PkgPath() == reflect.TypeFor[fromScreen]().PkgPath() {
			return fromScreen{id: id, msg: msg}
		}
		return msg
	}
}

// applyScrollKey moves a window over total lines, vis of them are visible.
func applyScrollKey(key string, scroll, total, vis int) int {
	switch key {
	case "up", "k":
		scroll--
	case "down", "j":
		scroll++
	case "g", "home":
		scroll = 0
	case "G", "end":
		scroll = total
	case "pgup", "ctrl+u":
		scroll -= vis
	case "pgdown", "ctrl+d", "space":
		scroll += vis
	}
	return max(min(scroll, total-vis), 0)
}

// moveCursor moves a cursor in a list of n entries.
func moveCursor(key string, cursor, n, vis int) int {
	switch key {
	case "up", "k":
		cursor--
	case "down", "j":
		cursor++
	case "g", "home":
		cursor = 0
	case "G", "end":
		cursor = n - 1
	case "pgup":
		cursor -= vis
	case "pgdown":
		cursor += vis
	}
	return max(min(cursor, n-1), 0)
}

func isBack(key string) bool { return key == "esc" || key == "q" || key == "backspace" }

var (
	keyBack    = ui.Key{Key: "esc", Does: "back"}
	keyRefresh = ui.Key{Key: "r", Does: "refresh"}
	keySelect  = ui.Key{Key: "↑↓", Does: "select"}
	keyScroll  = ui.Key{Key: "↑↓", Does: "scroll"}
	keyOpen    = ui.Key{Key: "⏎", Does: "open"}
)
