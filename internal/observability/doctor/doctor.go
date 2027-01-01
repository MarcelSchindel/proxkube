// Package doctor runs pre-flight environment and configuration checks for a
// proxkube cluster and returns a structured report.  It has no dependency on
// cmd/proxkube — all injectable helpers are supplied via Deps.
package doctor

import (
	"context"
	"fmt"
	"maps"
	"net"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/install"
	"github.com/MarcelSchindel/proxkube/internal/proxmox"
)

// ── result types ──────────────────────────────────────────────────────────────

// Status represents the outcome of a single check item.
type Status int

const (
	OK   Status = iota // check passed
	Warn               // non-fatal concern
	Fail               // blocking problem
	Info               // informational; not counted
)

// Item is one row inside a Section.
type Item struct {
	Label  string
	Value  string
	Status Status
	Bar    int // -1 = no bar; 0-100 = percentage mini-bar
}

// Section groups related Items under a title.
type Section struct {
	Title   string
	Items   []Item
	Summary string
}

// Data is the complete result of a doctor run.
type Data struct {
	ClusterName string
	Sections    []Section
	PassCount   int
	WarnCount   int
	FailCount   int
}

// ── injectable dependencies ───────────────────────────────────────────────────

// Deps holds all helpers that the doctor package needs but cannot import
// directly (they live in cmd/proxkube or vary by build target).
type Deps struct {
	// NewProxmoxClient constructs a Proxmox API client from the cluster config.
	NewProxmoxClient func(cfg core.Config) (proxmox.Client, error)
	// ParseDiskSizeBytes converts a Proxmox disk-size string ("10G", "512M")
	// to bytes.
	ParseDiskSizeBytes func(s string) (int64, error)
	// FmtBytes formats a byte count as a human-readable string.
	FmtBytes func(b uint64) string
}

// ── entry point ───────────────────────────────────────────────────────────────

// Gather runs all pre-flight checks and returns a report.
// All failures are encoded as Fail items so the caller sees the full picture;
// the returned error is always nil (reserved for future use).
func Gather(cfg core.Config, deps Deps) (Data, error) {
	d := Data{ClusterName: cfg.ClusterName}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	d.Sections = append(d.Sections, checkLocalEnv(cfg))

	pxSec, pxClient, pxOK := checkProxmoxAPI(ctx, cfg, deps)
	d.Sections = append(d.Sections, pxSec)

	if pxOK {
		d.Sections = append(d.Sections, checkTemplate(ctx, cfg, pxClient))
		d.Sections = append(d.Sections, checkStorage(ctx, cfg, pxClient, deps))
		d.Sections = append(d.Sections, checkVMIDCollisions(ctx, cfg, pxClient))
	}

	d.Sections = append(d.Sections, checkIPCollisions(ctx, cfg))
	d.Sections = append(d.Sections, checkDNS(ctx, cfg))
	d.Sections = append(d.Sections, checkConfigSanity(cfg))

	for _, s := range d.Sections {
		for _, it := range s.Items {
			switch it.Status {
			case OK:
				d.PassCount++
			case Warn:
				d.WarnCount++
			case Fail:
				d.FailCount++
			}
		}
	}
	return d, nil
}

// ── individual checks ─────────────────────────────────────────────────────────

func checkLocalEnv(cfg core.Config) Section {
	sec := Section{Title: "Local Environment"}
	keyPath := cfg.TemplateSSHKeyFile
	if keyPath == "" {
		sec.Items = append(sec.Items, Item{Label: "SSH pub key path", Value: "unset", Status: Fail, Bar: -1})
	} else if _, err := os.Stat(keyPath); err != nil {
		sec.Items = append(sec.Items, Item{Label: "SSH pub key", Value: keyPath + " — not found", Status: Fail, Bar: -1})
	} else {
		sec.Items = append(sec.Items, Item{Label: "SSH pub key", Value: keyPath, Status: OK, Bar: -1})
	}
	if _, err := exec.LookPath("ssh"); err != nil {
		sec.Items = append(sec.Items, Item{Label: "ssh binary in PATH", Value: "missing", Status: Fail, Bar: -1})
	} else {
		sec.Items = append(sec.Items, Item{Label: "ssh binary in PATH", Status: OK, Bar: -1})
	}
	// kubectl is only strictly needed when KubectlOnProxmox=false
	if !cfg.KubectlOnProxmox {
		if _, err := exec.LookPath("kubectl"); err != nil {
			sec.Items = append(sec.Items, Item{Label: "kubectl in PATH", Value: "missing (KUBECTL_ON_PROXMOX=false)", Status: Fail, Bar: -1})
		} else {
			sec.Items = append(sec.Items, Item{Label: "kubectl in PATH", Status: OK, Bar: -1})
		}
	}
	sec.Summary = summarize(sec.Items)
	return sec
}

