package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/ha"
	installpkg "github.com/MarcelSchindel/proxkube/internal/install"
	upgradepkg "github.com/MarcelSchindel/proxkube/internal/lifecycle/upgrade"
	"github.com/MarcelSchindel/proxkube/internal/proxmox"
	"github.com/MarcelSchindel/proxkube/internal/ui"
)

// pages_cluster.go – the section Cluster.

func whole(s string) string {
	if n, err := strconv.Atoi(s); err != nil || n < 1 {
		return "Please enter a number from 1"
	}
	return ""
}

// ── set up and delete ─────────────────────────────────────────────────────────

func planText(cfg runtimeConfig) string {
	byHost := map[string][]string{}
	var hosts []string
	for _, p := range installpkg.BuildVMPlan(cfg) {
		if byHost[p.Node] == nil {
			hosts = append(hosts, p.Node)
		}
		byHost[p.Node] = append(byHost[p.Node], strings.TrimPrefix(p.Name, cfg.ClusterName+"-"))
	}
	var out []string
	for _, h := range hosts {
		out = append(out, h+":  "+strings.Join(byHost[h], ", "))
	}
	return strings.Join(out, "\n")
}

func openInstall(cfg runtimeConfig, path string) (screen, tea.Cmd) {
	return job(jobSpec{title: "Install " + cfg.ClusterName, args: []string{"install"},
		ask:  "These VMs are created:\n\n" + planText(cfg) + "\n\nThis takes about 15 minutes. If something goes wrong, the new VMs are removed again and you can start it once more. VMs that are already there are never touched.",
		done: "Next: Apps → Add-ons"})(cfg, path)
}

func openReinstall(cfg runtimeConfig, path string) (screen, tea.Cmd) {
	return job(jobSpec{title: "Install " + cfg.ClusterName + " from scratch", args: []string{"install", "--reinstall"}, danger: true, word: cfg.ClusterName,
		ask: "The cluster is deleted with everything in it, all apps and all their data, and then set up again."})(cfg, path)
}

func openDestroy(cfg runtimeConfig, path string) (screen, tea.Cmd) {
	ask := "All VMs of the cluster are deleted with all data, and its DNS records, Tailscale devices and your access to it. This cannot be undone."
	if note := hetznerCostNote(cfg); note != "" {
		ask += "\n\n" + note
	}
	return job(jobSpec{title: "Delete " + cfg.ClusterName, args: []string{"destroy"}, stdin: cfg.ClusterName + "\n", danger: true, word: cfg.ClusterName, ask: ask})(cfg, path)
}

var openDoctor = report("Check before the setup", "Looking at Proxmox, storage, addresses and DNS …", func(cfg runtimeConfig, _ string) (reportData, error) {
	d, err := gatherDoctorData(cfg)
	return reportData{sub: "Can " + cfg.ClusterName + " be installed like this?", right: verdict(d.sections),
		draw: func(w int) []string { return checkCards(d.sections, w) }}, err
})

// ── nodes ─────────────────────────────────────────────────────────────────────

var openNodes = browse("Nodes", "Looking for the nodes …", func(cfg runtimeConfig, _ string) (browserData, error) {
	nodes, err := allNodeInfos(cfg)
	if err != nil {
		return browserData{}, err
	}
	sizes := map[string]vmResizeNodeInfo{}
	if vms, err := gatherVMResizeNodes(cfg); err == nil {
		for _, v := range vms {
			sizes[v.name] = v
		}
	}
	d := browserData{sub: plural(len(nodes), "node"), empty: "No nodes",
		columns: []ui.Column{{Title: "Name"}, {Title: "State"}, {Title: "Role", Drop: 2}, {Title: "Server", Drop: 1}, {Title: "Cores", Right: true, Drop: 3}, {Title: "Memory", Right: true}, {Title: "Version", Drop: 4}},
		actions: []rowAction{
			{key: "a", label: "add workers", do: func() tea.Cmd { return open("add", addWorkersForm) }},
			{key: "j", label: "add a device", do: func() tea.Cmd { return open("join", joinForm) }},
			{key: "o", label: "left-over VMs", do: func() tea.Cmd { return open("orphans", openOrphans) }},
		}}
	for _, n := range nodes {
		v, isVM := sizes[n.Name]
		ready := n.Status == "Ready"
		state := ui.Dot(ui.OK) + " " + ui.C(ui.Text, "ready")
		switch {
		case !ready:
			state = ui.Dot(ui.Bad) + " " + ui.C(ui.Red, "does not answer")
		case n.Cordoned:
			state = ui.Dot(ui.Warn) + " " + ui.C(ui.Amber, "closed for new apps")
		}
		row := browserRow{cells: []string{n.Name, state, n.Role, v.pveNode, "", "", n.Version}}
		if isVM {
			row.cells[4], row.cells[5] = strconv.Itoa(v.cores), fmt.Sprintf("%.1f GB", float64(v.memory)/1024)
			row.actions = append(row.actions, rowAction{label: "Change cores and memory", note: "restarts the VM", do: func() tea.Cmd { return open("resize", resizeForm(v)) }})
		}
		row.actions = append(row.actions, nodeActions(n, ready)...)
		d.rows = append(d.rows, row)
	}
	return d, nil
})

