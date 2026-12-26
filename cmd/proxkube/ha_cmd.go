package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/cluster"
	"github.com/MarcelSchindel/proxkube/internal/ha"
	installpkg "github.com/MarcelSchindel/proxkube/internal/install"
	"github.com/MarcelSchindel/proxkube/internal/proxmox"
)

// ha_cmd.go — `proxkube ha …`: high availability over several Proxmox hosts.
//
//	discover          Proxmox cluster: nodes, RAM, quorum/QDevice, storage, guests
//	suggest           placement + failure analysis for the wizard (--workers N --external 0|1 --cp-mem --worker-mem --lb-mem --lb-count)
//	check             failure analysis of the configured plan (.env)
//	status            failure analysis of the running cluster (where the VMs really are)
//	qdevice           set up a corosync QDevice on a third machine (--host --user)
//	test --all        act out every failure one after the other (ha_lab.go)
//	test --node X     failover drill: stop the cluster VMs on X, check API/nodes, start them again

const haUsage = `usage:
  proxkube ha discover [--json]
  proxkube ha suggest --workers N [--external 0|1] [--cp-mem MB] [--worker-mem MB] [--lb-mem MB] [--lb-count 1|2] [--hosts a,b] [--json]
  proxkube ha check [--json]
  proxkube ha status [--json]
  proxkube ha qdevice --host <ip> --user <ssh-user>
  proxkube ha test --all --yes
  proxkube ha test --node <proxmox-node> [--yes]`

func runHACLI(cfg runtimeConfig, _ string, args []string) error {
	rest := collectCommandArgs(args, "ha")
	sub := ""
	if len(rest) > 0 {
		sub = rest[0]
	}
	asJSON := hasFlag(rest, "--json")
	switch sub {
	case "discover":
		d, err := haDiscover(cfg)
		if err != nil {
			return err
		}
		return printHA(d, asJSON, func() { printDiscovery(d) })
	case "suggest":
		return runHASuggest(cfg, rest, asJSON)
	case "check":
		rep, err := haCheckConfigured(cfg)
		if err != nil {
			return err
		}
		return printHA(rep, asJSON, func() { printReport(rep) })
	case "status":
		rep, err := haStatusLive(cfg)
		if err != nil {
			return err
		}
		return printHA(rep, asJSON, func() { printReport(rep) })
	case "qdevice":
		return runHAQDevice(cfg, flagString(rest, "--host"), flagString(rest, "--user"))
	case "test":
		if hasFlag(rest, "--all") {
			return runHATestAll(cfg, hasFlag(rest, "--yes"))
		}
		return runHATest(cfg, flagString(rest, "--node"), hasFlag(rest, "--yes"))
	default:
		return fmt.Errorf("%s", haUsage)
	}
}

func printHA(v any, asJSON bool, text func()) error {
	if asJSON {
		b, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(b))
		return nil
	}
	text()
	return nil
}

func haDiscover(cfg runtimeConfig) (ha.Discovery, error) {
	out, err := pveSSH(cfg, ha.DiscoveryScript)
	if err != nil && strings.TrimSpace(out) == "" {
		return ha.Discovery{}, fmt.Errorf("query Proxmox host: %w", err)
	}
	return ha.ParseDiscovery(out)
}

func printDiscovery(d ha.Discovery) {
	if d.Cluster != "" {
		fmt.Printf("Proxmox cluster %q, quorate=%v votes=%d/%d qdevice=%v\n", d.Cluster, d.Quorum.Quorate, d.Quorum.Total, d.Quorum.Expected, d.Quorum.QDevice)
	} else {
		fmt.Println("Standalone Proxmox node (no cluster)")
	}
	for _, n := range d.Nodes {
		fmt.Printf("  %-12s %-15s online=%-5v %5.1f GB free of %5.1f GB  %d CPUs\n", n.Name, n.IP, n.Online,
			float64(n.MemFreeMiB())/1024, float64(n.MemTotal)/(1<<30), n.CPUs)
	}
	for _, s := range d.Storages {
		fmt.Printf("  storage %-12s %-8s shared=%v\n", s.Name, s.Type, s.Shared)
	}
}

