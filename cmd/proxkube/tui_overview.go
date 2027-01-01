package main

import (
	"context"
	"fmt"
	"image/color"
	"slices"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/MarcelSchindel/proxkube/internal/addon"
	"github.com/MarcelSchindel/proxkube/internal/advisor"
	"github.com/MarcelSchindel/proxkube/internal/apps"
	"github.com/MarcelSchindel/proxkube/internal/proxmox"
	"github.com/MarcelSchindel/proxkube/internal/ui"
)

// tui_overview.go – the first page: the servers, how full they are, and what
// needs attention.

// attention is one line under "Needs attention". action opens the page that helps.
type attention struct {
	state      ui.State
	what, note string
	action     string
}

type overviewData struct {
	servers     []ui.Server
	nodesReady  int
	nodes, pods int
	badPods     int
	version     string
	cpu, mem    float64 // 0…1 of all servers, -1: unknown
	vms         int
	pveErr      error
	kubeErr     error
	issues      []advisor.Issue
	stopped     map[string]string // VM that is off → server
	memPct      map[string]int    // VM → memory in use
}

// problems is what is worth a message when it appears.
func (d *overviewData) problems() []string {
	if d.kubeErr != nil {
		return []string{"Kubernetes does not answer"}
	}
	out := make([]string, len(d.issues))
	for i, x := range d.issues {
		out[i] = x.Title
	}
	return out
}

// overviewMsg brings the numbers, or later the results of the checks.
type overviewMsg struct {
	gen    int
	data   *overviewData
	checks []attention
}

type overviewModel struct {
	screenBase
	frame     int
	cfg       runtimeConfig
	cfgLoaded bool
	gen       int
	loading   bool
	checking  bool
	loaded    time.Time
	data      *overviewData
	checks    []attention
	cursor    int

	maintenance *maintenanceResult
}

func newOverview(cfg runtimeConfig, loaded bool) overviewModel {
	m := overviewModel{cfg: cfg, cfgLoaded: loaded}
	if loaded {
		m.maintenance = lastMaintenance(cfg)
	}
	return m
}

const overviewEvery = 30 * time.Second

func (m *overviewModel) load() tea.Cmd {
	if !m.cfgLoaded || m.loading {
		return nil
	}
	m.gen++
	m.loading = true
	gen, cfg := m.gen, m.cfg
	numbers := func() tea.Msg { return overviewMsg{gen: gen, data: gatherOverview(cfg)} }
	if m.checking || m.checks != nil && time.Since(m.loaded) < 5*time.Minute {
		return numbers
	}
	m.checking = true
	return tea.Batch(numbers, func() tea.Msg { return overviewMsg{gen: gen, checks: overviewChecks(cfg)} })
}

func (m *overviewModel) maybeReload() tea.Cmd {
	if m.data == nil || time.Since(m.loaded) < overviewEvery {
		return nil
	}
	return m.load()
}

// got takes the numbers over and returns the problems that are new.
func (m *overviewModel) got(msg overviewMsg) []string {
	var fresh []string
	if msg.data != nil {
		if m.data != nil {
			old := m.data.problems()
			for _, p := range msg.data.problems() {
				if !slices.Contains(old, p) {
					fresh = append(fresh, p)
				}
			}
		}
		m.data, m.loading, m.loaded = msg.data, false, time.Now()
	}
	if msg.checks != nil {
		m.checks, m.checking = msg.checks, false
	}
	return fresh
}

func (m *overviewModel) state() (string, color.Color) {
	switch {
	case m.data == nil:
		return "Connecting …", ui.Amber
	case m.data.kubeErr != nil && m.data.pveErr != nil:
		return "Not connected", ui.Red
	case m.data.kubeErr != nil:
		return "No cluster yet", ui.Amber
	}
	return "Connected", ui.Green
}

// key handles a key and returns the action of a page to open.
func (m *overviewModel) key(k string) (tea.Cmd, string) {
	list := m.attention()
	switch k {
	case "r":
		m.checks, m.checking = nil, false
		return m.load(), ""
	case "enter", "space":
		if m.cursor < len(list) {
			return nil, list[m.cursor].action
		}
	default:
		m.cursor = moveCursor(k, m.cursor, len(list), 5)
	}
	return nil, ""
}

