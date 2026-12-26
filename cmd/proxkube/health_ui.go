package main

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	readypkg "github.com/MarcelSchindel/proxkube/internal/cluster/ready"
	"github.com/MarcelSchindel/proxkube/internal/tui"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

// ── result types ──────────────────────────────────────────────────────────────

type hStatus int

const (
	hOK hStatus = iota
	hWarn
	hFail
	hInfo
)

type hItem struct {
	label  string
	value  string
	tag    string // small muted tag shown after label (e.g. node role)
	status hStatus
	sub    bool // extra indent for detail rows
	bar    int  // -1 = no bar; 0-100 = percentage mini-bar
}

type hSection struct {
	title   string
	items   []hItem
	summary string // shown right-aligned in section header
	inline  bool   // render all items on a single line (etcd)
}

type hAddonItem struct {
	label string
	pods  string
	http  string
	url   string
	ok    bool
}

type hAddonCat struct {
	name  string
	items []hAddonItem
}

type healthData struct {
	clusterName string
	sections    []hSection
	addonCats   []hAddonCat
	hasAddons   bool
	hasDomain   bool
	allOK       bool
}

// ── model ─────────────────────────────────────────────────────────────────────

type healthSubState int

const (
	healthLoading healthSubState = iota
	healthViewing
)

type healthUIModel struct {
	cfg        runtimeConfig
	sub        healthSubState
	width      int
	height     int
	spinFrame  int
	data       healthData
	scroll     int
	err        error
	backToMenu bool
}

func newHealthUIModel(cfg runtimeConfig) healthUIModel {
	return healthUIModel{cfg: cfg, sub: healthLoading}
}

// ── message ───────────────────────────────────────────────────────────────────

type healthDataMsg struct {
	data healthData
	err  error
}

// ── commands ──────────────────────────────────────────────────────────────────

func (m healthUIModel) loadCmd() tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		data, err := gatherHealthData(cfg)
		return healthDataMsg{data: data, err: err}
	}
}

// ── data collection ───────────────────────────────────────────────────────────

func gatherHealthData(cfg runtimeConfig) (healthData, error) {
	client, err := newKubernetesClient(cfg)
	if err != nil {
		return healthData{clusterName: cfg.ClusterName, allOK: false}, err
	}
	restCfg, err := clientcmd.BuildConfigFromFlags("", cfg.KubeconfigPath)
	if err != nil {
		return healthData{clusterName: cfg.ClusterName, allOK: false}, err
	}
	// Health fans out ~20 parallel probes; client-go's default QPS=5/Burst=10
	// throttles them and logs "Waited before sending request" warnings. Raise
	// the client-side cap — serverside APF protects the apiserver anyway.
	restCfg.QPS = 50
	restCfg.Burst = 100
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	d := healthData{clusterName: cfg.ClusterName, allOK: true}

	d.sections = append(d.sections, healthAPIServerSection(ctx, restCfg.Host, &d))

	nodes, nodesSec := healthNodesSection(ctx, client, &d)
	d.sections = append(d.sections, nodesSec)

	d.sections = append(d.sections, healthPodsSection(ctx, client, &d))
	d.sections = append(d.sections, healthEtcdSection(ctx, cfg, client, &d))
	d.sections = append(d.sections, healthCertsSection(cfg, &d))

	if sec, ok := healthVolumesSection(cfg, &d); ok {
		d.sections = append(d.sections, sec)
	}

	if nodes != nil && len(nodes.Items) > 0 {
		d.sections = append(d.sections, healthDiskSection(nodes, &d))
	}

	if kyvernoInstalledNative(ctx, client) {
		d.sections = append(d.sections, healthKyvernoSection(ctx, restCfg, &d))
	}

	cats, hasAddons, hasDomain, addonOK := gatherAddonHealth(ctx, cfg, client)
	if !addonOK {
		d.allOK = false
	}
	d.addonCats = cats
	d.hasAddons = hasAddons
	d.hasDomain = hasDomain

	return d, nil
}

func healthAPIServerSection(ctx context.Context, host string, d *healthData) hSection {
	sec := hSection{title: "API Server"}
	if apiServerHealthy(ctx, host) {
		sec.items = []hItem{{label: "healthy", status: hOK, bar: -1}}
		sec.summary = "healthy"
	} else {
		sec.items = []hItem{{label: "NOT healthy", status: hFail, bar: -1}}
		sec.summary = "unreachable"
		d.allOK = false
	}
	return sec
}