func nodeActions(n nodeMaintenanceInfo, ready bool) []rowAction {
	node := func(title, ask, action string) func() tea.Cmd {
		return func() tea.Cmd {
			return openJob(jobSpec{title: title, ask: ask, args: []string{"node", action, n.Name}})
		}
	}
	var out []rowAction
	if n.Cordoned {
		out = append(out, rowAction{label: "Open for new apps", note: "uncordon", do: node("Open "+n.Name, "", "uncordon")})
	} else {
		out = append(out, rowAction{label: "Close for new apps", note: "cordon, running ones stay", do: node("Close "+n.Name, "", "cordon")},
			rowAction{label: "Move all apps away", note: "drain, for work on the node", do: node("Empty "+n.Name, "All apps move from "+n.Name+" to other nodes, and no new ones start there until you open it again.", "drain")})
	}
	if n.Role == "worker" {
		spec := jobSpec{title: "Remove " + n.Name, args: []string{"scale", "remove", n.Name}, word: n.Name, danger: true, snap: "remove",
			ask: "proxkube first copies the data to other nodes and moves the apps. Then the worker leaves the cluster and its VM is deleted. If something does not work, the worker stays."}
		if !ready {
			spec.args, spec.snap = append(spec.args, "--force"), ""
			spec.ask = "This worker no longer answers, so proxkube cannot empty it. Data that is stored only on it is lost. Remove it only if it will not come back."
		}
		out = append(out, rowAction{label: "Remove from the cluster", note: "deletes the VM", danger: true, do: func() tea.Cmd { return openJob(spec) }})
	}
	return out
}

var addWorkersForm = form("Add workers", "More room, and somewhere to go when one fails", "The new VMs get the size from the configuration. This takes a few minutes for each.", "Add",
	[]field{{label: "How many", value: "1", need: true, check: whole}}, func(v []string) tea.Cmd {
		return openJob(jobSpec{title: "Add workers", args: []string{"scale", "add", v[0]}})
	})

var joinForm = form("Add another device", "A mini PC or a Raspberry Pi as a worker", "It needs Ubuntu or Debian, your SSH key and sudo without a password.", "Add it",
	[]field{{label: "Address", note: "IP address of the device", need: true, check: notFlag},
		{label: "User", note: "for SSH", value: "ubuntu", need: true, check: notFlag},
		{label: "Name", note: "what it is called in the cluster", need: true, check: nodeName},
		{label: "Takes part in", note: "a third vote helps with two servers", value: "apps only", options: []string{"apps only", "control (third vote)"}}},
	func(v []string) tea.Cmd {
		args := []string{"node-join", "--host", v[0], "--user", v[1], "--name", v[2]}
		if strings.HasPrefix(v[3], "control") {
			args = append(args, "--control-plane")
		}
		return openJob(jobSpec{title: "Add " + v[2], args: args})
	})

func notFlag(s string) string {
	if strings.HasPrefix(s, "-") || strings.ContainsAny(s, " \t;|&$`'\"") {
		return "That does not look right"
	}
	return ""
}

func nodeName(s string) string {
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return "Only a-z, 0-9 and -"
		}
	}
	return notFlag(s)
}

func resizeForm(v vmResizeNodeInfo) openFunc {
	return form("Size of "+v.name, fmt.Sprintf("now %d cores and %d MB", v.cores, v.memory), "The VM restarts. Its apps move to other nodes for that time.", "Change",
		[]field{{label: "Cores", value: strconv.Itoa(v.cores), need: true, check: whole}, {label: "Memory in MB", value: strconv.Itoa(v.memory), need: true, check: whole}},
		func(n []string) tea.Cmd {
			return openJob(jobSpec{title: "Change " + v.name, args: []string{"vm-resize", v.name, "--memory", n[1], "--cores", n[0]}, snap: "resize",
				ask: fmt.Sprintf("%s gets %s cores and %s MB memory and restarts.", v.name, n[0], n[1])})
		})
}

