// Package ui draws the terminal interface: a frame like the one of the Windows
// app, and the parts its pages are made of. It knows nothing about clusters.
package ui

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

// Canvas is a grid of cells. Text that has no background of its own takes the
// one it is written on, so parts can be drawn on any surface.
type Canvas struct{ c *lipgloss.Canvas }

// NewCanvas returns an empty canvas. bg may be nil.
func NewCanvas(w, h int, bg color.Color) *Canvas {
	c := &Canvas{lipgloss.NewCanvas(max(w, 1), max(h, 1))}
	c.Fill(0, 0, w, h, bg)
	return c
}

// Fill clears an area and gives it a background.
func (c *Canvas) Fill(x, y, w, h int, bg color.Color) {
	for j := max(y, 0); j < min(y+h, c.c.Height()); j++ {
		for i := max(x, 0); i < min(x+w, c.c.Width()); i++ {
			c.c.SetCell(i, j, &uv.Cell{Content: " ", Width: 1, Style: uv.Style{Bg: bg}})
		}
	}
}

// Draw writes text, which may have several lines and styles. What does not fit
// is cut off.
func (c *Canvas) Draw(x, y int, text string) {
	lines := strings.Split(text, "\n")
	w := 0
	for _, l := range lines {
		w = max(w, lipgloss.Width(l))
	}
	w, h := min(w, c.c.Width()-x), min(len(lines), c.c.Height()-y)
	if w <= 0 || h <= 0 {
		return
	}
	src := lipgloss.NewCanvas(w, h)
	src.Compose(lipgloss.NewLayer(strings.Join(lines[:h], "\n")))
	for j := range h {
		if y+j < 0 {
			continue
		}
		for i := 0; i < w; i++ {
			if cell := src.CellAt(i, j); cell != nil && cell.Width > 0 && x+i >= 0 {
				i += c.put(x+i, y+j, cell.Clone()) - 1
			}
		}
	}
}

// put sets one cell, which may be two columns wide, and returns its width.
func (c *Canvas) put(x, y int, n *uv.Cell) int {
	if under := c.c.CellAt(x, y); n.Style.Bg == nil && under != nil {
		n.Style.Bg = under.Style.Bg
	}
	if n.Width > 1 && x+n.Width > c.c.Width() {
		n = &uv.Cell{Content: " ", Width: 1, Style: n.Style}
	}
	c.c.SetCell(x, y, n)
	return n.Width
}

// String renders the canvas, every line has the full width.
func (c *Canvas) String() string { return c.c.Render() }