func healthNodesSection(ctx context.Context, client *kubernetes.Clientset, d *healthData) (*corev1.NodeList, hSection) {
	sec := hSection{title: "Nodes"}
	nodes, err := client.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil || nodes == nil || len(nodes.Items) == 0 {
		sec.items = []hItem{{label: "Nodes not reachable", status: hFail, bar: -1}}
		d.allOK = false
		return nil, sec
	}
	sort.Slice(nodes.Items, func(i, j int) bool {
		return nodes.Items[i].Name < nodes.Items[j].Name
	})
	ready := 0
	seen, leaseErr := readypkg.Leases(ctx, client)
	for _, n := range nodes.Items {
		status := nodeReadyStatus(n)
		if status == "Ready" && leaseErr == nil && readypkg.Silent(n.Name, seen) {
			status = "not reporting"
		}
		st := hOK
		if status != "Ready" {
			st = hFail
			d.allOK = false
		} else {
			ready++
		}
		sec.items = append(sec.items, hItem{
			label:  n.Name,
			tag:    nodeRole(n),
			value:  status,
			status: st,
			bar:    -1,
		})
	}
	sec.summary = fmt.Sprintf("%d/%d Ready", ready, len(nodes.Items))
	return nodes, sec
}

func healthPodsSection(ctx context.Context, client *kubernetes.Clientset, d *healthData) hSection {
	sec := hSection{title: "Pods"}
	pods, err := client.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
	if err != nil {
		sec.items = []hItem{{label: "Pods not reachable", status: hFail, bar: -1}}
		d.allOK = false
		return sec
	}
	var bad []string
	for _, p := range pods.Items {
		phase := string(p.Status.Phase)
		if phase != "Running" && phase != "Succeeded" {
			bad = append(bad, fmt.Sprintf("%s/%s  %s", p.Namespace, p.Name, phase))
		}
	}
	if len(bad) == 0 {
		sec.items = []hItem{{label: "All pods Running / Completed", status: hOK, bar: -1}}
		sec.summary = fmt.Sprintf("%d healthy", len(pods.Items))
	} else {
		d.allOK = false
		sec.summary = fmt.Sprintf("%d issue(s)", len(bad))
		sec.items = append(sec.items, hItem{
			label: fmt.Sprintf("%d pod(s) with issues:", len(bad)), status: hFail, bar: -1,
		})
		for _, b := range bad {
			sec.items = append(sec.items, hItem{label: b, status: hFail, sub: true, bar: -1})
		}
	}
	if apps, err := readypkg.Workloads(ctx, client); err == nil && len(apps) > 0 {
		d.allOK = false
		sec.items = append(sec.items, hItem{label: "Apps without all their pods", value: strings.Join(apps, ", "), status: hFail, bar: -1})
	}
	if node := dnsOnOneNode(pods.Items); node != "" {
		sec.items = append(sec.items, hItem{
			label: "DNS runs on one node only", value: node + ", spread it with: kubectl -n kube-system rollout restart deployment/coredns", status: hWarn, bar: -1,
		})
	}
	return sec
}

// healthVolumesSection shows whether the Longhorn volumes have all their copies.
func healthVolumesSection(cfg runtimeConfig, d *healthData) (hSection, bool) {
	vols, err := readypkg.Volumes(func(args ...string) (string, error) { return kubectlRunTimeout(cfg, 15*time.Second, args...) })
	return volumesSection(vols, err, d)
}

func volumesSection(vols []readypkg.Volume, err error, d *healthData) (hSection, bool) {
	sec := hSection{title: "Volumes"}
	if err != nil {
		d.allOK = false
		sec.items = []hItem{{label: "Volumes could not be checked", status: hWarn, bar: -1}}
		return sec, true
	}
	if len(vols) == 0 {
		return sec, false
	}
	bad := 0
	for _, v := range vols {
		switch v.Robustness {
		case "healthy":
			continue
		case "faulted":
			sec.items = append(sec.items, hItem{label: v.Name, value: "faulted, no copy is usable", status: hFail, bar: -1})
		default:
			sec.items = append(sec.items, hItem{label: v.Name, value: "not all copies are there, Longhorn restores them", status: hWarn, bar: -1})
		}
		bad++
	}
	sec.summary = fmt.Sprintf("%d/%d complete", len(vols)-bad, len(vols))
	if bad == 0 {
		sec.items = []hItem{{label: "All volumes have all their copies", status: hOK, bar: -1}}
	} else {
		d.allOK = false
	}
	return sec, true
}