var openOrphans = browse("Left-over VMs", "Comparing Proxmox with Kubernetes …", func(cfg runtimeConfig, _ string) (browserData, error) {
	list, err := findOrphanVMs(cfg)
	if err != nil {
		return browserData{}, err
	}
	d := browserData{empty: "None: every VM of the cluster is one of its nodes.", columns: []ui.Column{{Title: "VM"}, {Title: "Number"}, {Title: "Server"}},
		notice: "These VMs have the name of the cluster, but Kubernetes does not know them. They are left over from a setup that stopped."}
	var names []string
	for _, o := range list {
		names = append(names, o.Name)
		d.rows = append(d.rows, browserRow{cells: []string{o.Name, strconv.Itoa(o.VMID), o.Node}})
	}
	if len(list) > 0 {
		d.actions = []rowAction{{key: "d", label: "delete all", do: func() tea.Cmd {
			return openJob(jobSpec{title: "Delete left-over VMs", args: []string{"scale", "prune", "--yes"}, danger: true, word: "delete", ask: "These VMs are deleted: " + strings.Join(names, ", ")})
		}}}
	}
	return d, nil
})

// ── versions ──────────────────────────────────────────────────────────────────

var openUpgrade = report("Kubernetes version", "Looking for newer versions …", func(cfg runtimeConfig, _ string) (reportData, error) {
	p, err := upgradepkg.GatherPlan(cfg)
	if err != nil {
		return reportData{}, err
	}
	d := reportData{sub: "now " + p.Current, right: ui.B(ui.Green, "✓ up to date")}
	checks := docSectionsToH(p.Checks)
	keys := []string{"u", "n"}
	for i, t := range p.Targets {
		if i < len(keys) && p.Fails == 0 {
			d.keys = append(d.keys, rowAction{key: keys[i], label: "upgrade to " + t, do: func() tea.Cmd {
				return openJob(jobSpec{title: "Upgrade to " + t, args: []string{"upgrade", "--to", t, "--yes"}, word: t, snap: "upgrade",
					ask: "All nodes are upgraded one after the other, the control planes first. Apps move to other nodes for that time. Plan about 10 minutes for each node."})
			}})
		}
	}
	if len(p.Targets) > 0 {
		d.right = ui.B(ui.Amber, "▲ "+p.Targets[len(p.Targets)-1]+" is available")
	}
	d.draw = func(w int) []string {
		t := ui.Table{Cursor: -1, Columns: []ui.Column{{Title: "Node"}, {Title: "Role"}, {Title: "Version"}}}
		for _, n := range p.Nodes {
			t.Rows = append(t.Rows, []string{n.Name, n.Role, n.Version})
		}
		out := []string{ui.Card(w, "Nodes", t.Render(w-4, len(t.Rows)+1))}
		if p.Fails > 0 {
			out = append(out, "", ui.B(ui.Red, "✗  An upgrade is not possible before these problems are solved"))
		}
		return append(append(out, ""), checkCards(checks, w)...)
	}
	return d, nil
})

func openOSUpdate(cfg runtimeConfig, path string) (screen, tea.Cmd) {
	return job(jobSpec{title: "Update the system of all nodes", args: []string{"os-upgrade", "--yes"}, snap: "system",
		ask: "All nodes get the newest packages of their operating system, one after the other, the workers first. A node that needs a restart is emptied before. The next one follows only when it is back and all data has all its copies."})(cfg, path)
}

// ── look ──────────────────────────────────────────────────────────────────────