func checkProxmoxAPI(ctx context.Context, cfg core.Config, deps Deps) (Section, proxmox.Client, bool) {
	sec := Section{Title: "Proxmox API"}
	if strings.TrimSpace(cfg.ProxmoxAPIURL) == "" {
		sec.Items = append(sec.Items, Item{Label: "PROXMOX_API_URL", Value: "unset", Status: Fail, Bar: -1})
		sec.Summary = "not configured"
		return sec, nil, false
	}
	sec.Items = append(sec.Items, Item{Label: "PROXMOX_API_URL", Value: cfg.ProxmoxAPIURL, Status: OK, Bar: -1})
	if strings.TrimSpace(cfg.ProxmoxTokenID) == "" || strings.TrimSpace(cfg.ProxmoxTokenSecret) == "" {
		sec.Items = append(sec.Items, Item{Label: "API token", Value: "missing TOKEN_ID or TOKEN_SECRET", Status: Fail, Bar: -1})
		sec.Summary = "token missing"
		return sec, nil, false
	}
	client, err := deps.NewProxmoxClient(cfg)
	if err != nil {
		sec.Items = append(sec.Items, Item{Label: "client init", Value: err.Error(), Status: Fail, Bar: -1})
		sec.Summary = "init failed"
		return sec, nil, false
	}
	apiCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	nodes, err := client.ListNodes(apiCtx)
	if err != nil {
		sec.Items = append(sec.Items, Item{Label: "GET /nodes", Value: err.Error(), Status: Fail, Bar: -1})
		sec.Summary = "unreachable"
		return sec, nil, false
	}
	sec.Items = append(sec.Items, Item{Label: "GET /nodes", Value: fmt.Sprintf("%d node(s)", len(nodes)), Status: OK, Bar: -1})

	nodeOK := false
	for _, n := range nodes {
		if n.Node == cfg.ProxmoxNode {
			nodeOK = true
			st := OK
			if !strings.EqualFold(n.Status, "online") {
				st = Warn
			}
			sec.Items = append(sec.Items, Item{Label: "node " + n.Node, Value: n.Status, Status: st, Bar: -1})
			break
		}
	}
	if !nodeOK {
		names := make([]string, 0, len(nodes))
		for _, n := range nodes {
			names = append(names, n.Node)
		}
		sec.Items = append(sec.Items, Item{
			Label:  "configured node",
			Value:  fmt.Sprintf("%q not found (have: %s)", cfg.ProxmoxNode, strings.Join(names, ", ")),
			Status: Fail, Bar: -1,
		})
		sec.Summary = "node mismatch"
		return sec, client, false
	}

	sec.Summary = "ok"
	return sec, client, true
}