// dnsOnOneNode returns the node when all running CoreDNS pods share it although
// there are others: while it is down, no app finds another one.
func dnsOnOneNode(pods []corev1.Pod) string {
	node, count, others := "", 0, false
	for _, p := range pods {
		if p.Namespace != "kube-system" || p.Labels["k8s-app"] != "kube-dns" || p.Spec.NodeName == "" || p.Status.Phase != corev1.PodRunning {
			continue
		}
		if node != "" && p.Spec.NodeName != node {
			return ""
		}
		node = p.Spec.NodeName
		count++
	}
	for _, p := range pods {
		others = others || p.Spec.NodeName != "" && p.Spec.NodeName != node
	}
	if count < 2 || !others {
		return ""
	}
	return node
}

func healthEtcdSection(ctx context.Context, cfg runtimeConfig, client *kubernetes.Clientset, d *healthData) hSection {
	sec := hSection{title: "etcd", inline: true}
	etcdPods, _ := client.CoreV1().Pods("kube-system").List(ctx, metav1.ListOptions{
		LabelSelector: "component=etcd",
	})
	okCount := 0
	total := 0
	if etcdPods != nil {
		sort.Slice(etcdPods.Items, func(i, j int) bool {
			return etcdPods.Items[i].Name < etcdPods.Items[j].Name
		})
		prefix := fmt.Sprintf("etcd-%s-cp-", cfg.ClusterName)
		for _, p := range etcdPods.Items {
			label := p.Name
			if strings.HasPrefix(p.Name, prefix) {
				label = "CP-" + strings.TrimPrefix(p.Name, prefix)
			}
			st := hFail
			if p.Status.Phase == corev1.PodRunning && podReady(p) == "1/1" {
				st = hOK
				okCount++
			} else {
				d.allOK = false
			}
			sec.items = append(sec.items, hItem{label: label, status: st, bar: -1})
			total++
		}
	}
	if total == 0 {
		sec.items = []hItem{{label: "No etcd pods found", status: hFail, bar: -1}}
		sec.summary = "0/0"
		d.allOK = false
	} else {
		sec.summary = fmt.Sprintf("%d/%d running", okCount, total)
	}
	return sec
}

func healthCertsSection(cfg runtimeConfig, d *healthData) hSection {
	sec := hSection{title: "Certificates"}
	if days, _, certOK := k8sAPIServerCertExpiry(cfg); certOK {
		switch {
		case days < 7:
			sec.items = []hItem{{label: "apiserver cert", value: fmt.Sprintf("%dd — CRITICAL", days), status: hFail, bar: -1}}
			sec.summary = "CRITICAL"
			d.allOK = false
		case days < 30:
			sec.items = []hItem{{label: "apiserver cert", value: fmt.Sprintf("%dd  expiring soon", days), status: hWarn, bar: -1}}
			sec.summary = fmt.Sprintf("%dd", days)
		default:
			sec.items = []hItem{{label: "All valid", value: fmt.Sprintf("%dd remaining", days), status: hOK, bar: -1}}
			sec.summary = fmt.Sprintf("%dd remaining", days)
		}
	} else {
		sec.items = []hItem{{label: "Could not determine certificate expiry", status: hWarn, bar: -1}}
		sec.summary = "unknown"
	}
	return sec
}

func healthDiskSection(nodes *corev1.NodeList, d *healthData) hSection {
	sec := hSection{title: "Disk Usage"}
	maxPct := 0
	for _, n := range nodes.Items {
		capQ := n.Status.Capacity.StorageEphemeral()
		allocQ := n.Status.Allocatable.StorageEphemeral()
		if capQ == nil || allocQ == nil || capQ.Value() == 0 {
			sec.items = append(sec.items, hItem{label: n.Name, value: "? / ?", status: hInfo, bar: -1})
			continue
		}
		used := capQ.Value() - allocQ.Value()
		pct := int(float64(used) / float64(capQ.Value()) * 100)
		st := hOK
		if pct > 85 {
			st = hFail
			d.allOK = false
		} else if pct > 70 {
			st = hWarn
		}
		if pct > maxPct {
			maxPct = pct
		}
		val := fmt.Sprintf("%s / %s", humanSize(used), humanSize(capQ.Value()))
		sec.items = append(sec.items, hItem{label: n.Name, value: val, status: st, bar: pct})
	}
	sec.summary = fmt.Sprintf("max %d%%", maxPct)
	return sec
}