var openDiagram = report("Picture of the cluster", "Looking at the cluster …", func(cfg runtimeConfig, _ string) (reportData, error) {
	d, err := gatherClusterDiagram(cfg)
	if err != nil {
		return reportData{}, err
	}
	ov := gatherOverview(cfg)
	r := reportData{sub: plural(len(ov.servers), "server") + " · " + plural(len(d.Nodes), "node") + " · Kubernetes " + d.K8sVersion, draw: func(w int) []string {
		var out []string
		if len(ov.servers) > 0 {
			out = append(out, ui.Rack(w, ov.servers), "")
		}
		if cfg.LBEnabled {
			out = append(out, ui.Card(w, "Way in", ui.C(ui.Soft, "you")+ui.C(ui.Dim, "  →  ")+ui.C(ui.Text, "load balancer "+firstNonEmpty(cfg.LBVIP, cfg.LBIP))+ui.C(ui.Dim, "  →  ")+ui.C(ui.Text, plural(cfg.CPCount, "control plane"))), "")
		}
		out = append(out, nodeCards(d.Nodes, cfg.ClusterName, w), "")
		sort := slices.Clone(d.Namespaces)
		slices.SortStableFunc(sort, func(a, b diagramNamespace) int { return b.PodCount - a.PodCount })
		most := 1
		for _, n := range sort {
			most = max(most, n.PodCount)
		}
		var lines []string
		for _, n := range sort {
			lines = append(lines, ui.AppTile(n.Name)+"  "+ui.C(ui.Text, ui.Pad(n.Name, min(24, w/2-8)))+"  "+ui.Bar(min(w-min(24, w/2-8)-24, 40), float64(n.PodCount)/float64(most), ui.Violet)+"  "+ui.C(ui.Dim, plural(n.PodCount, "pod")))
		}
		out = append(out, ui.Card(w, "What runs in it", strings.Join(lines, "\n")))
		tls := fmt.Sprintf("%d of %d with a certificate", d.TLSIngressCount, d.IngressCount)
		return append(out, "", ui.Tiles(w, true, ui.Tile{Label: "Pods", Value: strconv.Itoa(d.TotalPods)}, ui.Tile{Label: "Addresses", Value: tls}, ui.Tile{Label: "Volumes", Value: fmt.Sprintf("%d · %.0f GB", d.PVCCount, d.PVCTotalGiB)}))
	}}
	r.keys = []rowAction{{key: "s", label: "save as a picture", do: func() tea.Cmd { return open("save-picture", pictureForm(cfg.ClusterName, r.draw)) }}}
	return r, nil
})

// pictureForm writes what a page shows into an SVG file.
func pictureForm(name string, draw func(w int) []string) openFunc {
	return form("Save as a picture", "", "Every browser shows the file. It contains the names of your servers and apps.", "Save",
		[]field{{label: "File", value: name + ".svg", need: true}}, func(v []string) tea.Cmd {
			return openJob(jobSpec{title: "Save as a picture", fn: func(say func(string)) error {
				file := core.ExpandHome(v[0])
				if fileExists(file) {
					return fmt.Errorf("%s already exists", file)
				}
				if err := os.WriteFile(file, []byte(ui.SVG(strings.Join(draw(120), "\n"), 120)), 0o600); err != nil {
					return err
				}
				say("✓ " + file)
				return nil
			}})
		})
}

func nodeCards(nodes []diagramNodeInfo, clusterName string, w int) string {
	cols := max(min(w/28, 3), 1)
	var rows []string
	for i := 0; i < len(nodes); i += cols {
		var cards []string
		for j, cw := range ui.Split(w, cols, 1) {
			if i+j >= len(nodes) {
				break
			}
			n := nodes[i+j]
			state := ui.Dot(ui.OK) + " " + ui.C(ui.Dim, "ready")
			if n.Status != "Ready" {
				state = ui.Dot(ui.Bad) + " " + ui.C(ui.Red, "not ready")
			}
			load := n.IP
			if n.CPUCores != "" {
				load += "  " + n.CPUCores + "  " + n.MemUsage
			}
			role := "worker"
			if n.Role != "worker" {
				role = "control plane"
			}
			cards = append(cards, ui.Card(cw, strings.TrimPrefix(n.Name, clusterName+"-"), ui.Between(ui.C(ui.Soft, role), state, cw-4)+"\n"+ui.C(ui.Dim, load)))
		}
		rows = append(rows, ui.Beside(1, cards...))
	}
	return strings.Join(rows, "\n")
}

var openStatus = report("Nodes and system pods", "Looking at the cluster …", func(cfg runtimeConfig, _ string) (reportData, error) {
	d, err := gatherStatusData(cfg)
	if err != nil {
		return reportData{}, err
	}
	return reportData{sub: d.ClusterName, draw: func(w int) []string { return statusCards(d, w) }}, nil
})

