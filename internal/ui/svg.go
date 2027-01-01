package ui

import (
	"fmt"
	"html"
	"image/color"
	"strings"
)

// SVG draws styled text as a picture, w columns wide.
func SVG(text string, w int) string {
	const cw, ch, pad = 9.0, 20.0, 24.0
	h := strings.Count(text, "\n") + 1
	c := NewCanvas(w, h, Back)
	c.Draw(0, 0, text)
	hex := func(x color.Color, or color.Color) string {
		if x == nil {
			x = or
		}
		r, g, b, _ := x.RGBA()
		return fmt.Sprintf("#%02x%02x%02x", r>>8, g>>8, b>>8)
	}
	var out strings.Builder
	W, H := float64(w)*cw+2*pad, float64(h)*ch+2*pad
	fmt.Fprintf(&out, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %.0f %.0f" width="%.0f" height="%.0f" font-family="ui-monospace,Menlo,Consolas,'DejaVu Sans Mono',monospace" font-size="15">`+"\n", W, H, W, H)
	back := hex(Back, nil)
	fmt.Fprintf(&out, `<rect width="100%%" height="100%%" fill="%s"/>`+"\n", back)
	for y := range h {
		top := pad + float64(y)*ch
		for x := 0; x < w; x++ {
			cell := c.c.CellAt(x, y)
			if cell == nil || cell.Width == 0 {
				continue
			}
			fg, bg := hex(cell.Style.Fg, Text), hex(cell.Style.Bg, Back)
			left, width := pad+float64(x)*cw, float64(cell.Width)*cw
			if bg != back {
				fmt.Fprintf(&out, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" fill="%s"/>`, left, top, width+.4, ch+.4, bg)
			}
			if s := blocks[cell.Content]; s != (block{}) { // fonts leave gaps between these
				fmt.Fprintf(&out, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" fill="%s"/>`, left+s.x*cw, top+s.y*ch, s.w*cw+.3, s.h*ch+.3, fg)
			} else if strings.TrimSpace(cell.Content) != "" {
				bold := ""
				if cell.Style.Attrs&1 != 0 {
					bold = ` font-weight="700"`
				}
				fmt.Fprintf(&out, `<text x="%.1f" y="%.1f" fill="%s"%s>%s</text>`, left, top+ch*.74, fg, bold, html.EscapeString(cell.Content))
			}
		}
		out.WriteString("\n")
	}
	out.WriteString("</svg>\n")
	return out.String()
}

type block struct{ x, y, w, h float64 }

var blocks = map[string]block{"█": {0, 0, 1, 1}, "▀": {0, 0, 1, .5}, "▄": {0, .5, 1, .5}, "▌": {0, 0, .5, 1}, "▐": {.5, 0, .5, 1},
	"─": {0, .47, 1, .06}, "━": {0, .44, 1, .12}, "│": {.45, 0, .12, 1}, "▁": {0, .875, 1, .125}, "▔": {0, 0, 1, .125}, "▏": {0, 0, .125, 1}, "▕": {.875, 0, .125, 1}}
