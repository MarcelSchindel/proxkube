package ui

import (
	"fmt"
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
)

// Spinner frames.
var spinner = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// Spin is the sign of something that is going on.
func Spin(frame int) string { return B(Soft, spinner[frame%len(spinner)]) }

// Loading is the body of a page that waits for its data.
func Loading(frame int, what string) string { return "\n" + Spin(frame) + "  " + C(Text, what) }

// Bar is a progress bar, p from 0 to 1.
func Bar(w int, p float64, c color.Color) string {
	n := min(max(int(float64(w)*p+.5), 0), w)
	if p > 0 && n == 0 {
		n = 1
	}
	return C(c, repeat("━", n)) + C(Line, repeat("━", max(0, w-n)))
}

// Load is the colour for how full something is, pct from 0 to 100.
func Load(pct int) color.Color {
	switch {
	case pct >= 90:
		return Red
	case pct >= 75:
		return Amber
	}
	return Violet
}

// Card is a box with round corners and a title in its upper edge.
func Card(w int, title, body string) string { return CardIn(w, Line, Text, title, body) }

// CardIn is Card with colours for the edge and the title.
func CardIn(w int, edge, titleColor color.Color, title, body string) string {
	in := max(w-4, 1)
	top := C(edge, "╭"+repeat("─", max(w-2, 0))+"╮")
	if title != "" {
		title = Cut(title, in-2)
		top = C(edge, "╭─") + " " + B(titleColor, title) + " " + C(edge, repeat("─", max(w-5-Width(title), 0))+"╮")
	}
	var b strings.Builder
	b.WriteString(top)
	for _, l := range strings.Split(body, "\n") {
		b.WriteString("\n" + C(edge, "│") + " " + Pad(l, in) + " " + C(edge, "│"))
	}
	b.WriteString("\n" + C(edge, "╰"+repeat("─", max(w-2, 0))+"╯"))
	return b.String()
}

// Beside puts blocks next to each other.
func Beside(gap int, blocks ...string) string {
	var parts []string
	for i, b := range blocks {
		if i > 0 {
			parts = append(parts, repeat(" ", gap))
		}
		parts = append(parts, b)
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, parts...)
}

// Split divides a width among n columns with a gap between them.
func Split(w, n, gap int) []int {
	out := make([]int, n)
	left := w - gap*(n-1)
	for i := range out {
		out[i] = left / (n - i)
		left -= out[i]
	}
	return out
}

// Tile is one number of the overview. Bar < 0 draws none.
type Tile struct {
	Label, Value string
	Bar          float64
	Color        color.Color
}

// Tiles draws numbers side by side. flat leaves out the bars.
func Tiles(w int, flat bool, tiles ...Tile) string {
	out := make([]string, len(tiles))
	for i, cw := range Split(w, len(tiles), 1) {
		t := tiles[i]
		body := C(Dim, t.Label) + "\n" + B(White, t.Value)
		if !flat {
			line := ""
			if t.Bar >= 0 {
				line = Bar(cw-4, t.Bar, t.Color)
			}
			body += "\n" + line
		}
		out[i] = Card(cw, "", body)
	}
	return Beside(1, out...)
}

// Rule is a thin line.
func Rule(w int) string { return C(Line, repeat("─", max(w, 0))) }

// KV is a list of names and values.
func KV(pairs ...string) string {
	n := 0
	for i := 0; i < len(pairs); i += 2 {
		n = max(n, Width(pairs[i]))
	}
	var out []string
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, C(Dim, Pad(pairs[i], n))+"  "+C(Text, pairs[i+1]))
	}
	return strings.Join(out, "\n")
}

// Scroll cuts a window out of lines and shows at the right where it is.
func Scroll(lines []string, from, w, h int) string {
	if len(lines) <= h {
		return strings.Join(lines, "\n")
	}
	from = min(max(from, 0), len(lines)-h)
	size := max(h*h/len(lines), 1)
	at := 0
	if len(lines) > h {
		at = from * (h - size) / (len(lines) - h)
	}
	out := make([]string, h)
	for i := range out {
		mark := C(Line, "│")
		if i >= at && i < at+size {
			mark = C(Soft, "┃")
		}
		out[i] = Pad(lines[from+i], w-2) + " " + mark
	}
	return strings.Join(out, "\n")
}

// Keep returns the first visible line so that the cursor stays in view.
func Keep(cursor, from, h, total int) int {
	if cursor < from {
		from = cursor
	}
	if cursor >= from+h {
		from = cursor - h + 1
	}
	return max(min(from, total-h), 0)
}

// Choice is one entry of a list of actions.
type Choice struct {
	Label, Note string
	Danger, Off bool
}

// Choices is a list to pick from.
func Choices(list []Choice, cursor, w int) string {
	n := 0
	for _, c := range list {
		n = max(n, Width(c.Label))
	}
	n = min(n, max(w*3/5, 12))
	out := make([]string, len(list))
	for i, c := range list {
		fg := Text
		switch {
		case c.Off:
			fg = Line
		case c.Danger:
			fg = Red
		}
		note := C(Dim, c.Note)
		label := C(fg, Pad(c.Label, n))
		line := "  " + label + "  " + note
		if i == cursor {
			line = C(Soft, "▌") + " " + B(fg, Pad(c.Label, n)) + "  " + C(Soft, c.Note)
			out[i] = onSelect(line, w)
			continue
		}
		out[i] = Pad(line, w)
	}
	return strings.Join(out, "\n")
}