func statusCards(d statusData, w int) []string {
	on := func(ok bool, s string) string {
		if ok {
			return ui.Dot(ui.OK) + " " + ui.C(ui.Text, s)
		}
		return ui.Dot(ui.Bad) + " " + ui.C(ui.Red, s)
	}
	table := func(title string, cols []ui.Column, rows [][]string) string {
		return ui.Card(w, title, ui.Table{Cursor: -1, Columns: cols, Rows: rows}.Render(w-4, len(rows)+1))
	}
	var vms, nodes, pods [][]string
	for _, v := range d.VMs {
		vms = append(vms, []string{v.Name, strconv.Itoa(v.VMID), on(v.Status == "running", firstNonEmpty(v.Status, "unknown")), v.Node})
	}
	for _, n := range d.Nodes {
		nodes = append(nodes, []string{n.Name, on(n.Ready == "Ready", strings.ToLower(n.Ready)), n.Role, n.IP, n.Version})
	}
	for _, p := range d.Pods {
		pods = append(pods, []string{p.Name, on(p.Phase == "Running" || p.Phase == "Succeeded", p.Ready), strconv.Itoa(int(p.Restarts)), p.Node})
	}
	var out []string
	if len(vms) > 0 {
		out = append(out, table("VMs on Proxmox", []ui.Column{{Title: "Name"}, {Title: "Number"}, {Title: "State"}, {Title: "Server"}}, vms))
	} else if d.VMHint != "" {
		out = append(out, ui.Card(w, "VMs on Proxmox", ui.C(ui.Amber, d.VMHint)))
	}
	if !d.K8sReachable {
		return append(out, ui.CardIn(w, ui.Line, ui.Red, "Kubernetes does not answer", strings.Join(ui.Wrap(d.K8sErr, w-4), "\n")))
	}
	return append(out, table("Nodes", []ui.Column{{Title: "Name"}, {Title: "State"}, {Title: "Role"}, {Title: "Address"}, {Title: "Version", Drop: 1}}, nodes),
		table("System pods", []ui.Column{{Title: "Name"}, {Title: "Ready"}, {Title: "Restarts", Right: true}, {Title: "Node", Drop: 1}}, pods))
}

var openLoad = report("How full the VMs are", "Asking Proxmox …", func(cfg runtimeConfig, _ string) (reportData, error) {
	d, err := gatherClusterCost(cfg)
	if err != nil {
		return reportData{}, err
	}
	disks := serverDisks(cfg)
	return reportData{sub: plural(len(d.Rows), "VM"), draw: func(w int) []string {
		var out []string
		gb := func(b uint64) string { return fmt.Sprintf("%.1f", float64(b)/(1<<30)) }
		bw := max((w-52)/3, 8)
		cols := min(3, max((w-26)/26, 1))
		for _, r := range d.Rows {
			if r.Err != nil || r.Status != "running" {
				out = append(out, ui.Dot(ui.Bad)+"  "+ui.C(ui.Text, ui.Pad(strings.TrimPrefix(r.Name, d.ClusterName+"-"), 14))+"  "+ui.C(ui.Red, firstNonEmpty(r.Status, "unknown")), "")
				continue
			}
			part := func(name string, pct int, note string) string {
				return ui.C(ui.Dim, ui.Pad(name, 5)) + ui.Bar(bw, float64(pct)/100, ui.Load(pct)) + " " + ui.C(ui.Dim, ui.Pad(note, 12))
			}
			parts := []string{part("CPU", int(r.CPUPct), fmt.Sprintf("%.0f %%", r.CPUPct)), part("RAM", int(ratio(int(r.MemUsed>>20), int(r.MemMax>>20))*100), gb(r.MemUsed)+"/"+gb(r.MemMax))}
			if r.DiskKnown {
				parts = append(parts, part("Disk", int(ratio(int(r.DiskUsed>>20), int(r.DiskMax>>20))*100), gb(r.DiskUsed)+"/"+gb(r.DiskMax)))
			}
			out = append(out, ui.Dot(ui.OK)+"  "+ui.C(ui.Text, ui.Pad(strings.TrimPrefix(r.Name, d.ClusterName+"-"), 14))+"  "+strings.Join(parts[:min(cols, len(parts))], " "), "")
		}
		out = append(out, ui.C(ui.Dim, "Memory and disk in GB"))
		if len(disks) > 0 {
			out = append(out, "", ui.Card(w, "Disks of the servers", strings.Join(diskLines(disks, w-4), "\n")))
		}
		return out
	}}, nil
})

type serverDisk struct {
	name       string
	used, size int64
}