func checkTemplate(ctx context.Context, cfg core.Config, client proxmox.Client) Section {
	sec := Section{Title: "Template"}
	apiCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	vms, err := client.ListQemuVMs(apiCtx, cfg.ProxmoxNode)
	if err != nil {
		sec.Items = append(sec.Items, Item{Label: "list VMs", Value: err.Error(), Status: Fail, Bar: -1})
		sec.Summary = "list failed"
		return sec
	}
	var tpl *proxmox.VMStatus
	for i := range vms {
		if vms[i].VMID == cfg.TemplateVMID {
			tpl = &vms[i]
			break
		}
	}
	if tpl == nil {
		sec.Items = append(sec.Items, Item{
			Label:  fmt.Sprintf("template VMID %d", cfg.TemplateVMID),
			Value:  "not found on " + cfg.ProxmoxNode,
			Status: Fail, Bar: -1,
		})
		sec.Summary = "missing"
		if cfg.EnvBool("TEMPLATE_AUTO_CREATE", true) {
			sec.Items[len(sec.Items)-1] = Item{Label: fmt.Sprintf("template VMID %d", cfg.TemplateVMID), Value: "the installation makes it", Status: Info, Bar: -1}
			sec.Summary = summarize(sec.Items)
		}
		return sec
	}
	sec.Items = append(sec.Items, Item{
		Label:  fmt.Sprintf("template VMID %d", cfg.TemplateVMID),
		Value:  tpl.Name,
		Status: OK, Bar: -1,
	})
	if tpl.Template != 1 {
		sec.Items = append(sec.Items, Item{
			Label:  "is a template",
			Value:  "VM exists but is NOT marked as template (clone will fail)",
			Status: Fail, Bar: -1,
		})
	} else {
		sec.Items = append(sec.Items, Item{Label: "is a template", Status: OK, Bar: -1})
	}
	sec.Summary = summarize(sec.Items)
	return sec
}

func checkStorage(ctx context.Context, cfg core.Config, client proxmox.Client, deps Deps) Section {
	sec := Section{Title: "Storage"}
	apiCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	stores, err := client.ListStorages(apiCtx, cfg.ProxmoxNode)
	if err != nil {
		sec.Items = append(sec.Items, Item{Label: "list storages", Value: err.Error(), Status: Fail, Bar: -1})
		sec.Summary = "list failed"
		return sec
	}
	var match *proxmox.StorageStatus
	for i := range stores {
		if stores[i].Storage == cfg.ProxmoxStorage {
			match = &stores[i]
			break
		}
	}
	if match == nil {
		names := make([]string, 0, len(stores))
		for _, s := range stores {
			names = append(names, s.Storage)
		}
		sec.Items = append(sec.Items, Item{
			Label:  "PROXMOX_STORAGE",
			Value:  fmt.Sprintf("%q not found (have: %s)", cfg.ProxmoxStorage, strings.Join(names, ", ")),
			Status: Fail, Bar: -1,
		})
		sec.Summary = "missing"
		return sec
	}
	sec.Items = append(sec.Items, Item{
		Label:  "PROXMOX_STORAGE",
		Value:  fmt.Sprintf("%s (%s)", match.Storage, match.Type),
		Status: OK, Bar: -1,
	})
	if match.Active == 0 || match.Enabled == 0 {
		sec.Items = append(sec.Items, Item{
			Label: "active", Value: "storage is disabled or offline", Status: Fail, Bar: -1,
		})
	}
	needed := neededBytes(cfg, deps, match.Shared == 1)
	for _, node := range slices.Sorted(maps.Keys(needed)) {
		label := "available"
		if node != cfg.ProxmoxNode {
			label = "available on " + node
			if match = storageOn(apiCtx, client, node, cfg.ProxmoxStorage); match == nil {
				sec.Items = append(sec.Items, Item{Label: label, Value: fmt.Sprintf("%q not found", cfg.ProxmoxStorage), Status: Fail, Bar: -1})
				continue
			}
		}
		sec.Items = append(sec.Items, spaceItem(label, *match, needed[node], deps))
	}
	sec.Summary = summarize(sec.Items)
	return sec
}

func storageOn(ctx context.Context, client proxmox.Client, node, name string) *proxmox.StorageStatus {
	stores, err := client.ListStorages(ctx, node)
	if err != nil {
		return nil
	}
	for i := range stores {
		if stores[i].Storage == name {
			return &stores[i]
		}
	}
	return nil
}