// attention is everything that is worth a look, the worst first.
func (m *overviewModel) attention() []attention {
	if !m.cfgLoaded {
		return []attention{{ui.Warn, "There is no configuration yet", "create one to begin", "config"},
			{ui.Info, "Rented servers at Hetzner", "proxkube sets them up by itself", "hetzner-setup"}}
	}
	if m.data == nil {
		return nil
	}
	var out []attention
	d := m.data
	if d.pveErr != nil {
		out = append(out, attention{ui.Bad, "Proxmox does not answer", firstLineOf(d.pveErr), "doctor"})
	}
	if d.kubeErr != nil {
		out = append(out, attention{ui.Warn, "Kubernetes does not answer", "install the cluster, or check it", "doctor"},
			attention{ui.Info, "Install the cluster", "about 15 minutes", "install"})
		return out
	}
	for _, i := range d.issues {
		st := ui.Warn
		if i.Bad {
			st = ui.Bad
		}
		out = append(out, attention{st, i.Title, i.Namespace, "problems"})
	}
	if d.issues == nil && d.badPods > 0 {
		out = append(out, attention{ui.Warn, plural(d.badPods, "program") + " with problems", "", "pods"})
	}
	if r := m.maintenance; r != nil && !r.OK {
		out = append(out, attention{ui.Warn, "The last maintenance failed", "at “" + r.Failed + "”", "maintenance"})
	}
	return append(out, m.checks...)
}

func (m *overviewModel) page() ui.Page {
	p := ui.Page{Title: "Overview", Keys: []ui.Key{{Key: "1-7", Does: "page"}, keySelect, keyOpen, {Key: "ctrl+k", Does: "find"}, {Key: "?", Does: "keys"}, {Key: "q", Does: "quit"}}}
	if !m.cfgLoaded {
		p.Title, p.Sub = "Welcome", "Kubernetes for your Proxmox server"
		p.Body = ui.Rack(m.width, []ui.Server{{Name: "your server", Sub: versionString()}}) + "\n\n" + m.attentionCard(6)
		return p
	}
	d := m.data
	if d == nil {
		p.Body = ui.Loading(m.frame, "Looking at the cluster …")
		return p
	}
	p.Title = m.cfg.ClusterName
	parts := []string{plural(len(d.servers), "server"), plural(d.vms, "VM")}
	if d.version != "" {
		parts = append(parts, "Kubernetes "+d.version)
	}
	p.Sub = strings.Join(parts, " · ")
	if m.loading {
		p.Right = ui.Spin(m.frame)
	}
	roomy := m.height >= 22
	var blocks []string
	if len(d.servers) > 0 {
		blocks = append(blocks, ui.Rack(m.width, d.servers))
	}
	share := func(v float64) string {
		if v < 0 {
			return "–"
		}
		return ui.Percent(v)
	}
	nodeColor, podColor := ui.Green, ui.Green
	if d.nodesReady < d.nodes {
		nodeColor = ui.Red
	}
	if d.badPods > 0 {
		podColor = ui.Amber
	}
	if d.kubeErr == nil || m.height >= 16 {
		blocks = append(blocks, ui.Tiles(m.width, !roomy,
			ui.Tile{Label: "Nodes ready", Value: fmt.Sprintf("%d/%d", d.nodesReady, d.nodes), Bar: ratio(d.nodesReady, d.nodes), Color: nodeColor},
			ui.Tile{Label: "Pods", Value: fmt.Sprint(d.pods), Bar: ratio(d.pods-d.badPods, d.pods), Color: podColor},
			ui.Tile{Label: "CPU", Value: share(d.cpu), Bar: d.cpu, Color: ui.Load(int(d.cpu * 100))},
			ui.Tile{Label: "Memory", Value: share(d.mem), Bar: d.mem, Color: ui.Load(int(d.mem * 100))}))
	}
	sep := "\n"
	if roomy {
		sep = "\n\n"
		// the cards have their own edge, one empty line less is enough
	}
	body := strings.Join(blocks, sep)
	used := strings.Count(body, "\n") + 1 + strings.Count(sep, "\n")
	p.Body = body + sep + m.attentionCard(max(m.height-used, 4))
	return p
}