func healthKyvernoSection(ctx context.Context, restCfg *rest.Config, d *healthData) hSection {
	sec := hSection{title: "Kyverno Policies"}
	if p, f, w, rc, err := kyvernoSummary(ctx, restCfg); err == nil {
		switch {
		case rc == 0:
			sec.items = []hItem{{label: "No PolicyReports yet (scan pending)", status: hInfo, bar: -1}}
		case f > 0:
			sec.items = []hItem{{
				label:  fmt.Sprintf("%d violation(s)  %d passed · %d warned · %d reports", f, p, w, rc),
				status: hFail,
				bar:    -1,
			}}
			d.allOK = false
		case w > 0:
			sec.items = []hItem{{
				label:  fmt.Sprintf("%d warning(s)  %d passed · %d reports", w, p, rc),
				status: hWarn,
				bar:    -1,
			}}
		default:
			sec.items = []hItem{{
				label:  fmt.Sprintf("No violations  %d rules passed · %d reports", p, rc),
				status: hOK,
				bar:    -1,
			}}
		}
	}
	return sec
}

// ── update ────────────────────────────────────────────────────────────────────

// applyHealthScrollKey updates scroll state for navigation key presses.
// Returns (model, cmd, handled); if handled is true the caller should return immediately.
func (m healthUIModel) applyHealthScrollKey(key string) (healthUIModel, tea.Cmd, bool) {
	if key == "r" {
		m.sub = healthLoading
		m.scroll = 0
		return m, m.loadCmd(), true
	}
	inner := m.innerWidth()
	lines := m.buildLines(inner)
	total := len(lines)
	vis := m.visLines()
	maxScroll := total - vis
	if maxScroll < 0 {
		maxScroll = 0
	}
	switch key {
	case "up", "k":
		if m.scroll > 0 {
			m.scroll--
		}
	case "down", "j":
		if m.scroll < maxScroll {
			m.scroll++
		}
	case "g", "home":
		m.scroll = 0
	case "G", "end":
		m.scroll = maxScroll
	case "pgup":
		m.scroll -= vis
		if m.scroll < 0 {
			m.scroll = 0
		}
	case "pgdown":
		m.scroll += vis
		if m.scroll > maxScroll {
			m.scroll = maxScroll
		}
	}
	return m, nil, false
}

func (m healthUIModel) update(msg tea.Msg) (healthUIModel, tea.Cmd) {
	switch msg := msg.(type) {
	case menuTickMsg:
		m.spinFrame++
	case healthDataMsg:
		m.data = msg.data
		m.err = msg.err
		m.sub = healthViewing
		m.scroll = 0
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "q", "esc", "backspace":
			m.backToMenu = true
			return m, nil
		}
		if m.sub == healthLoading {
			return m, nil
		}
		var cmd tea.Cmd
		var handled bool
		m, cmd, handled = m.applyHealthScrollKey(msg.String())
		if handled {
			return m, cmd
		}
	}
	return m, nil
}

// ── styles ────────────────────────────────────────────────────────────────────

var (
	hlTitleSt  = lipgloss.NewStyle().Foreground(tui.ColorAccent).Bold(true)
	hlSectSt   = lipgloss.NewStyle().Foreground(tui.ColorAccentDim).Bold(true)
	hlOKSt     = lipgloss.NewStyle().Foreground(tui.ColorSuccess)
	hlWarnSt   = lipgloss.NewStyle().Foreground(tui.ColorWarn)
	hlFailSt   = lipgloss.NewStyle().Foreground(tui.ColorDanger)
	hlInfoSt   = lipgloss.NewStyle().Foreground(tui.ColorTextMuted)
	hlDivSt    = lipgloss.NewStyle().Foreground(tui.ColorAccentBold)
	hlLblSt    = lipgloss.NewStyle().Foreground(lipgloss.Color("#F3F4F6"))
	hlValSt    = lipgloss.NewStyle().Foreground(tui.ColorTextMuted)
	hlMutedSt  = lipgloss.NewStyle().Foreground(tui.ColorTextDimmer)
	hlHintSt   = lipgloss.NewStyle().Foreground(tui.ColorTextDimmest)
	hlColHdrSt = lipgloss.NewStyle().Foreground(tui.ColorTextDimmest)
)

func hlStatusStyle(s hStatus) lipgloss.Style {
	switch s {
	case hOK:
		return hlOKSt
	case hWarn:
		return hlWarnSt
	case hFail:
		return hlFailSt
	default:
		return hlInfoSt
	}
}