func printReport(rep ha.Report) {
	fmt.Println(rep.Summary)
	for _, imp := range rep.Impacts {
		fmt.Printf("  if %-16s fails: %-8s etcd %d/%d  API ok=%v  apps ok=%v  pve quorum=%v\n", imp.Host, imp.Verdict, imp.EtcdLeft, imp.EtcdTotal, imp.APIOK, imp.AppsOK, imp.PVEQuorumOK)
		for _, n := range imp.Notes {
			fmt.Println("      - " + n)
		}
	}
	for _, a := range rep.Advice {
		fmt.Println("  → " + a)
	}
}

// pveVotes returns the Proxmox nodes that hold a corosync vote.
func pveVotes(d ha.Discovery) []string {
	out := make([]string, 0, len(d.Nodes))
	for _, n := range d.Nodes {
		out = append(out, n.Name)
	}
	return out
}

func localStorageOnly(cfg runtimeConfig) bool {
	return !envBool(cfg, "ADDON_LONGHORN", false)
}

type haSuggestion struct {
	Placement ha.Placement `json:"placement"`
	Report    ha.Report    `json:"report"`
	Discovery ha.Discovery `json:"discovery"`
}

func runHASuggest(cfg runtimeConfig, args []string, asJSON bool) error {
	d, err := haDiscover(cfg)
	if err != nil {
		return err
	}
	o := ha.PlanOptions{
		ExternalCPs:  flagInt(args, "--external", 0),
		Workers:      flagInt(args, "--workers", 2),
		CPMemMiB:     flagInt(args, "--cp-mem", 3072),
		WorkerMemMiB: flagInt(args, "--worker-mem", 4096),
		LBMemMiB:     flagInt(args, "--lb-mem", 512),
		LBCount:      flagInt(args, "--lb-count", 2),
	}
	if h := flagString(args, "--hosts"); h != "" {
		o.Hosts = strings.Split(h, ",")
	}
	p := ha.Place(d, o)
	var ext []string
	for i := 0; i < o.ExternalCPs; i++ {
		ext = append(ext, fmt.Sprintf("device-%d", i+1))
	}
	rep := ha.Analyze(ha.Input{
		Members:      ha.Members(cfg.ClusterName, p, ext, o.CPMemMiB, o.WorkerMemMiB, o.LBMemMiB),
		PVEVotes:     pveVotes(d),
		QDevice:      d.Quorum.QDevice || (o.ExternalCPs > 0 && len(d.Nodes) == 2), // the wizard sets the QDevice up on the same device
		LBEnabled:    true,
		LocalStorage: !hasFlag(args, "--longhorn"),
	})
	s := haSuggestion{Placement: p, Report: rep, Discovery: d}
	return printHA(s, asJSON, func() {
		fmt.Printf("control planes: %s\nload balancers: %s\nworkers: %s\n", strings.Join(p.CPNodes, ", "), strings.Join(p.LBNodes, ", "), strings.Join(p.WorkerNodes, ", "))
		for _, pr := range p.Problems {
			fmt.Println("  ! " + pr)
		}
		printReport(rep)
	})
}

// membersFromPlan converts the configured VM plan into analysis members.
func membersFromPlan(cfg runtimeConfig) []ha.Member {
	out := make([]ha.Member, 0, cfg.CPCount+cfg.WorkerCount+2)
	for _, p := range installpkg.BuildVMPlan(cfg) {
		role := ha.RoleWorker
		switch p.Role {
		case cluster.RoleCP:
			role = ha.RoleCP
		case cluster.RoleLB:
			role = ha.RoleLB
		}
		out = append(out, ha.Member{Name: p.Name, Role: role, Host: p.Node, MemMiB: p.Memory})
	}
	for i, ip := range cfg.ExternalCPIPs() {
		out = append(out, ha.Member{Name: fmt.Sprintf("%s-ext-cp-%d", cfg.ClusterName, i+1), Role: ha.RoleExtCP, Host: "extern " + ip})
	}
	return out
}