// attentionCard draws the list into h lines.
func (m *overviewModel) attentionCard(h int) string {
	list := m.attention()
	title, edge := "Needs attention", ui.Amber
	rows := max(h-2, 1)
	w := m.width - 4
	var lines []string
	for i, a := range list {
		mark, style := "  ", ui.C(ui.Text, a.what)
		if i == m.cursor {
			mark, style = ui.C(ui.Soft, "▌ "), ui.B(ui.White, a.what)
		}
		note := ui.C(ui.Dim, a.note)
		if i == m.cursor && a.action != "" {
			note += "  " + ui.B(ui.Soft, "⏎")
		}
		lw := min(max(w/2-4, 24), 44)
		if a.note == "" {
			lw = max(lw, min(ui.Width(a.what), w-10))
		}
		lines = append(lines, mark+ui.Dot(a.state)+"  "+ui.Pad(style, lw)+"  "+note)
	}
	switch {
	case len(list) == 0 && m.checking:
		title, edge = "Checking", ui.Soft
		lines = []string{ui.Spin(m.frame) + "  " + ui.C(ui.Dim, "Health, security and backups …")}
	case len(list) == 0:
		title, edge = "Everything is fine", ui.Green
		lines = []string{ui.Dot(ui.OK) + "  " + ui.C(ui.Text, "Nothing needs your attention")}
	case m.checking && len(lines) < rows:
		lines = append(lines, "  "+ui.Spin(m.frame)+"  "+ui.C(ui.Dim, "Still checking …"))
	}
	body := ui.Scroll(lines, ui.Keep(m.cursor, 0, rows, len(lines)), w, rows)
	return ui.CardIn(m.width, ui.Line, edge, title, body)
}

func ratio(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return float64(a) / float64(b)
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

func firstLineOf(err error) string {
	l, _, _ := strings.Cut(strings.TrimSpace(err.Error()), "\n")
	return l
}

// ── data ──────────────────────────────────────────────────────────────────────

func gatherOverview(cfg runtimeConfig) *overviewData {
	d := &overviewData{cpu: -1, mem: -1, stopped: map[string]string{}, memPct: map[string]int{}}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	hostOf := map[string]string{} // VM → server
	var nodes []corev1.Node
	var pods []corev1.Pod
	var wg sync.WaitGroup
	wg.Go(func() { d.pveErr = overviewServers(ctx, cfg, d, hostOf) })
	wg.Go(func() { nodes, pods, d.kubeErr = overviewKube(ctx, cfg) })
	wg.Wait()

	d.nodes, d.pods = len(nodes), len(pods)
	for _, n := range nodes {
		if nodeReadyStatus(n) == "Ready" {
			d.nodesReady++
		}
		d.version = n.Status.NodeInfo.KubeletVersion
	}
	for _, p := range pods {
		if podHasProblem(p) {
			d.badPods++
		}
	}
	placeApps(d.servers, hostOf, pods)
	if d.kubeErr == nil {
		d.issues = advisor.Analyze(advisor.State{Nodes: nodes, Pods: pods, Stopped: d.stopped, MemPct: d.memPct, Now: time.Now()})
	}
	return d
}

func overviewServers(ctx context.Context, cfg runtimeConfig, d *overviewData, hostOf map[string]string) error {
	pc, err := newProxmoxClient(cfg)
	if err != nil {
		return err
	}
	list, err := pc.ListNodes(ctx)
	if err != nil {
		return err
	}
	slices.SortFunc(list, func(a, b proxmox.NodeStatus) int { return strings.Compare(a.Node, b.Node) })
	var cpu, cores, mem, maxMem float64
	for _, n := range list {
		s := ui.Server{Name: n.Node, On: n.Status == "online", Sub: "offline"}
		if s.On {
			s.Sub = fmt.Sprintf("CPU %d %%  RAM %d %%", int(n.CPU*100+.5), int(ratio(int(n.Mem>>20), int(n.MaxMem>>20))*100+.5))
			cpu, cores = cpu+n.CPU*float64(n.MaxCPU), cores+float64(n.MaxCPU)
			mem, maxMem = mem+float64(n.Mem), maxMem+float64(n.MaxMem)
			vms, _ := pc.ListQemuVMs(ctx, n.Node)
			for _, vm := range vms {
				if strings.HasPrefix(vm.Name, cfg.ClusterName+"-") && vm.Template == 0 {
					hostOf[vm.Name] = n.Node
					d.addVM(vm, n.Node)
					d.vms++
				}
			}
		}
		d.servers = append(d.servers, s)
	}
	if cores > 0 && maxMem > 0 {
		d.cpu, d.mem = cpu/cores, mem/maxMem
	}
	return nil
}

func (d *overviewData) addVM(vm proxmox.VMStatus, host string) {
	if vm.Status == "stopped" {
		d.stopped[vm.Name] = host
	} else if vm.MaxMem > 0 {
		d.memPct[vm.Name] = int(vm.Mem * 100 / vm.MaxMem)
	}
}

func overviewKube(ctx context.Context, cfg runtimeConfig) ([]corev1.Node, []corev1.Pod, error) {
	client, err := newKubernetesClient(cfg)
	if err != nil {
		return nil, nil, err
	}
	nodes, err := client.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, nil, err
	}
	pods, err := client.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, nil, err
	}
	return nodes.Items, pods.Items, nil
}