func hlStatusIcon(s hStatus) string {
	switch s {
	case hOK:
		return "✓"
	case hWarn:
		return "⚠"
	case hFail:
		return "✗"
	default:
		return "·"
	}
}

func hlHTTPCodeStyle(code string) lipgloss.Style {
	if code == "" || code == "—" {
		return hlValSt
	}
	// Non-numeric sentinel labels mean "addon is reachable via an exposure
	// path we don't probe directly" — both are healthy by construction.
	if code == "FwdAuth" || code == "tailnet" || code == "cron" {
		return hlOKSt
	}
	n := 0
	for _, r := range code {
		if r < '0' || r > '9' {
			return hlValSt
		}
		n = n*10 + int(r-'0')
	}
	switch {
	case n >= 200 && n < 300:
		return hlOKSt
	case n >= 300 && n < 400:
		return hlOKSt
	case n == 401 || n == 403:
		// auth-protected routes — 401/403 is a healthy "Traefik + auth are
		// working" response from a probe without credentials.
		return hlOKSt
	case n >= 400 && n < 500:
		return hlWarnSt
	case n >= 500:
		return hlFailSt
	}
	return hlInfoSt
}

// ── view helpers ──────────────────────────────────────────────────────────────

func (m healthUIModel) innerWidth() int {
	w := m.width - 4
	if w < 60 {
		w = 60
	}
	return w
}

