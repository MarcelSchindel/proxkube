package ui

import (
	"hash/fnv"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
)

// Server is one machine on the shelf.
type Server struct {
	Name, Sub string
	Apps      []string // names, drawn as coloured tiles on top
	Layer     string   // what is being installed on it
	Done      bool     // the layer is finished
	On        bool
}

// RackHeight is the number of lines of a rack.
const RackHeight = 7

// Rack draws the servers side by side on their shelf.
func Rack(w int, servers []Server) string {
	if len(servers) == 0 {
		return ""
	}
	n := min(len(servers), max(w/20, 1))
	c := NewCanvas(w, RackHeight, Violet)
	c.Fill(0, 5, w, 2, Deep)
	c.Draw(0, 4, lipgloss.NewStyle().Foreground(Soft).Background(Deep).Render(repeat("▀", w)))
	x := 0
	for i, bw := range Split(w, n, 0) {
		s := servers[i]
		sw := min(bw-4, 30)
		sx := x + (bw-sw)/2
		if s.Layer != "" {
			c.Fill(sx+2, 1, sw-4, 1, Ink)
			c.Draw(sx+3, 1, C(White, Cut(s.Layer, sw-8)))
			if s.Done {
				c.Draw(sx+sw-4, 1, B(Green, "✓"))
			}
		} else {
			drawApps(c, sx+1, sw-2, s.Apps)
		}
		c.Draw(sx, 2, C(serverTop, repeat("▄", sw)))
		c.Fill(sx, 3, sw, 1, Ink)
		c.Draw(sx+2, 3, C(serverDisk, strings.TrimSpace(repeat("▮ ", min(5, (sw-6)/2)))))
		led := serverDisk
		if s.On {
			led = Green
		}
		c.Draw(sx+sw-3, 3, C(led, "●"))
		name, sub := B(White, Cut(s.Name, bw-2)), C(Soft, Cut(s.Sub, bw-2))
		c.Draw(x+(bw-Width(name))/2, 5, name)
		c.Draw(x+(bw-Width(sub))/2, 6, sub)
		x += bw
	}
	if n < len(servers) {
		more := C(Soft, "+"+strconv.Itoa(len(servers)-n))
		c.Draw(w-Width(more)-1, 0, more)
	}
	return c.String()
}

// drawApps puts the apps on a server, in two rows if needed.
func drawApps(c *Canvas, x, w int, apps []string) {
	per := max((w+1)/4, 1)
	if len(apps) > 2*per {
		apps = append(apps[:2*per-1:2*per-1], "+")
	}
	for i, a := range apps {
		row, col := 1-i/per, i%per
		c.Draw(x+col*4, row, AppTile(a))
	}
}

var tileColors = []string{"#ff9a3c", "#5fe0a5", "#ff8fa3", "#b79bff", "#7cc7ff", "#ffd65c", "#ffffff", "#8be0e0"}

// AppTile is the small sign of an app: its first letter in its own colour.
func AppTile(name string) string {
	known := map[string]string{"traefik": "#37abc8", "grafana": "#ff9a3c", "monitoring": "#ff9a3c", "vaultwarden": "#ffffff", "paperless-ngx": "#5fe0a5", "immich": "#ff8fa3", "jellyfin": "#b79bff", "nextcloud": "#7cc7ff", "adguard-home": "#8be0a0", "longhorn": "#ffd65c"}
	col, ok := known[name]
	if !ok {
		h := fnv.New32a()
		_, _ = h.Write([]byte(name))
		col = tileColors[int(h.Sum32()%uint32(len(tileColors)))]
	}
	letter := "?"
	if r := []rune(name); len(r) > 0 {
		letter = strings.ToUpper(string(r[0]))
	}
	return lipgloss.NewStyle().Foreground(Ink).Background(lipgloss.Color(col)).Bold(true).Render(" " + letter + " ")
}