func podHasProblem(p corev1.Pod) bool {
	switch p.Status.Phase {
	case corev1.PodSucceeded:
		return false
	case corev1.PodRunning:
		for _, c := range p.Status.ContainerStatuses {
			if c.State.Waiting != nil && c.State.Waiting.Reason != "ContainerCreating" {
				return true
			}
		}
		return false
	}
	return time.Since(p.CreationTimestamp.Time) > 2*time.Minute
}

// placeApps puts every app onto the server one of its pods runs on.
func placeApps(servers []ui.Server, hostOf map[string]string, pods []corev1.Pod) {
	names := map[string]string{} // namespace → app
	for _, a := range apps.Catalog() {
		names[a.Name] = a.Name
	}
	for _, a := range addon.Registry {
		if a.DomainPrefix != "" && a.HelmNamespace != "" {
			names[a.HelmNamespace] = a.Name
		}
	}
	seen := map[string]bool{}
	for _, p := range pods {
		app, host := names[p.Namespace], hostOf[p.Spec.NodeName]
		if app == "" || host == "" || p.Status.Phase != corev1.PodRunning || seen[app] {
			continue
		}
		for i := range servers {
			if servers[i].Name == host {
				seen[app] = true
				servers[i].Apps = append(servers[i].Apps, app)
			}
		}
	}
	for i := range servers {
		slices.Sort(servers[i].Apps)
	}
}

// overviewChecks runs the health and the security check and keeps what is not fine.
func overviewChecks(cfg runtimeConfig) []attention {
	var health, security []attention
	var wg sync.WaitGroup
	wg.Go(func() {
		if d, err := gatherHealthData(cfg); err == nil {
			health = attentionFrom(d.sections, "health")
		}
	})
	wg.Go(func() {
		if d, err := gatherSecurityData(cfg); err == nil {
			security = attentionFrom(d.sections, "security")
		}
	})
	wg.Wait()
	out := append(make([]attention, 0, len(health)+len(security)), health...)
	out = append(out, security...)
	slices.SortStableFunc(out, func(a, b attention) int { return int(b.state) - int(a.state) })
	return out
}

func attentionFrom(sections []hSection, action string) []attention {
	var out []attention
	for _, sec := range sections {
		for _, it := range sec.items {
			if it.sub || it.status != hWarn && it.status != hFail || sec.title == "Pods" && strings.HasSuffix(it.label, ":") { // the last one is already counted
				continue
			}
			a := attention{state: ui.Warn, what: it.label, note: it.value, action: action}
			if it.status == hFail {
				a.state = ui.Bad
			}
			if sec.title == "Backup Posture" {
				a.action = "schedule"
				if strings.Contains(it.label, "the apps") {
					a.action = "app-backup"
				}
			}
			out = append(out, a)
		}
	}
	return out
}