func (m healthUIModel) visLines() int {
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

// hlSectionHeader renders "  ▸  Title ──── summary" with right-aligned summary.
func hlSectionHeader(title, summary string, inner int) string {
	prefix := hlDivSt.Render("▸") + "  " + hlSectSt.Render(title)
	if summary == "" {
		return "  " + prefix
	}
	summaryR := hlMutedSt.Render(summary)
	used := visW(prefix) + visW(summaryR) + 4
	dashes := inner - used
	if dashes < 1 {
		dashes = 1
	}
	fill := hlDivSt.Render(strings.Repeat("─", dashes))
	return "  " + prefix + "  " + fill + "  " + summaryR
}

// hlMiniBar renders a 10-char block bar for 0-100%.
func hlMiniBar(pct int, st lipgloss.Style) string {
	filled := pct / 10
	if filled > 10 {
		filled = 10
	}
	bar := st.Render(strings.Repeat("█", filled)) +
		hlMutedSt.Render(strings.Repeat("░", 10-filled))
	return bar + "  " + hlMutedSt.Render(fmt.Sprintf("%3d%%", pct))
}

// hlCoreSectionLines renders the items for a single core health section.
func hlCoreSectionLines(sec hSection, inner int) []string {
	var lines []string
	lines = append(lines, "")
	lines = append(lines, hlSectionHeader(sec.title, sec.summary, inner))

	if sec.inline {
		parts := make([]string, 0, len(sec.items))
		for _, item := range sec.items {
			st := hlStatusStyle(item.status)
			icon := st.Render(hlStatusIcon(item.status))
			parts = append(parts, icon+"  "+hlLblSt.Render(item.label))
		}
		lines = append(lines, "      "+strings.Join(parts, hlMutedSt.Render("  ·  ")))
		return lines
	}

	for _, item := range sec.items {
		st := hlStatusStyle(item.status)
		icon := st.Render(hlStatusIcon(item.status))
		indent := "    "
		if item.sub {
			indent = "        "
		}
		var row string
		switch {
		case item.bar >= 0:
			lbl := hlLblSt.Render(fmt.Sprintf("%-24s", item.label))
			val := hlValSt.Render(fmt.Sprintf("%-22s", item.value))
			row = indent + icon + "  " + lbl + "  " + val + "  " + hlMiniBar(item.bar, st)
		case item.value != "" && item.tag != "":
			lbl := hlLblSt.Render(fmt.Sprintf("%-24s", item.label))
			tag := hlMutedSt.Render(fmt.Sprintf("%-14s", item.tag))
			val := hlValSt.Render(item.value)
			row = indent + icon + "  " + lbl + "  " + tag + "  " + val
		case item.value != "":
			lbl := hlLblSt.Render(fmt.Sprintf("%-28s", item.label))
			val := hlValSt.Render(item.value)
			row = indent + icon + "  " + lbl + "  " + val
		default:
			row = indent + icon + "  " + hlLblSt.Render(item.label)
		}
		lines = append(lines, row)
	}
	return lines
}

// hlAddonCatLines renders one addon category's rows.
func hlAddonCatLines(cat hAddonCat, hasDomain bool, inner int) []string {
	var lines []string
	lines = append(lines, "")
	lines = append(lines, hlSectionHeader(cat.name, "", inner))
	if hasDomain {
		lines = append(lines, "     "+hlColHdrSt.Render(
			fmt.Sprintf("%-18s  %-6s  %-7s  %s", "ADDON", "PODS", "HTTP", "URL"),
		))
	} else {
		lines = append(lines, "     "+hlColHdrSt.Render(
			fmt.Sprintf("%-18s  %s", "ADDON", "PODS"),
		))
	}
	for _, a := range cat.items {
		icon := hlOKSt.Render("✓")
		if !a.ok {
			icon = hlFailSt.Render("✗")
		}
		http := a.http
		if http == "" {
			http = "—"
		}
		var row string
		if hasDomain {
			urlStr := truncate(a.url, 44)
			if urlStr == "" {
				urlStr = "—"
			}
			row = fmt.Sprintf("  %s  %s  %s  %s  %s",
				icon,
				hlLblSt.Render(fmt.Sprintf("%-18s", a.label)),
				hlValSt.Render(fmt.Sprintf("%-6s", a.pods)),
				hlHTTPCodeStyle(http).Render(fmt.Sprintf("%-7s", http)),
				hlMutedSt.Render(urlStr),
			)
		} else {
			row = fmt.Sprintf("  %s  %s  %s",
				icon,
				hlLblSt.Render(fmt.Sprintf("%-18s", a.label)),
				hlValSt.Render(a.pods),
			)
		}
		lines = append(lines, row)
	}
	return lines
}

func (m healthUIModel) buildLines(inner int) []string {
	var lines []string
	div := hlDivSt.Render(strings.Repeat("─", inner))

	// ── header ───────────────────────────────────────────────────────────────
	badge := hlOKSt.Bold(true).Render("✓  All checks passed")
	if !m.data.allOK {
		badge = hlFailSt.Bold(true).Render("✗  Issues detected")
	}
	titleR := hlTitleSt.Render("Cluster Health")
	clusterR := hlMutedSt.Render(m.data.clusterName)
	gap := inner - visW(titleR) - visW(clusterR) - visW(badge) - 4
	if gap < 1 {
		gap = 1
	}
	lines = append(lines, "")
	lines = append(lines,
		"  "+titleR+"  "+clusterR+strings.Repeat(" ", gap)+badge,
	)
	lines = append(lines, "  "+div)

	// ── core sections ────────────────────────────────────────────────────────
	for _, sec := range m.data.sections {
		lines = append(lines, hlCoreSectionLines(sec, inner)...)
	}

	// ── addon health ─────────────────────────────────────────────────────────
	if m.data.hasAddons {
		lines = append(lines, "")
		lines = append(lines, "  "+div)
		lines = append(lines, "  "+hlTitleSt.Render("Addon Health"))
		for _, cat := range m.data.addonCats {
			lines = append(lines, hlAddonCatLines(cat, m.data.hasDomain, inner)...)
		}
	}

	if m.err != nil {
		lines = append(lines, "")
		lines = append(lines, "  "+hlFailSt.Render("error: "+m.err.Error()))
	}

	lines = append(lines, "")
	return lines
}

// ── view ──────────────────────────────────────────────────────────────────────

func (m healthUIModel) view() string {
	h := m.height
	if h < 10 {
		h = 10
	}

	if m.sub == healthLoading {
		frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
		spin := hlOKSt.Render(frames[m.spinFrame%len(frames)])
		line := spin + "  " + hlLblSt.Render("Running health checks…")
		var sb strings.Builder
		for i := 0; i < h/2-1; i++ {
			sb.WriteByte('\n')
		}
		sb.WriteString("  " + line)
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

	// footer
	scrollInfo := hlMutedSt.Render(fmt.Sprintf("[%d/%d]", scroll+1, total))
	hint := hlHintSt.Render("↑↓ / j k  scroll    g G  top/end    PgUp PgDn    r  refresh    esc  back")
	hintGap := inner - visW(hint) - visW(scrollInfo) + 2
	if hintGap < 1 {
		hintGap = 1
	}
	sb.WriteString("\n")
	sb.WriteString("  " + hint + strings.Repeat(" ", hintGap) + scrollInfo + "\n")

	return sb.String()
}
