package ui

import (
	"image/color"
	"slices"
	"strings"
)

// Column of a table.
type Column struct {
	Title string
	Min   int  // never narrower; 0 means as wide as needed
	Right bool // numbers
	Drop  int  // > 0: left out when the window is too narrow, the highest first
}

// Table is a list with columns. The cells may be coloured.
type Table struct {
	Columns []Column
	Rows    [][]string
	Cursor  int // -1: nothing to choose
	From    int // first visible row
}

// Visible is how many rows fit into a height.
func (t Table) Visible(h int) int { return max(h-1, 1) }

// Render draws the table. Under the heading there are h-1 rows.
func (t Table) Render(w, h int) string {
	const gap = 2
	show, widths := t.fit(w-4, gap)
	line := func(cells []string, paint func(string) string) string {
		var b strings.Builder
		for i, k := range show {
			cell := ""
			if k < len(cells) {
				cell = cells[k]
			}
			if paint != nil {
				cell = paint(cell)
			}
			if i > 0 {
				b.WriteString(repeat(" ", gap))
			}
			if t.Columns[k].Right {
				b.WriteString(Right(cell, widths[i]))
			} else {
				b.WriteString(Pad(cell, widths[i]))
			}
		}
		return b.String()
	}
	titles := make([]string, len(t.Columns))
	for i, c := range t.Columns {
		titles[i] = c.Title
	}
	out := []string{"  " + line(titles, func(s string) string { return B(Dim, s) })}
	rows := make([]string, len(t.Rows))
	for i, r := range t.Rows {
		l := "  " + line(r, func(s string) string { return plain(Text, s) })
		if i == t.Cursor {
			l = C(Soft, "▌") + " " + line(r, func(s string) string { return plain(White, s) })
			l = onSelect(l, w-2)
		}
		rows[i] = l
	}
	return strings.Join(append(out, Scroll(rows, t.From, w, t.Visible(h))), "\n")
}

// plain colours a cell that has no colour of its own.
func plain(c color.Color, s string) string {
	if strings.Contains(s, "\x1b[") {
		return s
	}
	return C(c, s)
}

// fit chooses the columns and their widths.
func (t Table) fit(w, gap int) (show, widths []int) {
	show = make([]int, len(t.Columns))
	for i := range show {
		show[i] = i
	}
	for {
		widths = make([]int, len(show))
		for i, k := range show {
			widths[i] = t.need(k)
		}
		drop := t.leastImportant(show)
		if sum(widths)+gap*(len(show)-1) <= w || drop < 0 {
			break
		}
		show = append(show[:drop:drop], show[drop+1:]...)
	}
	// still too wide: take from the widest
	for sum(widths)+gap*(len(widths)-1) > w {
		big := slices.Index(widths, slices.Max(widths))
		if widths[big] <= 4 {
			break
		}
		widths[big]--
	}
	return show, widths
}

// need is the width of the widest cell of column k.
func (t Table) need(k int) int {
	n := max(Width(t.Columns[k].Title), t.Columns[k].Min)
	for _, r := range t.Rows {
		if k < len(r) {
			n = max(n, Width(r[k]))
		}
	}
	return n
}

// leastImportant is the place in show of the column to leave out next, -1: none.
func (t Table) leastImportant(show []int) int {
	drop := -1
	for i, k := range show {
		if d := t.Columns[k].Drop; d > 0 && (drop < 0 || d > t.Columns[show[drop]].Drop) {
			drop = i
		}
	}
	return drop
}

func sum(n []int) int {
	s := 0
	for _, x := range n {
		s += x
	}
	return s
}