// onSelect gives a line the background of the cursor.
func onSelect(line string, w int) string {
	c := NewCanvas(w, 1, Select)
	c.Draw(0, 0, line)
	return c.String()
}

// Step is one stage of something long.
type Step struct {
	Name string
	Done bool
}

// Steps draws the stages in one line, now is the running one.
func Steps(w int, steps []string, now int, failed bool) string {
	full := 0
	for _, s := range steps {
		full += Width(s) + 6
	}
	long := full <= w+3
	out := ""
	for i, s := range steps {
		if i > 0 {
			c := Line
			if i <= now {
				c = Green
			}
			out += " " + C(c, "──") + " "
			if !long {
				out = strings.TrimSuffix(out, C(c, "──")+" ") + C(c, "─") + " "
			}
		}
		switch {
		case i < now:
			out += B(Green, "✓")
			if long {
				out += " " + C(Green, s)
			}
		case i == now && failed:
			out += B(Red, "✗ "+s)
		case i == now:
			out += B(Soft, "●") + " " + B(White, s)
		default:
			out += C(Dim, "○")
			if long {
				out += " " + C(Dim, s)
			}
		}
	}
	return out
}

// Input is a text field with the cursor at a position.
func Input(value string, cursor, w int) string {
	w = max(w, 4)
	r := []rune(value)
	cursor = min(max(cursor, 0), len(r))
	from := max(cursor-(w-3), 0)
	to := min(from+w-2, len(r))
	s := func(t string) string { return lipgloss.NewStyle().Foreground(White).Background(Select).Render(t) }
	cur := func(t string) string { return lipgloss.NewStyle().Foreground(Ink).Background(Soft).Render(t) }
	out := s(" " + string(r[from:cursor]))
	if cursor < to {
		out += cur(string(r[cursor])) + s(string(r[cursor+1:to]))
	} else {
		out += cur(" ")
	}
	return out + s(repeat(" ", max(w-Width(out), 0)))
}

// Dialog is a box over the page.
func Dialog(w int, title, body string, keys ...Key) string {
	return dialog(w, Soft, White, title, body, keys)
}

// Danger is a Dialog for something that cannot be undone.
func Danger(w int, title, body string, keys ...Key) string {
	return dialog(w, Red, Red, title, body, keys)
}

func dialog(w int, edge, tc color.Color, title, body string, keys []Key) string {
	var lines []string
	for _, l := range strings.Split(T(body), "\n") {
		lines = append(lines, Wrap(l, w-6)...)
	}
	for i := range lines {
		lines[i] = " " + lines[i]
	}
	text := "\n" + strings.Join(lines, "\n") + "\n\n " + KeyLine(keys, w-6)
	card := CardIn(w, edge, tc, title, text)
	c := NewCanvas(w, strings.Count(card, "\n")+1, Panel)
	c.Draw(0, 0, card)
	return c.String()
}

// Result tells how something ended.
func Result(ok bool, title, detail string, w int) string {
	head := B(Green, "✓  "+title)
	if !ok {
		head = B(Red, "✗  "+title)
	}
	if detail == "" {
		return head
	}
	var out []string
	for _, l := range Wrap(detail, w-3) {
		out = append(out, "   "+C(Text, l))
	}
	return head + "\n\n" + strings.Join(out, "\n")
}

// LogLine colours a line of output by what it says.
func LogLine(l string) string {
	t := strings.TrimSpace(l)
	low := strings.ToLower(t)
	switch {
	case t == "":
		return ""
	case strings.HasPrefix(t, "✓"), strings.HasPrefix(t, "🎉"):
		return Raw(Green, l)
	case strings.HasPrefix(t, "✗"), strings.HasPrefix(low, "error"), strings.Contains(low, "level=error"), strings.Contains(low, " err "), strings.HasPrefix(low, "fatal"), strings.HasPrefix(low, "proxkube: "):
		return Raw(Red, l)
	case strings.HasPrefix(t, "⚠"), strings.Contains(low, "warn"):
		return Raw(Amber, l)
	case strings.HasPrefix(t, "→"), strings.HasPrefix(t, "▶"), strings.HasPrefix(t, "═"), strings.HasPrefix(t, ">>>"), strings.HasPrefix(t, "["):
		return Raw(Soft, l)
	}
	return Raw(Text, l)
}

// Tail shows the last lines of an output, wrapped.
func Tail(lines []string, up, w, h int) string {
	var out []string
	for _, l := range lines {
		for _, p := range wrap(strings.TrimRight(l, "\r\n "), w-2) {
			out = append(out, LogLine(p))
		}
	}
	return Scroll(out, len(out)-h-up, w, h)
}

// Percent writes a share as text.
func Percent(p float64) string { return fmt.Sprintf("%d %%", int(p*100+.5)) }