func haInput(cfg runtimeConfig, members []ha.Member, d ha.Discovery) ha.Input {
	return ha.Input{
		Members:       members,
		PVEVotes:      pveVotes(d),
		QDevice:       d.Quorum.QDevice,
		LBEnabled:     cfg.LBEnabled,
		CPSchedulable: cfg.WorkerCount == 0,
		LocalStorage:  localStorageOnly(cfg),
	}
}

func haCheckConfigured(cfg runtimeConfig) (ha.Report, error) {
	d, err := haDiscover(cfg)
	if err != nil {
		return ha.Report{}, err
	}
	return ha.Analyze(haInput(cfg, membersFromPlan(cfg), d)), nil
}

// haStatusLive uses the real location of the cluster VMs (after migrations or
// Proxmox HA moves) instead of the plan.
func haStatusLive(cfg runtimeConfig) (ha.Report, error) {
	d, err := haDiscover(cfg)
	if err != nil {
		return ha.Report{}, err
	}
	where := map[string]string{}
	for _, g := range d.Guests {
		if g.Type == "qemu" {
			where[g.Name] = g.Node
		}
	}
	members := membersFromPlan(cfg)
	for i := range members {
		if n, ok := where[members[i].Name]; ok {
			members[i].Host = n
		}
	}
	// external control planes that joined but are not in CP_EXTERNAL_IPS yet
	if out, err := kubectlRun(cfg, "get", "nodes", "-l", "proxkube.io/external=true,node-role.kubernetes.io/control-plane", "-o",
		"jsonpath={range .items[*]}{.metadata.name}{\" \"}{.status.addresses[?(@.type==\"InternalIP\")].address}{\"\\n\"}{end}"); err == nil {
		known := map[string]bool{}
		for _, ip := range cfg.ExternalCPIPs() {
			known[ip] = true
		}
		for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
			f := strings.Fields(l)
			if len(f) == 2 && !known[f[1]] {
				members = append(members, ha.Member{Name: f[0], Role: ha.RoleExtCP, Host: "extern " + f[1]})
			}
		}
	}
	rep := ha.Analyze(haInput(cfg, members, d))
	if node := dnsNode(cfg); node != "" {
		rep.Advice = append(rep.Advice, "DNS runs only on "+node+". While it is down, the apps do not find each other. Spread it: kubectl -n kube-system rollout restart deployment/coredns")
	}
	return rep, nil
}

// ── QDevice ──────────────────────────────────────────────────────────────────

// runHAQDevice gives a two-node Proxmox cluster its third vote: corosync-qnetd
// on the device, corosync-qdevice on every node, `pvecm qdevice setup`. The
// Proxmox host's root key is authorized on the device first, so pvecm can
// connect without a password prompt.
func runHAQDevice(cfg runtimeConfig, host, user string) error {
	if host == "" || user == "" || strings.ContainsAny(host+user, " ;&|$`'\"") {
		return fmt.Errorf("usage: proxkube ha qdevice --host <ip> --user <ssh-user>")
	}
	d, err := haDiscover(cfg)
	if err != nil {
		return err
	}
	if d.Cluster == "" {
		return fmt.Errorf("the Proxmox host is not part of a cluster – create it first (Datacenter → Cluster)")
	}
	if d.Quorum.QDevice {
		fmt.Println("✓ QDevice already configured")
		return nil
	}
	if len(d.Nodes)%2 == 1 {
		return fmt.Errorf("%d Proxmox nodes – a QDevice only helps with an even number of nodes", len(d.Nodes))
	}
	if err := qdevicePrepareDevice(cfg, host, user); err != nil {
		return err
	}
	if err := qdeviceInstallOnNodes(cfg, d.Nodes); err != nil {
		return err
	}
	fmt.Println("→ pvecm qdevice setup…")
	out, err := pveSSH(cfg, fmt.Sprintf("ssh-keyscan -H %s >> /root/.ssh/known_hosts 2>/dev/null; pvecm qdevice setup %s -f 2>&1", host, host))
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if strings.TrimSpace(l) != "" {
			fmt.Println("  " + l)
		}
	}
	if err != nil {
		return fmt.Errorf("pvecm qdevice setup: %w", err)
	}
	if d2, err := haDiscover(cfg); err == nil && d2.Quorum.QDevice {
		fmt.Printf("✓ QDevice active – votes %d/%d\n", d2.Quorum.Total, d2.Quorum.Expected)
	}
	return nil
}

