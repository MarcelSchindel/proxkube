package ui

import (
	"image/color"
	"strings"
)

// Key is one key in the line at the bottom.
type Key struct{ Key, Does string }

// Page is what a screen shows. The frame around it is the same everywhere.
type Page struct {
	Title, Sub string
	Right      string // at the end of the title line
	Body       string // lines, drawn from the top
	Keys       []Key
	Dialog     string  // drawn over the page
	Typing     bool    // the page needs letters and digits for itself
	Busy       string  // what is running, it goes on when the user leaves the page
	Progress   float64 // 0…1 of what is running, for the tab of the terminal
	Plain      bool    // leave the mouse to the terminal, to select text
}

// Sections are the entries of the bar at the left.
var Sections = []string{"Overview", "Cluster", "Apps", "Health", "Backups", "Logs", "Settings"}

// Frame is the window around a page.
type Frame struct {
	W, H    int
	Section int // -1: none
	Cluster string
	State   string
	Dot     color.Color
	Locked  bool // the bar at the left cannot be used now
	Page    Page
}

// Geometry says where the parts of a frame are.
type Geometry struct {
	Bar          int // width of the bar at the left, 0 without
	Head         int // height of the top
	X, Y         int // where the title of the page is
	W            int // width of the page
	H            int // height of the body
	Step, First  int // rows between the entries of the bar, row of the first
	Foot, TitleH int
}

// Layout fits the frame into a window.
func Layout(w, h int) Geometry {
	g := Geometry{Head: 1, Foot: h - 1, Step: 1, TitleH: 2}
	switch {
	case w >= 96:
		g.Bar = 18
		if current != nil { // longer words
			g.Bar = 20
		}
	case w >= 64:
		g.Bar = 5
	}
	left, right, top := 1, 1, 0
	if w >= 96 {
		left, right = 3, 3
	}
	if h >= 28 {
		g.Head, top, g.Step = 3, 1, 2
	}
	g.First = g.Head + top
	g.X, g.Y = g.Bar+left, g.Head+top
	g.W = max(w-g.X-right, 20)
	g.H = max(g.Foot-g.Y-g.TitleH-top, 3)
	return g
}

// SectionAt returns the entry of the bar under a cell, -1 for none.
func (g Geometry) SectionAt(x, y int) int {
	if x >= g.Bar || y < g.First || (y-g.First)%g.Step != 0 {
		return -1
	}
	if i := (y - g.First) / g.Step; i < len(Sections) {
		return i
	}
	return -1
}

// Render draws the frame and the page in it.
func (f Frame) Render() string {
	g := Layout(f.W, f.H)
	c := NewCanvas(f.W, f.H, Back)
	c.Fill(0, 0, f.W, g.Head, Violet)
	row := g.Head / 2
	name := B(White, "◈ proxkube")
	c.Draw(2, row, name)
	if f.Cluster != "" {
		c.Draw(max(g.Bar, 13)+2, row, Raw(Soft, Cut(f.Cluster, max(f.W-50, 8))))
	}
	if f.State != "" {
		s := Cut(f.State, max(f.W-36, 10))
		w := Width(s) + 4
		c.Fill(f.W-w-2, row, w, 1, Deep)
		c.Draw(f.W-w-1, row, C(f.Dot, "●")+" "+C(White, s))
	}
	f.drawBar(c, g)

	p := f.Page
	title := B(White, p.Title)
	if p.Sub != "" {
		title += "  " + C(Dim, p.Sub)
	}
	c.Draw(g.X, g.Y, Between(title, p.Right, g.W))
	body := strings.Split(p.Body, "\n")
	for i := range body {
		body[i] = Cut(body[i], g.W)
	}
	c.Draw(g.X, g.Y+g.TitleH, strings.Join(body[:min(len(body), g.H)], "\n"))
	c.Draw(2, g.Foot, KeyLine(p.Keys, f.W-4))
	if p.Dialog != "" {
		lines := strings.Split(p.Dialog, "\n")
		w := Width(lines[0])
		x, y := g.Bar+max((f.W-g.Bar-w)/2, 0), max((f.H-len(lines))/2, g.Head)
		c.Draw(x, y, p.Dialog)
	}
	return c.String()
}

func (f Frame) drawBar(c *Canvas, g Geometry) {
	if g.Bar == 0 {
		return
	}
	c.Fill(0, g.Head, g.Bar, g.Foot-g.Head, Violet)
	for i, name := range Sections {
		y := g.First + i*g.Step
		if y >= g.Foot {
			break
		}
		num, label := C(Soft, string(rune('1'+i))), C(White, name)
		if f.Locked {
			label = C(Soft, name)
		}
		if i == f.Section {
			c.Fill(1, y, g.Bar-1-min(g.Bar/10, 1), 1, White)
			num, label = B(Violet, string(rune('1'+i))), B(Ink, name)
		}
		c.Draw(2, y, num)
		if g.Bar > 8 {
			c.Draw(5, y, label)
		}
	}
}

// KeyLine renders keys as far as they fit.
func KeyLine(keys []Key, w int) string {
	out, used := "", 0
	for _, k := range keys {
		n := Width(k.Key) + 1 + Width(k.Does)
		if used > 0 {
			n += 3
		}
		if used+n > w {
			break
		}
		if used > 0 {
			out += "   "
		}
		out += B(Soft, k.Key) + " " + C(Dim, k.Does)
		used += n
	}
	return out
}