func spaceItem(label string, s proxmox.StorageStatus, needed int64, deps Deps) Item {
	if s.Avail <= 0 {
		return Item{Label: label, Value: "unknown (storage reports no avail)", Status: Warn, Bar: -1}
	}
	it := Item{Label: label, Value: fmt.Sprintf("%s  (needed ≈ %s)", deps.FmtBytes(uint64(s.Avail)), deps.FmtBytes(uint64(needed))), Status: OK, Bar: -1}
	if s.Total > 0 {
		it.Bar = int(float64(s.Used) / float64(s.Total) * 100)
	}
	switch {
	case s.Avail < needed:
		it.Status = Fail
		it.Value += "  — NOT ENOUGH"
	case s.Avail < needed*5/4:
		it.Status = Warn
		it.Value += "  — tight"
	}
	return it
}

// neededBytes is what the VMs need on each server. A shared storage has to hold
// all of them, it counts for the first one.
func neededBytes(cfg core.Config, deps Deps, shared bool) map[string]int64 {
	out := map[string]int64{cfg.ProxmoxNode: 0}
	for _, p := range install.BuildVMPlan(cfg) {
		node := p.Node
		if shared || node == "" {
			node = cfg.ProxmoxNode
		}
		if b, err := deps.ParseDiskSizeBytes(p.Disk); err == nil {
			out[node] += b
		}
	}
	return out
}

func checkVMIDCollisions(ctx context.Context, cfg core.Config, client proxmox.Client) Section {
	sec := Section{Title: "VMID Collisions"}
	apiCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	placed, err := proxmox.ListAllVMs(apiCtx, client, proxmox.SearchNodes(apiCtx, client, cfg.ProxmoxNode, cfg.ProxmoxNodes, cfg.CPPveNodes, cfg.WorkerPveNodes, cfg.LBPveNodes))
	if err != nil {
		sec.Items = append(sec.Items, Item{Label: "list VMs", Value: err.Error(), Status: Fail, Bar: -1})
		sec.Summary = "list failed"
		return sec
	}
	vms := make([]proxmox.VMStatus, 0, len(placed))
	for _, p := range placed {
		vms = append(vms, p.VMStatus)
	}
	existing := map[int]string{}
	for _, v := range vms {
		existing[v.VMID] = v.Name
	}

	type rng struct {
		label string
		start int
		count int
	}
	ranges := []rng{
		{"control-plane", cfg.CPVMIDStart, cfg.CPCount},
		{"workers", cfg.WorkerVMIDStart, cfg.WorkerCount},
	}
	if cfg.LBEnabled {
		ranges = append(ranges, rng{"load balancer", cfg.LBVMID, 1})
		if lbs := install.LBPlans(cfg); len(lbs) > 1 {
			ranges = append(ranges, rng{"second load balancer", lbs[1].VMID, 1})
		}
	}

	for _, r := range ranges {
		var clashes []string
		for i := 0; i < r.count; i++ {
			id := r.start + i
			if id == cfg.TemplateVMID {
				continue // template ID overlap is handled by the template check
			}
			if name, ok := existing[id]; ok {
				clashes = append(clashes, fmt.Sprintf("%d (%s)", id, name))
			}
		}
		if len(clashes) == 0 {
			end := r.start + r.count - 1
			sec.Items = append(sec.Items, Item{
				Label:  r.label,
				Value:  fmt.Sprintf("%d–%d free", r.start, end),
				Status: OK, Bar: -1,
			})
		} else {
			sec.Items = append(sec.Items, Item{
				Label:  r.label,
				Value:  "collision: " + strings.Join(clashes, ", "),
				Status: Fail, Bar: -1,
			})
		}
	}
	sec.Summary = summarize(sec.Items)
	return sec
}

