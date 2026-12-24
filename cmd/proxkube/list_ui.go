package main

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// ── data types ────────────────────────────────────────────────────────────────

type clusterEntry struct {
	name   string
	fields []string
	err    string
}

type listData struct {
	clusters      []clusterEntry
	dir           string
	kubeconfigs   []string
	hostReachable bool
	hostLabel     string
}

// ── model ─────────────────────────────────────────────────────────────────────

type listSubState int

const (
	listLoading listSubState = iota
	listViewing
)

type listUIModel struct {
	cfg        runtimeConfig
	sub        listSubState
	width      int
	height     int
	spinFrame  int
	data       listData
	scroll     int
	err        error
	backToMenu bool
}

func newListUIModel(cfg runtimeConfig) listUIModel {
	return listUIModel{cfg: cfg, sub: listLoading}
}

// ── message ───────────────────────────────────────────────────────────────────

type listDataMsg struct {
	data listData
	err  error
}

// ── command ───────────────────────────────────────────────────────────────────

func (m listUIModel) loadCmd() tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		data, err := gatherListData(cfg)
		return listDataMsg{data: data, err: err}
	}
}

// ── data collection ───────────────────────────────────────────────────────────

func gatherListData(cfg runtimeConfig) (listData, error) {
	d := listData{dir: cfg.LogDir}

	pattern := filepath.Join(cfg.LogDir, "*-inventory.yaml")
	invs, _ := filepath.Glob(pattern)
	sort.Strings(invs)

	for _, inv := range invs {
		name := strings.TrimSuffix(filepath.Base(inv), "-inventory.yaml")
		entry := clusterEntry{name: name}
		lines, err := extractInventorySummary(inv)
		if err != nil {
			entry.err = err.Error()
		} else {
			entry.fields = lines
		}
		d.clusters = append(d.clusters, entry)
	}

	if cfg.KubectlOnProxmox {
		d.hostLabel = cfg.ProxmoxHost
		out, err := pveSSH(cfg, "ls /root/.kube/config-* 2>/dev/null")
		if err == nil {
			for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
				line = strings.TrimSpace(line)
				if line != "" {
					d.kubeconfigs = append(d.kubeconfigs, filepath.Base(line))
				}
			}
			d.hostReachable = true
		}
	}

	return d, nil
}

// ── update ────────────────────────────────────────────────────────────────────

func (m listUIModel) update(msg tea.Msg) (listUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case menuTickMsg:
		m.spinFrame++
	case listDataMsg:
		m.data = msg.data
		m.err = msg.err
		m.sub = listViewing
		m.scroll = 0
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "q", "esc", "backspace":
			m.backToMenu = true
			return m, nil
		}
		if m.sub == listLoading {
			return m, nil
		}
		lines := m.buildLines(m.innerWidth())
		m.scroll = applyScrollKey(msg.String(), m.scroll, len(lines), m.visLines())
	}
	return m, nil
}

// ── view helpers ──────────────────────────────────────────────────────────────

func (m listUIModel) innerWidth() int {
	w := m.width - 4
	if w < 60 {
		w = 60
	}
	return w
}

func (m listUIModel) visLines() int {
	h := m.height
	if h < 10 {
		h = 10
	}
	v := h - 5
	if v < 1 {
		v = 1
	}
	return v
}

// ── build lines ───────────────────────────────────────────────────────────────

// clusterLines renders one known cluster: name (highlighted if active), error, fields.
func (m listUIModel) clusterLines(c clusterEntry) []string {
	lines := []string{""}
	bullet := hlSectSt.Render("●")
	nameSt := hlLblSt.Bold(true)
	if c.name == m.cfg.ClusterName {
		bullet = hlOKSt.Render("●")
		nameSt = hlOKSt.Bold(true)
	}
	lines = append(lines, "  "+bullet+"  "+nameSt.Render(c.name))
	if c.err != "" {
		lines = append(lines, "      "+hlFailSt.Render("error: "+c.err))
	}
	for _, f := range c.fields {
		if k, v, ok := strings.Cut(f, ":"); ok {
			lines = append(lines, "      "+hlColHdrSt.Render(k+":")+hlValSt.Render(v))
		} else {
			lines = append(lines, "      "+hlValSt.Render(f))
		}
	}
	return lines
}

func (m listUIModel) buildLines(inner int) []string {
	var lines []string
	div := hlDivSt.Render(strings.Repeat("─", inner))
	d := m.data

	lines = append(lines, "")
	count := hlMutedSt.Render(fmt.Sprintf("%d cluster(s)", len(d.clusters)))
	titleR := hlTitleSt.Render("Known Clusters")
	gap := inner - visW(titleR) - visW(count) - 2
	if gap < 1 {
		gap = 1
	}
	lines = append(lines, "  "+titleR+strings.Repeat(" ", gap)+count)
	lines = append(lines, "  "+div)

	if len(d.clusters) == 0 {
		lines = append(lines, "")
		lines = append(lines, "    "+hlInfoSt.Render("No cluster inventories found in "+d.dir))
	} else {
		for _, c := range d.clusters {
			lines = append(lines, m.clusterLines(c)...)
		}
	}

	if d.hostLabel != "" {
		lines = append(lines, "")
		lines = append(lines, "  "+hlSectSt.Render("Kubeconfigs on Proxmox")+"  "+hlMutedSt.Render(d.hostLabel))
		switch {
		case !d.hostReachable:
			lines = append(lines, "      "+hlWarnSt.Render("·  not reachable"))
		case len(d.kubeconfigs) == 0:
			lines = append(lines, "      "+hlInfoSt.Render("·  none found"))
		default:
			for _, kc := range d.kubeconfigs {
				lines = append(lines, "      "+hlValSt.Render(kc))
			}
		}
	}

	lines = append(lines, "")
	lines = append(lines, "  "+hlMutedSt.Render("Inventory dir: "+d.dir))
	lines = append(lines, "")
	return lines
}

// ── view ──────────────────────────────────────────────────────────────────────

func (m listUIModel) view() string {
	h := m.height
	if h < 10 {
		h = 10
	}

	if m.sub == listLoading {
		frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
		spin := hlOKSt.Render(frames[m.spinFrame%len(frames)])
		var sb strings.Builder
		for i := 0; i < h/2-1; i++ {
			sb.WriteByte('\n')
		}
		sb.WriteString("  " + spin + "  " + hlLblSt.Render("Loading clusters…"))
		return sb.String()
	}

	inner := m.innerWidth()
	lines := m.buildLines(inner)
	total := len(lines)
	vis := m.visLines()
	maxScroll := total - vis
	if maxScroll < 0 {
		maxScroll = 0
	}
	scroll := m.scroll
	if scroll > maxScroll {
		scroll = maxScroll
	}
	end := scroll + vis
	if end > total {
		end = total
	}

	var sb strings.Builder
	sb.WriteByte('\n')
	for _, line := range lines[scroll:end] {
		sb.WriteString(line + "\n")
	}
	for i := end - scroll; i < vis; i++ {
		sb.WriteByte('\n')
	}

	scrollInfo := hlMutedSt.Render(fmt.Sprintf("[%d/%d]", scroll+1, total))
	hint := hlHintSt.Render("↑↓ / j k  scroll    g G  top/end    esc  back")
	hintGap := inner - visW(hint) - visW(scrollInfo) + 2
	if hintGap < 1 {
		hintGap = 1
	}
	sb.WriteString("\n")
	sb.WriteString("  " + hint + strings.Repeat(" ", hintGap) + scrollInfo + "\n")
	return sb.String()
}