// serverDisks lists the storages of all servers, a shared one once.
func serverDisks(cfg runtimeConfig) []serverDisk {
	pc, err := newProxmoxClient(cfg)
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	nodes, err := pc.ListNodes(ctx)
	if err != nil {
		return nil
	}
	slices.SortFunc(nodes, func(a, b proxmox.NodeStatus) int { return strings.Compare(a.Node, b.Node) })
	var out []serverDisk
	shared := map[string]bool{}
	for _, n := range nodes {
		list, err := pc.ListStorages(ctx, n.Node)
		if err != nil {
			continue
		}
		for _, s := range list {
			if s.Active == 0 || s.Total == 0 || shared[s.Storage] {
				continue
			}
			name := n.Node + " · " + s.Storage
			if s.Shared == 1 {
				shared[s.Storage], name = true, s.Storage+" (shared)"
			}
			out = append(out, serverDisk{name, s.Used, s.Total})
		}
	}
	return out
}

func diskLines(disks []serverDisk, w int) []string {
	lines := make([]string, len(disks))
	for i, d := range disks {
		pct := int(float64(d.used) / float64(d.size) * 100)
		lines[i] = ui.C(ui.Text, ui.Pad(d.name, min(26, w/2-2))) + ui.Bar(max(w-min(26, w/2-2)-22, 4), float64(pct)/100, ui.Load(pct)) + "  " + ui.C(ui.Dim, fmt.Sprintf("%d of %d GB", d.used>>30, d.size>>30))
	}
	return lines
}

// ── failures ──────────────────────────────────────────────────────────────────

var openHA = report("If a server fails", "Working out what would happen …", func(cfg runtimeConfig, _ string) (reportData, error) {
	r, err := haStatusLive(cfg)
	if err != nil {
		return reportData{}, err
	}
	d := reportData{sub: "Worked out from where the VMs are now", right: ui.B(ui.Green, "✓ survives any one server")}
	if !r.Tolerates {
		d.right = ui.B(ui.Amber, "▲ not every failure")
	}
	d.keys = []rowAction{{key: "t", label: "act out all failures", do: func() tea.Cmd { return open("ha-test", openHATest) }}}
	if len(r.Hosts) == 2 {
		d.keys = append(d.keys, rowAction{key: "v", label: "give Proxmox a third vote", do: func() tea.Cmd { return open("qdevice", qdeviceForm) }})
	}
	d.draw = func(w int) []string { return haCards(r, w) }
	return d, nil
})

var qdeviceForm = form("A third vote for Proxmox", "With a small device, such as a Raspberry Pi", "With two servers, neither may decide alone when the other one fails. A third device gives the missing vote. It needs Debian or Ubuntu, your SSH key and sudo without a password, and it must not run on one of the two servers.", "Set up",
	[]field{{label: "Address", note: "IP address of the device", need: true, check: notFlag}, {label: "User", note: "for SSH", value: "root", need: true, check: notFlag}}, func(v []string) tea.Cmd {
		return openJob(jobSpec{title: "A third vote for Proxmox", args: []string{"ha", "qdevice", "--host", v[0], "--user", v[1]}})
	})

func haCards(r ha.Report, w int) []string {
	var servers []ui.Server
	for _, h := range r.Hosts {
		s := ui.Server{Name: h, On: true}
		for _, m := range r.Members {
			if m.Host == h {
				s.Apps = append(s.Apps, m.Role)
			}
		}
		s.Sub = plural(len(s.Apps), "VM")
		servers = append(servers, s)
	}
	out := append([]string{ui.Rack(w, servers), ""}, ui.Wrap(r.Summary, w)...)
	out = append(out, "")
	yes := func(ok bool, s string) string {
		if ok {
			return ui.B(ui.Green, "✓") + " " + ui.C(ui.Text, s)
		}
		return ui.B(ui.Red, "✗") + " " + ui.C(ui.Text, s)
	}
	for _, i := range r.Impacts {
		tc := map[string]ui.State{"ok": ui.OK, "degraded": ui.Warn, "down": ui.Bad}[i.Verdict]
		title := map[string]string{"ok": i.Host + " fails: everything goes on", "degraded": i.Host + " fails: it goes on, with less", "down": i.Host + " fails: the cluster stops"}[i.Verdict]
		lines := []string{strings.Join([]string{yes(i.APIOK, "Kubernetes"), yes(i.AppsOK, "Apps"), yes(i.PVEQuorumOK, "Proxmox"), ui.C(ui.Dim, fmt.Sprintf("etcd %d of %d", i.EtcdLeft, i.EtcdTotal))}, "    ")}
		for _, n := range i.Notes {
			for _, l := range ui.Wrap(n, w-4) {
				lines = append(lines, ui.C(ui.Dim, l))
			}
		}
		out = append(out, ui.CardIn(w, ui.Line, tc.Color(), title, strings.Join(lines, "\n")))
	}
	for _, a := range r.Advice {
		out = append(out, "")
		for i, l := range ui.Wrap(a, w-3) {
			out = append(out, map[bool]string{true: ui.B(ui.Soft, "→  "), false: "   "}[i == 0]+ui.C(ui.Text, l))
		}
	}
	return out
}