func checkIPCollisions(ctx context.Context, cfg core.Config) Section {
	sec := Section{Title: "IP Collisions"}

	type target struct {
		label string
		ip    string
	}
	targets := make([]target, 0, cfg.CPCount+cfg.WorkerCount+2)
	for i := 0; i < cfg.CPCount; i++ {
		ip := core.IncrementIPv4(cfg.CPIPStart, i)
		targets = append(targets, target{label: fmt.Sprintf("cp-%d", i+1), ip: ip})
	}
	for i := 0; i < cfg.WorkerCount; i++ {
		ip := core.IncrementIPv4(cfg.WorkerIPStart, i)
		targets = append(targets, target{label: fmt.Sprintf("worker-%d", i+1), ip: ip})
	}
	if cfg.LBEnabled {
		if strings.TrimSpace(cfg.LBVIP) != "" {
			targets = append(targets, target{label: "LB VIP", ip: cfg.LBVIP})
		}
		if strings.TrimSpace(cfg.LBIP) != "" && cfg.LBIP != cfg.LBVIP {
			targets = append(targets, target{label: "LB host IP", ip: cfg.LBIP})
		}
		if lbs := install.LBPlans(cfg); len(lbs) > 1 {
			targets = append(targets, target{label: "second LB", ip: strings.TrimSpace(lbs[1].IP)})
		}
	}

	anyClash := false
	for _, t := range targets {
		used, how := probeIPInUse(ctx, t.ip)
		if used {
			anyClash = true
			sec.Items = append(sec.Items, Item{
				Label: t.label, Value: t.ip + " — in use (" + how + ")", Status: Fail, Bar: -1,
			})
		} else {
			sec.Items = append(sec.Items, Item{
				Label: t.label, Value: t.ip, Status: OK, Bar: -1,
			})
		}
	}
	if len(targets) == 0 {
		sec.Items = append(sec.Items, Item{Label: "no targets", Status: Info, Bar: -1})
	}
	if anyClash {
		sec.Summary = "collisions"
	} else {
		sec.Summary = "all free"
	}
	return sec
}

// probeIPInUse returns (true, how) if the IP appears to be in use.
// It checks common TCP ports (SSH, HTTP, HTTPS, kube-apiserver) with a short
// timeout. Absence of a response is not a guarantee the IP is free, but a
// response is strong evidence of a collision.
func probeIPInUse(ctx context.Context, ip string) (bool, string) {
	ports := []int{22, 80, 443, 6443}
	for _, p := range ports {
		dctx, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
		addr := net.JoinHostPort(ip, fmt.Sprintf("%d", p))
		d := net.Dialer{Timeout: 800 * time.Millisecond}
		conn, err := d.DialContext(dctx, "tcp", addr)
		cancel()
		if err == nil {
			_ = conn.Close()
			return true, fmt.Sprintf("tcp/%d responds", p)
		}
	}
	return false, ""
}

func checkDNS(ctx context.Context, cfg core.Config) Section {
	sec := Section{Title: "DNS"}

	// Local (system) resolver — verifies the admin host has internet access.
	{
		dctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		ips, err := net.DefaultResolver.LookupIPAddr(dctx, "registry.k8s.io")
		cancel()
		if err != nil || len(ips) == 0 {
			sec.Items = append(sec.Items, Item{
				Label:  "registry.k8s.io (system resolver)",
				Value:  errStr(err, "no result"),
				Status: Fail, Bar: -1,
			})
		} else {
			sec.Items = append(sec.Items, Item{
				Label: "registry.k8s.io (system resolver)",
				Value: ips[0].IP.String(), Status: OK, Bar: -1,
			})
		}
	}

	// Cluster DNS servers — workers will use these; verify they respond.
	for _, entry := range uniqueNonEmpty(cfg.CPDNS, cfg.WorkerDNS) {
		addr := entry
		if !strings.Contains(addr, ":") {
			addr += ":53"
		}
		resolver := &net.Resolver{
			PreferGo: true,
			Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
				d := net.Dialer{Timeout: 4 * time.Second}
				return d.DialContext(ctx, "udp", addr)
			},
		}
		dctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		ips, err := resolver.LookupIPAddr(dctx, "registry.k8s.io")
		cancel()
		label := "cluster DNS " + entry
		if err != nil || len(ips) == 0 {
			sec.Items = append(sec.Items, Item{
				Label:  label,
				Value:  errStr(err, "no result"),
				Status: Fail, Bar: -1,
			})
		} else {
			sec.Items = append(sec.Items, Item{
				Label: label, Value: ips[0].IP.String(), Status: OK, Bar: -1,
			})
		}
	}
	sec.Summary = summarize(sec.Items)
	return sec
}