// qdevicePrepareDevice installs corosync-qnetd on the device and authorizes
// the Proxmox host's root key there.
func qdevicePrepareDevice(cfg runtimeConfig, host, user string) error {
	dev := cfg
	dev.TemplateUser = user
	run := func(cmd string) (string, error) { return vmSSH(dev, host, cmd) }
	fmt.Printf("→ Installing corosync-qnetd on %s…\n", host)
	if out, err := run("sudo -n true && (dpkg -s corosync-qnetd >/dev/null 2>&1 || (sudo apt-get update -qq && sudo DEBIAN_FRONTEND=noninteractive apt-get install -y -qq corosync-qnetd))"); err != nil {
		return fmt.Errorf("install corosync-qnetd (passwordless sudo and Debian/Ubuntu needed): %w\n%s", err, out)
	}
	fmt.Println("→ Authorizing the Proxmox root key on the device…")
	pub, err := pveSSH(cfg, "cat /root/.ssh/id_rsa.pub 2>/dev/null || cat /root/.ssh/id_ed25519.pub")
	pub = strings.TrimSpace(pub)
	if err != nil || !strings.HasPrefix(pub, "ssh-") {
		return fmt.Errorf("read root public key on the Proxmox host: %w", err)
	}
	if out, err := run(fmt.Sprintf("sudo mkdir -p /root/.ssh && sudo chmod 700 /root/.ssh && (sudo grep -qF %s /root/.ssh/authorized_keys 2>/dev/null || echo %s | sudo tee -a /root/.ssh/authorized_keys >/dev/null)",
		installpkg.ShellEscape(pub), installpkg.ShellEscape(pub))); err != nil {
		return fmt.Errorf("authorize key: %w\n%s", err, out)
	}
	return nil
}

// qdeviceInstallOnNodes installs corosync-qdevice on every Proxmox node (the
// other nodes are reached from the local one – cluster nodes trust each other).
func qdeviceInstallOnNodes(cfg runtimeConfig, nodes []ha.PVENode) error {
	for _, n := range nodes {
		fmt.Printf("→ Installing corosync-qdevice on %s…\n", n.Name)
		cmd := "DEBIAN_FRONTEND=noninteractive apt-get install -y -qq corosync-qdevice"
		if !n.Local {
			cmd = fmt.Sprintf("ssh -o BatchMode=yes -o StrictHostKeyChecking=accept-new root@%s %s", n.IP, installpkg.ShellEscape(cmd))
		}
		if out, err := pveSSH(cfg, cmd); err != nil {
			return fmt.Errorf("%s: %w\n%s", n.Name, err, out)
		}
	}
	return nil
}

// ── failover drill ───────────────────────────────────────────────────────────