var openHATest = browse("Act out failures", "Asking the servers …", func(cfg runtimeConfig, _ string) (browserData, error) {
	r, err := haStatusLive(cfg)
	if err != nil {
		return browserData{}, err
	}
	d := browserData{sub: "Proves that the cluster survives", columns: []ui.Column{{Title: "What fails"}, {Title: "Then"}},
		notice: "VMs are switched off hard, like in a power cut, and started again right after that. Apps are gone for a moment. Do it only when nobody needs them."}
	test := func(title, ask string, args ...string) []rowAction {
		return []rowAction{{label: "act it out", danger: true, do: func() tea.Cmd {
			return openJob(jobSpec{title: title, args: append([]string{"ha", "test"}, args...), danger: true, word: cfg.ClusterName, ask: ask + " They are started again right after that."})
		}}}
	}
	d.rows = []browserRow{{cells: []string{ui.C(ui.White, "Everything, one after the other"), "20 to 40 minutes"},
		actions: test("Act out all failures", "One load balancer, one control plane, one worker and then all VMs on each server are switched off hard, one after the other.", "--all", "--yes")}}
	for _, i := range r.Impacts {
		then := map[string]string{"ok": ui.C(ui.Green, "everything should go on"), "degraded": ui.C(ui.Amber, "it goes on, with less"), "down": ui.C(ui.Red, "the cluster stops")}[i.Verdict]
		d.rows = append(d.rows, browserRow{cells: []string{"Server " + i.Host, then}, actions: test("Failure of "+i.Host, "All VMs of the cluster on "+i.Host+" are switched off hard.", "--node", i.Host)})
	}
	return d, nil
})

// ── several clusters ──────────────────────────────────────────────────────────

var openClusters = browse("Clusters", "Looking for configurations …", func(cfg runtimeConfig, path string) (browserData, error) {
	files := map[string]bool{}
	for _, dir := range []string{filepath.Dir(core.DefaultConfigPath()), filepath.Dir(path)} {
		found, _ := filepath.Glob(filepath.Join(dir, "*.env"))
		for _, f := range found {
			if abs, err := filepath.Abs(f); err == nil {
				files[abs] = true
			}
		}
	}
	d := browserData{sub: "One configuration file each", empty: "No configuration files", columns: []ui.Column{{Title: "Cluster"}, {Title: "Proxmox"}, {Title: "Nodes"}, {Title: "File", Drop: 1}}}
	cur, _ := filepath.Abs(path)
	for _, f := range slices.Sorted(mapKeys(files)) {
		c, err := loadRuntimeConfig(f)
		if err != nil || c.ClusterName == "" {
			continue
		}
		name := c.ClusterName
		if f == cur {
			name = ui.B(ui.Green, "● ") + ui.B(ui.White, name)
		}
		d.rows = append(d.rows, browserRow{cells: []string{name, c.ProxmoxHost, fmt.Sprintf("%d + %d", c.CPCount, c.WorkerCount), f}, actions: []rowAction{{label: "use this one", do: func() tea.Cmd {
			return tea.Batch(func() tea.Msg { return configMsg{path: f} }, toast("Now working with "+c.ClusterName))
		}}}})
	}
	return d, nil
})