func checkConfigSanity(cfg core.Config) Section {
	sec := Section{Title: "Config Sanity"}

	if cfg.CPCount < 1 {
		sec.Items = append(sec.Items, Item{Label: "CP_COUNT ≥ 1", Value: fmt.Sprintf("is %d", cfg.CPCount), Status: Fail, Bar: -1})
	} else {
		sec.Items = append(sec.Items, Item{Label: "CP_COUNT", Value: fmt.Sprintf("%d", cfg.CPCount), Status: OK, Bar: -1})
	}
	if cfg.CPCount%2 == 0 && cfg.CPCount > 1 {
		sec.Items = append(sec.Items, Item{
			Label:  "CP_COUNT parity",
			Value:  "even number of CPs — etcd quorum requires odd; consider 1, 3 or 5",
			Status: Warn, Bar: -1,
		})
	}
	if cfg.WorkerCount < 0 {
		sec.Items = append(sec.Items, Item{Label: "WORKER_COUNT ≥ 0", Value: fmt.Sprintf("is %d", cfg.WorkerCount), Status: Fail, Bar: -1})
	}
	if cfg.CPGateway != "" && cfg.CPGateway == cfg.CPIPStart {
		sec.Items = append(sec.Items, Item{Label: "CP gateway ≠ first CP IP", Value: cfg.CPGateway, Status: Fail, Bar: -1})
	}
	if cfg.LBEnabled && strings.TrimSpace(cfg.LBVIP) == "" {
		sec.Items = append(sec.Items, Item{Label: "LB_VIP set when LB_ENABLED=true", Value: "empty", Status: Fail, Bar: -1})
	}

	if len(sec.Items) == 0 {
		sec.Items = append(sec.Items, Item{Label: "all values within expected ranges", Status: OK, Bar: -1})
	}
	sec.Summary = summarize(sec.Items)
	return sec
}

// ── pure helpers ──────────────────────────────────────────────────────────────

// Summarize counts OK/Warn/Fail items and returns a short summary string.
// Exported so the cmd shim can use it for the hSection-level summary field.
func Summarize(items []Item) string {
	return summarize(items)
}

func summarize(items []Item) string {
	var pass, warn, fail int
	for _, it := range items {
		switch it.Status {
		case OK:
			pass++
		case Warn:
			warn++
		case Fail:
			fail++
		}
	}
	switch {
	case fail > 0:
		return fmt.Sprintf("%d fail, %d warn", fail, warn)
	case warn > 0:
		return fmt.Sprintf("%d warn", warn)
	default:
		return fmt.Sprintf("%d ok", pass)
	}
}

func errStr(err error, fallback string) string {
	if err != nil {
		return err.Error()
	}
	return fallback
}

func uniqueNonEmpty(vals ...string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range vals {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

// ── CLI renderer ──────────────────────────────────────────────────────────────

// RunCLI prints the doctor report to stdout (for non-TUI invocation).
// Returns a non-nil error if any failures were recorded — callers can use it
// as an exit-code signal.
func RunCLI(cfg core.Config, deps Deps) error {
	data, _ := Gather(cfg, deps)
	fmt.Printf("Pre-flight Doctor — %s\n", data.ClusterName)
	fmt.Printf("%d pass  %d warn  %d fail\n\n", data.PassCount, data.WarnCount, data.FailCount)
	for _, sec := range data.Sections {
		fmt.Printf("── %s ── %s\n", sec.Title, sec.Summary)
		for _, it := range sec.Items {
			icon := "•"
			switch it.Status {
			case OK:
				icon = "✓"
			case Warn:
				icon = "!"
			case Fail:
				icon = "✗"
			}
			if it.Value == "" {
				fmt.Printf("  %s  %s\n", icon, it.Label)
			} else {
				fmt.Printf("  %s  %-40s  %s\n", icon, it.Label, it.Value)
			}
		}
		fmt.Println()
	}
	if data.FailCount > 0 {
		return fmt.Errorf("%d pre-flight check(s) failed", data.FailCount)
	}
	return nil
}