func runHATest(cfg runtimeConfig, node string, yes bool) error {
	if node == "" {
		return fmt.Errorf("usage: proxkube ha test --node <proxmox-node> [--yes]")
	}
	imp, err := haImpactOf(cfg, node)
	if err != nil {
		return err
	}
	if imp.Verdict == "down" && !yes {
		return fmt.Errorf("a failure of %s would stop the cluster (%s) – not testing; fix the placement first or pass --yes", node, strings.Join(imp.Notes, " "))
	}
	pc, err := newProxmoxClient(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Minute)
	defer cancel()
	targets, err := haTargets(ctx, pc, node, imp.Lost)
	if err != nil {
		return err
	}
	fmt.Printf("Failover drill: %s fails – powering off %d VM(s) hard (like a power cut)\n", node, len(targets))
	for _, v := range targets {
		fmt.Printf("  → stop %s (%d)\n", v.Name, v.VMID)
		if err := pc.StopVM(ctx, node, v.VMID); err != nil {
			fmt.Printf("    ⚠ %v\n", err)
		}
	}
	defer haRestore(ctx, pc, node, targets)

	apiBack := haWaitAPI(cfg, 3*time.Minute)
	if apiBack == 0 {
		fmt.Println("✗ API not reachable within 3 minutes")
	} else {
		fmt.Printf("✓ API answered after %s\n", apiBack.Round(time.Second))
	}
	if ready, total, err := haNodeCounts(cfg); err == nil {
		fmt.Printf("  nodes: %d/%d Ready (the stopped ones turn NotReady after ~40 s)\n", ready, total)
	}
	if apiBack == 0 {
		return fmt.Errorf("failover drill failed: the cluster did not survive the loss of %s", node)
	}
	fmt.Printf("✓ The cluster survived the loss of %s\n", node)
	return nil
}

func haImpactOf(cfg runtimeConfig, node string) (ha.Impact, error) {
	rep, err := haStatusLive(cfg)
	if err != nil {
		return ha.Impact{}, err
	}
	for _, imp := range rep.Impacts {
		if imp.Host == node && len(imp.Lost) > 0 {
			return imp, nil
		}
	}
	return ha.Impact{}, fmt.Errorf("no cluster VMs on %s", node)
}

func haTargets(ctx context.Context, pc proxmox.Client, node string, names []string) ([]proxmox.PlacedVM, error) {
	vms, err := proxmox.ListAllVMs(ctx, pc, []string{node})
	if err != nil {
		return nil, err
	}
	lost := map[string]bool{}
	for _, n := range names {
		lost[n] = true
	}
	var targets []proxmox.PlacedVM
	for _, v := range vms {
		if lost[v.Name] {
			targets = append(targets, v)
		}
	}
	return targets, nil
}

// haWaitAPI polls /readyz through the cluster address; 0 = not reachable in time.
func haWaitAPI(cfg runtimeConfig, limit time.Duration) time.Duration {
	fmt.Println("→ Checking the Kubernetes API through the cluster address…")
	start := time.Now()
	for time.Since(start) < limit {
		if out, err := kubectlRunTimeout(cfg, 10*time.Second, "get", "--raw", "/readyz"); err == nil && strings.Contains(out, "ok") {
			return max(time.Since(start), time.Second)
		}
		time.Sleep(5 * time.Second)
	}
	return 0
}

func haNodeCounts(cfg runtimeConfig) (ready, total int, err error) {
	out, err := kubectlRun(cfg, "get", "nodes", "--no-headers")
	if err != nil {
		return 0, 0, err
	}
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if f := strings.Fields(l); len(f) >= 2 {
			total++
			if f[1] == "Ready" {
				ready++
			}
		}
	}
	return ready, total, nil
}

// haRestore starts the stopped VMs again and waits for their nodes.
func haRestore(ctx context.Context, pc proxmox.Client, node string, vms []proxmox.PlacedVM) {
	fmt.Println("→ Starting the VMs again…")
	for _, v := range vms {
		if err := pc.StartVM(ctx, node, v.VMID); err != nil {
			fmt.Printf("  ⚠ start %s: %v\n", v.Name, err)
		} else {
			fmt.Printf("  ✓ %s started\n", v.Name)
		}
	}
}