func mapKeys[K comparable, V any](m map[K]V) func(func(K) bool) {
	return func(yield func(K) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// ── several servers ───────────────────────────────────────────────────────────

var openHAPlan = report("Spread over several servers", "Asking the servers …", func(cfg runtimeConfig, _ string) (reportData, error) {
	d, err := haDiscover(cfg)
	if err != nil {
		return reportData{}, err
	}
	o := ha.PlanOptions{Workers: max(cfg.WorkerCount, 2), CPMemMiB: cfg.CPMemory, WorkerMemMiB: cfg.WorkerMemory, LBMemMiB: 512, LBCount: 2}
	p := ha.Place(d, o)
	rep := ha.Analyze(ha.Input{Members: ha.Members(cfg.ClusterName, p, nil, o.CPMemMiB, o.WorkerMemMiB, o.LBMemMiB), PVEVotes: pveVotes(d), QDevice: d.Quorum.QDevice, LBEnabled: true})
	r := reportData{sub: plural(len(d.Nodes), "Proxmox server") + " found", draw: func(w int) []string {
		t := ui.Table{Cursor: -1, Columns: []ui.Column{{Title: "Server"}, {Title: "Address"}, {Title: "Free memory", Right: true}, {Title: "Cores", Right: true}}}
		for _, n := range d.Nodes {
			t.Rows = append(t.Rows, []string{n.Name, n.IP, fmt.Sprintf("%.1f GB", float64(n.MemFreeMiB())/1024), strconv.Itoa(n.CPUs)})
		}
		plan := ui.KV("Control planes", strings.Join(p.CPNodes, ", "), "Load balancers", strings.Join(p.LBNodes, ", "), "Workers", strings.Join(p.WorkerNodes, ", "))
		out := []string{ui.Card(w, "Servers", t.Render(w-4, len(t.Rows)+1)), ui.Card(w, "Where the VMs would go", plan)}
		for _, pr := range p.Problems {
			out = append(out, ui.Dot(ui.Warn)+"  "+ui.C(ui.Amber, pr))
		}
		return append(append(out, ""), haCards(rep, w)...)
	}}
	if len(d.Nodes) > 1 && len(p.Problems) == 0 {
		r.keys = []rowAction{{key: "s", label: "write this into the configuration", do: func() tea.Cmd { return open("ha-save", haPlanForm(cfg, d, p)) }}}
	}
	return r, nil
})

// haPlanForm asks for what cannot be found out: the addresses.
func haPlanForm(cfg runtimeConfig, d ha.Discovery, p ha.Placement) openFunc {
	isIP := func(s string) string {
		if net.ParseIP(s) == nil {
			return s + " is not an IP address"
		}
		return ""
	}
	return form("Save the plan", "For the next installation", "The cluster gets one address that moves to the other load balancer when one fails. Choose three free addresses in the network of the VMs. A running cluster does not change.", "Save",
		[]field{{label: "Address of the cluster", note: "the one that moves", value: cfg.LBVIP, need: true, check: isIP},
			{label: "First load balancer", value: cfg.LBIP, need: true, check: isIP}, {label: "Second load balancer", value: cfg.EnvString("LB2_IP"), need: true, check: isIP}},
		func(v []string) tea.Cmd {
			return open("job", func(c runtimeConfig, path string) (screen, tea.Cmd) {
				return job(jobSpec{title: "Save the plan", reload: true, done: "Next: Cluster → Install", fn: func(say func(string)) error { return saveHAPlan(path, d, p, v, say) }})(c, path)
			})
		})
}

func saveHAPlan(path string, d ha.Discovery, p ha.Placement, ips []string, say func(string)) error {
	workers := map[string]bool{}
	for _, n := range p.WorkerNodes {
		workers[n] = true
	}
	list := [][2]string{{"PROXMOX_NODES", strings.Join(pveVotes(d), ",")}, {"CP_COUNT", strconv.Itoa(len(p.CPNodes))}, {"CP_PVE_NODES", strings.Join(p.CPNodes, ",")},
		{"WORKER_COUNT", strconv.Itoa(len(p.WorkerNodes))}, {"WORKER_PVE_NODES", strings.Join(p.WorkerNodes, ",")},
		{"LB_ENABLED", "true"}, {"LB_COUNT", "2"}, {"LB_PVE_NODES", strings.Join(p.LBNodes, ",")}, {"LB_VIP", ips[0]}, {"LB_IP", ips[1]}, {"LB2_IP", ips[2]},
		// data on one server only would be gone with it
		{"ADDON_LONGHORN", "true"}, {"LONGHORN_REPLICA_COUNT", strconv.Itoa(min(3, max(2, len(workers))))}, {"ADDON_LOCAL_PATH", "false"}}
	values := map[string]string{}
	for _, kv := range list {
		values[kv[0]] = kv[1]
	}
	if err := core.SetConfigValues(path, values); err != nil {
		return err
	}
	for _, kv := range list {
		say("✓ " + kv[0] + "=" + kv[1])
	}
	return nil
}
