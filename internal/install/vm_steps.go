package install

// vm_steps.go — Proxmox-level install steps: VM cleanup, template check,
// VM creation, start, SSH wait, load balancer setup, K8s package install.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/cluster"
	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/proxmox"
)

// destroyClusterVMsParallel destroys all cluster VMs concurrently and logs results.
func destroyClusterVMsParallel(deps Deps, r Reporter, cfg core.Config, pc proxmox.Client, vms []DestroyVM) {
	type result struct {
		vmid int
		name string
		err  error
	}
	results := make(chan result, len(vms))
	for _, vm := range vms {
		vm := vm
		go func() {
			r.StepEvent(fmt.Sprintf("  - destroying %s (VMID %d)", vm.Name, vm.VMID))
			err := deps.DestroyVM(cfg, pc, vm)
			results <- result{vmid: vm.VMID, name: vm.Name, err: err}
		}()
	}
	for range vms {
		res := <-results
		if res.err != nil {
			r.StepEvent(fmt.Sprintf("  - warn: %s (VMID %d): %v", res.name, res.vmid, res.err))
		} else {
			r.StepEvent(fmt.Sprintf("  - ✓ removed %s (VMID %d)", res.name, res.vmid))
		}
	}
}

// waitForVMIDsGone polls Proxmox until none of the given VMIDs appear in inventory.
func waitForVMIDsGone(ctx context.Context, r Reporter, pc proxmox.Client, node string, deletedIDs map[int]bool) error {
	r.StepEvent("  - waiting for Proxmox to confirm all VMIDs are gone...")
	deadline := time.Now().Add(60 * time.Second)
	for {
		existing, err := pc.ListQemuVMs(ctx, node)
		if err == nil {
			remaining := []int{}
			for _, vm := range existing {
				if deletedIDs[vm.VMID] {
					remaining = append(remaining, vm.VMID)
				}
			}
			if len(remaining) == 0 {
				return nil
			}
			r.StepEvent(fmt.Sprintf("  - still present: %v", remaining))
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timeout waiting for VMIDs to be removed from Proxmox inventory")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

// template is the one proxkube makes; its name ends with "-template".
func template(cfg core.Config) DestroyVM {
	return DestroyVM{VMID: cfg.TemplateVMID, Name: "*-template", Node: cfg.ProxmoxNode}
}

// StepReinstallCleanup destroys all cluster VMs and the template, then waits
// for Proxmox to confirm they are gone.
func StepReinstallCleanup(deps Deps) func(context.Context, core.Config, proxmox.Client, Options, Reporter) error {
	return func(ctx context.Context, cfg core.Config, pc proxmox.Client, opts Options, r Reporter) error {
		vms := deps.DestroyVMPlan(cfg)
		destroyClusterVMsParallel(deps, r, cfg, pc, vms)

		auto := cfg.EnvBool("TEMPLATE_AUTO_CREATE", true)
		if !auto {
			r.StepEvent(fmt.Sprintf("  - template VMID %d stays: it was not made by proxkube", cfg.TemplateVMID))
		} else if err := deps.DestroyVM(cfg, pc, template(cfg)); err != nil {
			r.StepEvent(fmt.Sprintf("  - warn: template VMID %d: %v", cfg.TemplateVMID, err))
		} else {
			r.StepEvent(fmt.Sprintf("  - ✓ removed template (VMID %d)", cfg.TemplateVMID))
		}

		deletedIDs := make(map[int]bool, len(vms)+1)
		for _, vm := range vms {
			deletedIDs[vm.VMID] = true
		}
		deletedIDs[cfg.TemplateVMID] = auto

		if err := waitForVMIDsGone(ctx, r, pc, cfg.ProxmoxNode, deletedIDs); err != nil {
			return err
		}

		deps.CleanupKnownHostsLocal(cfg)
		deps.CleanupKubeConfigContextLocal(cfg)
		if cfg.KubectlOnProxmox {
			deps.CleanupKnownHostsOnProxmox(cfg)
			r.StepEvent("  - removing kubectl config from Proxmox host")
			deps.CleanupKubectlOnProxmox(cfg)
		}
		r.StepEvent("  - cleanup complete")
		return nil
	}
}

// StepEnsureSSHKey generates a new SSH keypair on the Proxmox host if missing.
func StepEnsureSSHKey(deps Deps) func(context.Context, core.Config, proxmox.Client, Options, Reporter) error {
	return func(_ context.Context, cfg core.Config, _ proxmox.Client, _ Options, r Reporter) error {
		privKey := core.ExpandHome(cfg.ProxmoxSSHKey)
		pubKey := core.ExpandHome(cfg.TemplateSSHKeyFile)

		if _, err := os.Stat(privKey); err == nil {
			r.StepEvent(fmt.Sprintf("  - SSH keypair exists (%s)", privKey))
			return nil
		}

		r.StepEvent(fmt.Sprintf("  - SSH keypair not found, generating %s", privKey))
		if err := os.MkdirAll(filepath.Dir(privKey), 0700); err != nil {
			return fmt.Errorf("create .ssh dir: %w", err)
		}
		if _, err := deps.PveSSH(cfg, fmt.Sprintf(
			"ssh-keygen -t ed25519 -N '' -f %s -C proxkube@pve",
			ShellEscape(privKey),
		)); err != nil {
			return fmt.Errorf("ssh-keygen: %w", err)
		}

		authKeys := filepath.Join(filepath.Dir(privKey), "authorized_keys")
		if _, err := deps.PveSSH(cfg, fmt.Sprintf(
			"grep -qxFf %s %s 2>/dev/null || cat %s >> %s",
			ShellEscape(pubKey), ShellEscape(authKeys),
			ShellEscape(pubKey), ShellEscape(authKeys),
		)); err != nil {
			r.StepEvent(fmt.Sprintf("  - WARN: could not add key to authorized_keys: %v", err))
		}
		if err := os.Chmod(authKeys, 0600); err == nil {
			r.StepEvent("  - ✓ public key added to authorized_keys")
		}
		r.StepEvent(fmt.Sprintf("  - ✓ SSH keypair generated (%s)", privKey))
		return nil
	}
}

// StepPreflightVMIDConflicts checks for VMID conflicts on the Proxmox node.
func StepPreflightVMIDConflicts(deps Deps) func(context.Context, core.Config, proxmox.Client, Options, Reporter) error {
	return func(ctx context.Context, cfg core.Config, pc proxmox.Client, opts Options, r Reporter) error {
		nodes := proxmox.SearchNodes(ctx, pc, cfg.ProxmoxNode, cfg.ProxmoxNodes, cfg.CPPveNodes, cfg.WorkerPveNodes, cfg.LBPveNodes)
		r.StepEvent(fmt.Sprintf("  - querying existing VMs on %s", strings.Join(nodes, ", ")))
		Emit(r, Event{T: "hosts", Nodes: nodes})
		vms, err := proxmox.ListAllVMs(ctx, pc, nodes)
		if err != nil {
			return err
		}
		if vms, err = removeUnfinished(ctx, deps, cfg, pc, opts.unfinished, vms, r); err != nil {
			return err
		}
		used, names := map[int]string{}, map[string]int{}
		for _, vm := range vms {
			used[vm.VMID] = vm.Name + " on " + vm.Node
			names[strings.TrimSpace(vm.Name)] = vm.VMID
		}
		required := map[int]string{}
		for _, p := range BuildVMPlan(cfg) {
			required[p.VMID] = p.Name
		}
		r.StepEvent(fmt.Sprintf("  - checking %d required VMIDs for conflicts", len(required)))
		conflicts := make([]string, 0)
		keys := make([]int, 0, len(required))
		for vmid := range required {
			keys = append(keys, vmid)
		}
		sort.Ints(keys)
		for _, vmid := range keys {
			if existing, ok := used[vmid]; ok {
				conflicts = append(conflicts, fmt.Sprintf("VMID %d already used by %s", vmid, existing))
			} else if id, ok := names[required[vmid]]; ok {
				conflicts = append(conflicts, fmt.Sprintf("%s already exists with VMID %d", required[vmid], id))
			}
		}
		if len(conflicts) > 0 {
			return fmt.Errorf("the cluster is already there, or other VMs use its numbers: %s. Nothing was changed. To replace the cluster with all its data: install --reinstall. For other numbers change CP_VMID_START, WORKER_VMID_START and LB_VMID", strings.Join(conflicts, ", "))
		}
		r.StepEvent("  - ✓ no VMID conflicts")
		return nil
	}
}

// HetznerIngressIP is the VM that receives ports 80/443 of the public address:
// the first worker, or the control plane of a single-node cluster.
func HetznerIngressIP(cfg core.Config) string {
	privateNet := strings.TrimSpace(cfg.EnvString("HETZNER_PRIVATE_NET"))
	if privateNet == "" {
		privateNet = "10.10.10"
	}
	first := func(key, fallback string) string {
		if v := strings.TrimSpace(cfg.EnvString(key)); v != "" {
			return v
		}
		return privateNet + fallback
	}
	if cfg.WorkerCount == 0 {
		return first("CP_IP_START", ".200")
	}
	return first("WORKER_IP_START", ".210")
}

// hetznerAPIIP is where port 6443 of the public addresses leads.
func hetznerAPIIP(cfg core.Config) string {
	switch {
	case cfg.LBPair():
		return strings.TrimSpace(cfg.LBVIP)
	case cfg.LBEnabled && strings.TrimSpace(cfg.LBIP) != "":
		return strings.TrimSpace(cfg.LBIP)
	}
	return core.IncrementIPv4(cfg.CPIPStart, 0)
}

// HetznerForward is one port forwarded from the public address into the cluster.
type HetznerForward struct {
	Port   int
	IP     string
	Target int
}

// HetznerForwards lists the forwarded ports. With a load balancer pair the web
// traffic goes to its virtual address too, so no single worker is needed.
func HetznerForwards(cfg core.Config) []HetznerForward {
	web, http, https := HetznerIngressIP(cfg), 30080, 30443
	if cfg.LBPair() {
		web, http, https = strings.TrimSpace(cfg.LBVIP), 80, 443
	}
	return []HetznerForward{{80, web, http}, {443, web, https}, {6443, hetznerAPIIP(cfg), 6443}}
}

// StepEnsureHostNetwork configures vmbr1, NAT and port forwards on every
// Proxmox host of a Hetzner deployment (no-op for other targets).
func StepEnsureHostNetwork(deps Deps) func(context.Context, core.Config, proxmox.Client, Options, Reporter) error {
	return func(_ context.Context, cfg core.Config, _ proxmox.Client, _ Options, r Reporter) error {
		if strings.ToLower(strings.TrimSpace(cfg.EnvString("DEPLOY_TARGET"))) != "hetzner" {
			return nil
		}
		hosts := cfg.HetznerHosts()
		if len(hosts) == 0 {
			return ensureHostNetwork(deps, cfg, r)
		}
		for _, h := range hosts {
			r.StepEvent(fmt.Sprintf("  - host %s (%s)", h.Node, h.IP))
			if err := ensureHostNetwork(deps, cfg.OnHost(h), r); err != nil {
				return fmt.Errorf("%s: %w", h.Node, err)
			}
		}
		return nil
	}
}

func ensureHostNetwork(deps Deps, cfg core.Config, r Reporter) error {
	privateNet := strings.TrimSpace(cfg.EnvString("HETZNER_PRIVATE_NET"))
	if privateNet == "" {
		privateNet = "10.10.10"
	}
	vmGW := strings.TrimSpace(cfg.EnvString("HETZNER_VM_GW"))
	if vmGW == "" {
		vmGW = privateNet + ".1"
	}
	r.StepEvent("  - ensuring vmbr1 and NAT on Proxmox host")
	bridgeBlock := fmt.Sprintf(`
grep -q '^auto vmbr1' /etc/network/interfaces || cat >> /etc/network/interfaces <<'EOF'

auto vmbr1
iface vmbr1 inet static
    address %s/24
    bridge-ports none
    bridge-stp off
    bridge-fd 0
EOF
ifup vmbr1 2>/dev/null || true
`, vmGW)
	if _, err := deps.PveSSH(cfg, "bash -lc "+ShellEscape(bridgeBlock)); err != nil {
		return fmt.Errorf("ensure vmbr1: %w", err)
	}
	natCmd := fmt.Sprintf(
		`bash -lc 'echo 1 > /proc/sys/net/ipv4/ip_forward; echo "net.ipv4.ip_forward=1" > /etc/sysctl.d/99-proxkube.conf; mkdir -p /etc/iptables; iptables -t nat -C POSTROUTING -s %[1]s.0/24 ! -o vmbr1 -j MASQUERADE 2>/dev/null || iptables -t nat -A POSTROUTING -s %[1]s.0/24 ! -o vmbr1 -j MASQUERADE; iptables -C FORWARD -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu 2>/dev/null || iptables -I FORWARD -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu; iptables-save > /etc/iptables/rules.v4 2>/dev/null || true'`,
		privateNet,
	)
	if _, err := deps.PveSSH(cfg, natCmd); err != nil {
		return fmt.Errorf("ensure nat: %w", err)
	}
	r.StepEvent(fmt.Sprintf("  - vmbr1, NAT and MSS-clamping ready (%s.0/24)", privateNet))

	var rules strings.Builder
	for _, f := range HetznerForwards(cfg) {
		r.StepEvent(fmt.Sprintf("  - forwarding :%d → %s:%d", f.Port, f.IP, f.Target))
		fmt.Fprintf(&rules, "add_rule PREROUTING ! -i vmbr1 -p tcp --dport %d -j DNAT --to-destination %s:%d\n", f.Port, f.IP, f.Target)
		fmt.Fprintf(&rules, "add_fwd FORWARD -p tcp -d %s --dport %d -j ACCEPT\n", f.IP, f.Target)
		fmt.Fprintf(&rules, "add_rule POSTROUTING -p tcp -d %s --dport %d -j MASQUERADE\n", f.IP, f.Target)
	}
	fwdCmd := `bash -lc '
add_rule() {
  iptables -t nat -C "$@" 2>/dev/null || iptables -t nat -A "$@"
}
add_fwd() {
  iptables -C "$@" 2>/dev/null || iptables -A "$@"
}
` + rules.String() + `iptables-save > /etc/iptables/rules.v4 2>/dev/null || true
'`
	if _, err := deps.PveSSH(cfg, fwdCmd); err != nil {
		r.StepEvent(fmt.Sprintf("  - warn: port-forward rule: %v", err))
	}
	return nil
}

// StepTemplateExists checks whether the template VM exists and optionally
// auto-creates it when TEMPLATE_AUTO_CREATE=true.
func StepTemplateExists(deps Deps) func(context.Context, core.Config, proxmox.Client, Options, Reporter) error {
	return func(ctx context.Context, cfg core.Config, pc proxmox.Client, _ Options, r Reporter) error {
		vms, err := pc.ListQemuVMs(ctx, cfg.ProxmoxNode)
		if err != nil {
			return err
		}
		for _, vm := range vms {
			if vm.VMID == cfg.TemplateVMID {
				r.StepEvent(fmt.Sprintf("  - template VMID %d exists", cfg.TemplateVMID))
				return nil
			}
		}
		if !cfg.EnvBool("TEMPLATE_AUTO_CREATE", true) {
			return fmt.Errorf("template vmid %d not found on node %s (set TEMPLATE_AUTO_CREATE=true to auto-create)", cfg.TemplateVMID, cfg.ProxmoxNode)
		}
		r.StepEvent(fmt.Sprintf("  - template VMID %d not found, auto-creating", cfg.TemplateVMID))
		if err := deps.CreateTemplateOnProxmox(cfg); err != nil {
			// half a template would pass for a finished one next time
			if derr := deps.DestroyVM(cfg, pc, template(cfg)); derr != nil {
				r.StepEvent(fmt.Sprintf("  - warn: could not remove the unfinished template %d: %v", cfg.TemplateVMID, derr))
			}
			return err
		}
		return nil
	}
}

// vmCreator holds shared state for parallel VM creation in StepCreateVMs.
type vmCreator struct {
	ctx      context.Context
	cfg      core.Config
	pc       proxmox.Client
	deps     Deps
	r        Reporter
	sshKey   string
	existing map[int]bool
	cloneSem chan struct{}
	resizeMu *sync.Mutex
}

func (vc *vmCreator) enableAgent(p VMPlan) {
	sctx, cancel := context.WithTimeout(vc.ctx, 20*time.Second)
	defer cancel()
	if err := vc.pc.SetVMConfig(sctx, p.Node, p.VMID, map[string]string{"agent": proxmox.Agent}); err != nil {
		vc.r.StepEvent(fmt.Sprintf("  - warn: could not enable QEMU agent on %s (%d): %v", p.Name, p.VMID, err))
	}
}

func (vc *vmCreator) createOne(p VMPlan) error {
	if vc.existing[p.VMID] {
		vc.r.StepEvent(fmt.Sprintf("  - VM %s (%d) already exists, ensuring QEMU agent is enabled", p.Name, p.VMID))
		vc.enableAgent(p)
		return nil
	}
	vc.r.StepEvent(fmt.Sprintf("  - cloning %s (VMID %d) on node %s", p.Name, p.VMID, p.Node))
	EmitVM(vc.r, p, "cloning")
	select {
	case vc.cloneSem <- struct{}{}:
	case <-vc.ctx.Done():
		return vc.ctx.Err()
	}
	err := CloneToNode(vc.ctx, vc.r, vc.pc, vc.cfg, p.VMID, p.Name, p.Node)
	<-vc.cloneSem
	if err != nil {
		return err
	}
	if strings.TrimSpace(p.IP) == "" || strings.TrimSpace(p.Mask) == "" {
		if strings.HasSuffix(p.Name, "-lb") {
			return fmt.Errorf("missing LB network config for %s: set LB_IP and LB_NETMASK (or disable LB)", p.Name)
		}
		return fmt.Errorf("missing network config for %s: set *_IP_START and *_NETMASK", p.Name)
	}
	ipConfig := fmt.Sprintf("ip=%s/%s", strings.TrimSpace(p.IP), strings.TrimSpace(p.Mask))
	if strings.TrimSpace(p.Gateway) != "" {
		ipConfig += ",gw=" + strings.TrimSpace(p.Gateway)
	}
	params := BuildVMCloudInitParams(p.Cores, p.Memory, vc.cfg.VMCPUType, ipConfig, vc.cfg.TemplateUser, p.DNS)
	params["startup"] = StartupOrder(p.Role)
	vc.r.StepEvent(fmt.Sprintf("  - configuring cloud-init for %s", p.Name))
	if err := ProxmoxRetryLock(vc.ctx, vc.r, 12, func(rctx context.Context) error {
		sctx, cancel := context.WithTimeout(rctx, 45*time.Second)
		defer cancel()
		return vc.pc.SetVMConfig(sctx, p.Node, p.VMID, params)
	}); err != nil {
		return err
	}
	vc.r.StepEvent(fmt.Sprintf("  - setting SSH key for %s", p.Name))
	if err := vc.deps.SetVMSSHKey(vc.deps.NewPVERunner(vc.cfg), vc.cfg, p.Node, p.VMID, vc.sshKey); err != nil {
		return err
	}
	if err := vc.deps.VerifyVMCloudInitAccess(vc.cfg, p.Node, p.VMID, strings.TrimSpace(vc.cfg.TemplateUser)); err != nil {
		return fmt.Errorf("verify cloud-init access for %s (%d): %w", p.Name, p.VMID, err)
	}
	if err := vc.resizeDisk(p); err != nil {
		return err
	}
	vc.r.StepEvent(fmt.Sprintf("  - ✓ %s created (VMID %d)", p.Name, p.VMID))
	EmitVM(vc.r, p, "created")
	return nil
}

func (vc *vmCreator) resizeDisk(p VMPlan) error {
	if !strings.HasPrefix(p.Disk, "+") {
		cctx, ccancel := context.WithTimeout(vc.ctx, 20*time.Second)
		currentSize, err := vc.pc.GetVMDiskSize(cctx, p.Node, p.VMID, "scsi0")
		ccancel()
		if err == nil && currentSize != "" {
			curBytes, cerr := ParseDiskSizeBytes(currentSize)
			tgtBytes, terr := ParseDiskSizeBytes(p.Disk)
			if cerr == nil && terr == nil && tgtBytes <= curBytes {
				vc.r.StepEvent(fmt.Sprintf("  - skipping resize for %s: disk already %s (target %s)", p.Name, currentSize, p.Disk))
				return nil
			}
		}
	}
	vc.r.StepEvent(fmt.Sprintf("  - resizing disk for %s to %s", p.Name, p.Disk))
	vc.resizeMu.Lock()
	resizeErr := ProxmoxRetryLock(vc.ctx, vc.r, 12, func(rctx context.Context) error {
		sctx, cancel := context.WithTimeout(rctx, 300*time.Second)
		defer cancel()
		return vc.pc.ResizeVM(sctx, p.Node, p.VMID, "scsi0", p.Disk)
	})
	vc.resizeMu.Unlock()
	return resizeErr
}

// CloneToNode clones the template (on PROXMOX_NODE) into vmid on node. A VM
// for another node of a Proxmox cluster is cloned straight there when the
// storage is shared; with local storage (the usual homelab) Proxmox refuses
// that, so it is cloned locally and migrated offline with its disks – no
// shared storage and no per-node template needed.
func CloneToNode(ctx context.Context, r Reporter, pc proxmox.Client, cfg core.Config, vmid int, name, node string) error {
	src := cfg.ProxmoxNode
	clone := func(target string) error {
		return ProxmoxRetryLock(ctx, r, 8, func(rctx context.Context) error {
			// a new server still mirrors its disks, which slows cloning down a lot
			cctx, cancel := context.WithTimeout(rctx, 30*time.Minute)
			defer cancel()
			return pc.CloneVM(cctx, src, cfg.TemplateVMID, vmid, name, cfg.ProxmoxStorage, cfg.DiskFormat, target, cfg.BuildMark)
		})
	}
	if node == "" || node == src {
		return clone(src)
	}
	directErr := clone(node)
	if directErr == nil {
		return nil
	}
	if strings.Contains(directErr.Error(), "non-shared storage") { // the usual case, nothing is wrong
		r.StepEvent(fmt.Sprintf("  - %s: cloning on %s, then moving it to %s (every server has its own disks)", name, src, node))
	} else {
		r.StepEvent(fmt.Sprintf("  - direct clone to %s not possible (%v) – cloning on %s and migrating", node, firstLine(directErr.Error()), src))
	}
	if err := clone(src); err != nil {
		return err
	}
	r.StepEvent(fmt.Sprintf("  - migrating %s (VMID %d) to node %s (copies the disk once)", name, vmid, node))
	Emit(r, Event{T: "vm", Name: name, VMID: vmid, Node: node, Role: RoleFromName(name), State: "migrating"})
	return ProxmoxRetryLock(ctx, r, 4, func(rctx context.Context) error {
		mctx, cancel := context.WithTimeout(rctx, 30*time.Minute)
		defer cancel()
		return pc.MigrateVM(mctx, src, vmid, node, cfg.ProxmoxStorage)
	})
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// StepCreateVMs clones the template and configures each cluster VM in parallel.
func StepCreateVMs(deps Deps) func(context.Context, core.Config, proxmox.Client, Options, Reporter) error {
	return func(ctx context.Context, cfg core.Config, pc proxmox.Client, _ Options, r Reporter) error {
		vms, err := proxmox.ListAllVMs(ctx, pc, PlanNodes(cfg))
		if err != nil {
			return err
		}
		existing := map[int]bool{}
		for _, vm := range vms {
			existing[vm.VMID] = true
		}
		sshKey, err := LoadTemplateSSHKey(cfg.TemplateSSHKeyFile)
		if err != nil {
			return err
		}
		plans := BuildVMPlan(cfg)

		var mu sync.Mutex
		vc := &vmCreator{
			ctx:      ctx,
			cfg:      cfg,
			pc:       pc,
			deps:     deps,
			r:        r,
			sshKey:   sshKey,
			existing: existing,
			cloneSem: make(chan struct{}, 2),
			resizeMu: &mu,
		}

		type result struct {
			name string
			err  error
		}
		results := make(chan result, len(plans))
		for _, p := range plans {
			p := p
			go func() { results <- result{p.Name, vc.createOne(p)} }()
		}
		var firstErr error
		for range plans {
			if res := <-results; res.err != nil && firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", res.name, res.err)
			}
		}
		return firstErr
	}
}

// StepStartVMs starts all cluster VMs sequentially to avoid QEMU lock contention.
func StepStartVMs(deps Deps) func(context.Context, core.Config, proxmox.Client, Options, Reporter) error {
	return func(ctx context.Context, cfg core.Config, pc proxmox.Client, _ Options, r Reporter) error {
		plans := BuildVMPlan(cfg)
		for _, p := range plans {
			r.StepEvent(fmt.Sprintf("  - starting %s (%d)", p.Name, p.VMID))
			err := ProxmoxRetryLock(ctx, r, 12, func(rctx context.Context) error {
				sctx, cancel := context.WithTimeout(rctx, 60*time.Second)
				defer cancel()
				return pc.StartVM(sctx, p.Node, p.VMID)
			})
			if err != nil {
				if strings.Contains(strings.ToLower(err.Error()), "already running") {
					r.StepEvent(fmt.Sprintf("  - ✓ %s already running", p.Name))
					EmitVM(r, p, "started")
					continue
				}
				return fmt.Errorf("start %s: %w", p.Name, err)
			}
			r.StepEvent(fmt.Sprintf("  - ✓ %s started", p.Name))
			EmitVM(r, p, "started")
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(1 * time.Second):
			}
		}
		return nil
	}
}

// recoverStoppedVMs checks VM state and attempts a recovery start for any
// VM that is not already "running".
func recoverStoppedVMs(ctx context.Context, r Reporter, pc proxmox.Client, plans []VMPlan) error {
	if len(plans) == 0 {
		return nil
	}
	statusByID := map[int]string{}
	nodes := make([]string, 0, len(plans))
	for _, p := range plans {
		nodes = append(nodes, p.Node)
	}
	vms, err := proxmox.ListAllVMs(ctx, pc, proxmox.SearchNodes(ctx, nil, "", strings.Join(nodes, ",")))
	if err != nil {
		r.StepEvent(fmt.Sprintf("  - warn: could not list VMs for state check: %v", err))
		return nil
	}
	for _, v := range vms {
		statusByID[v.VMID] = v.Status
	}
	for _, p := range plans {
		if statusByID[p.VMID] == "running" {
			r.StepEvent(fmt.Sprintf("  - %s (%d): running ✓", p.Name, p.VMID))
			continue
		}
		r.StepEvent(fmt.Sprintf("  - %s (%d): status=%q — attempting recovery start", p.Name, p.VMID, statusByID[p.VMID]))
		startErr := ProxmoxRetryLock(ctx, r, 12, func(rctx context.Context) error {
			sctx, cancel := context.WithTimeout(rctx, 60*time.Second)
			defer cancel()
			return pc.StartVM(sctx, p.Node, p.VMID)
		})
		if startErr != nil && !strings.Contains(strings.ToLower(startErr.Error()), "already running") {
			r.StepEvent(fmt.Sprintf("  - warn: recovery start for %s failed: %v", p.Name, startErr))
		} else {
			r.StepEvent(fmt.Sprintf("  - ✓ %s started (recovery)", p.Name))
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(1 * time.Second):
			}
		}
	}
	return nil
}

// waitForSSHOnVM blocks until SSH is reachable and authenticates on the VM.
func waitForSSHOnVM(ctx context.Context, deps Deps, r Reporter, cfg core.Config, p VMPlan) error {
	r.StepEvent(fmt.Sprintf("  - waiting for ssh on %s (%s)", p.Name, p.IP))
	if err := deps.WaitVM(ctx, cfg, p.IP, 8*time.Minute, 5*time.Second); err != nil {
		return fmt.Errorf("port not reachable: %w", err)
	}
	authDeadline := time.Now().Add(2 * time.Minute)
	var authErr error
	for {
		out, err := deps.VMSSSH(cfg, p.IP, "echo pkgo-ssh-ok")
		if err == nil && strings.Contains(out, "pkgo-ssh-ok") {
			r.StepEvent(fmt.Sprintf("  ✓ ssh ok: %s (%s)", p.Name, p.IP))
			EmitVM(r, p, "reachable")
			return nil
		}
		authErr = err
		if time.Now().After(authDeadline) {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(4 * time.Second):
		}
	}
	return fmt.Errorf("ssh auth failed: %w", authErr)
}

// StepWaitForSSH waits for SSH reachability on all cluster VMs.
func StepWaitForSSH(deps Deps) func(context.Context, core.Config, proxmox.Client, Options, Reporter) error {
	return func(ctx context.Context, cfg core.Config, pc proxmox.Client, _ Options, r Reporter) error {
		plans := BuildVMPlan(cfg)
		r.StepEvent("  - verifying VM running state")
		if err := recoverStoppedVMs(ctx, r, pc, plans); err != nil {
			return err
		}

		type result struct {
			name string
			ip   string
			err  error
		}
		results := make(chan result, len(plans))
		for _, p := range plans {
			p := p
			go func() {
				err := waitForSSHOnVM(ctx, deps, r, cfg, p)
				results <- result{p.Name, p.IP, err}
			}()
		}

		var firstErr error
		for range plans {
			res := <-results
			if res.err != nil && firstErr == nil {
				firstErr = fmt.Errorf("ssh not ready for %s (%s): %w", res.name, res.ip, res.err)
			}
		}
		return firstErr
	}
}

// pollLBApt tails the background apt log on the LB VM until done/fail/timeout.
func pollLBApt(ctx context.Context, deps Deps, r Reporter, cfg core.Config, lbIP string) error {
	deadline := time.Now().Add(10 * time.Minute)
	shownLines := 0
	pollInterval := 2 * time.Second
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pollInterval):
		}
		combined, _ := deps.VMSSSH(cfg, lbIP, fmt.Sprintf(
			`tail -n +%d /tmp/lb-apt.log 2>/dev/null; echo "__STATUS__:$(if [ -f /tmp/lb-apt.done ]; then echo done; elif [ -f /tmp/lb-apt.fail ]; then echo fail; else echo running; fi)"`,
			shownLines+1,
		))
		logLines, status := deps.ParseSSHPollOutput(combined)
		for _, line := range logLines {
			r.StepEvent(fmt.Sprintf("  [lb-apt] %s", line))
		}
		shownLines += len(logLines)
		if status == "done" {
			r.StepEvent("  - ✓ packages installed")
			return nil
		}
		if status == "fail" {
			return fmt.Errorf("apt install failed on LB")
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timeout waiting for apt install on LB")
		}
		if pollInterval < 5*time.Second {
			pollInterval += 1 * time.Second
		}
	}
}

// installLBPackagesIfMissing checks for pre-installed haproxy/keepalived and
// installs via apt if missing.
func installLBPackagesIfMissing(ctx context.Context, deps Deps, r Reporter, cfg core.Config, lbIP string) error {
	checkOut, _ := deps.VMSSSH(cfg, lbIP, `bash -lc 'dpkg -l haproxy keepalived 2>/dev/null | grep -c "^ii" || true'`)
	if strings.TrimSpace(checkOut) == "2" {
		r.StepEvent("  - haproxy + keepalived already installed (pre-baked in template), skipping apt")
		return nil
	}
	r.StepEvent(fmt.Sprintf("  - packages not pre-installed, running apt on %s (%s)", cfg.ClusterName+"-lb", lbIP))
	launchCmd := "bash -lc " + ShellEscape(`
rm -f /tmp/lb-apt.log /tmp/lb-apt.done /tmp/lb-apt.fail
sudo mkdir -p /etc/apt/apt.conf.d
echo 'Acquire::Languages "none";' | sudo tee /etc/apt/apt.conf.d/99nolang >/dev/null
echo 'APT::Install-Recommends "false"; APT::Install-Suggests "false";' | sudo tee /etc/apt/apt.conf.d/99norecommends >/dev/null
if [ -f /etc/apt/sources.list.d/ubuntu.sources ]; then
  sudo sed -i 's/^Components:.*/Components: main/' /etc/apt/sources.list.d/ubuntu.sources
elif [ -f /etc/apt/sources.list ]; then
  sudo sed -i 's/ universe\| multiverse\| restricted//g' /etc/apt/sources.list
fi
nohup bash -c 'sudo apt-get update >>/tmp/lb-apt.log 2>&1 && sudo DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends haproxy keepalived >>/tmp/lb-apt.log 2>&1 && touch /tmp/lb-apt.done || touch /tmp/lb-apt.fail' >/dev/null 2>&1 &
`)
	if _, err := deps.VMSSSH(cfg, lbIP, launchCmd); err != nil {
		return fmt.Errorf("launch apt install on LB: %w", err)
	}
	r.StepEvent("  - apt install running in background, tailing output...")
	return pollLBApt(ctx, deps, r, cfg, lbIP)
}

// configureLBServices writes HAProxy (and optionally keepalived) config to the
// LB VM and restarts each service.
func configureLBServices(deps Deps, r Reporter, cfg core.Config, lbIP, lbVIP string, primary bool, peers []string) error {
	type svcErr struct {
		name string
		err  error
	}
	svcResults := make(chan svcErr, 2)

	go func() {
		if err := deps.WriteRemoteFile(cfg, lbIP, "/etc/haproxy/haproxy.cfg", deps.BuildHAProxyConfig(cfg), "644"); err != nil {
			svcResults <- svcErr{"haproxy", fmt.Errorf("write haproxy config: %w", err)}
			return
		}
		if _, err := deps.VMSSSH(cfg, lbIP, "sudo systemctl restart haproxy && sudo systemctl enable haproxy -q"); err != nil {
			svcResults <- svcErr{"haproxy", fmt.Errorf("start haproxy: %w", err)}
			return
		}
		svcResults <- svcErr{"haproxy", nil}
	}()

	if lbVIP != "" {
		r.StepEvent(fmt.Sprintf("  - configuring HAProxy + keepalived in parallel (VIP: %s)", lbVIP))
		go func() {
			// the cloud image names the NIC ens18/eth0 – ask the VM instead of guessing
			iface, _ := deps.VMSSSH(cfg, lbIP, "ip -o -4 route show default | awk '{print $5; exit}'")
			conf := deps.BuildKeepalivedConfig(cfg.ClusterName, lbVIP, primary, strings.TrimSpace(iface), peers)
			if err := deps.WriteRemoteFile(cfg, lbIP, "/etc/keepalived/keepalived.conf", conf, "644"); err != nil {
				svcResults <- svcErr{"keepalived", fmt.Errorf("write keepalived config: %w", err)}
				return
			}
			if _, err := deps.VMSSSH(cfg, lbIP, "sudo systemctl restart keepalived && sudo systemctl enable keepalived -q"); err != nil {
				svcResults <- svcErr{"keepalived", fmt.Errorf("start keepalived: %w", err)}
				return
			}
			svcResults <- svcErr{"keepalived", nil}
		}()
	} else {
		r.StepEvent("  - configuring HAProxy (LB_VIP not set, skipping keepalived)")
	}

	expected := 1
	if lbVIP != "" {
		expected = 2
	}
	for i := 0; i < expected; i++ {
		res := <-svcResults
		if res.err != nil {
			return res.err
		}
		switch res.name {
		case "haproxy":
			r.StepEvent(fmt.Sprintf("  - ✓ HAProxy configured (backends: %d CPs)", cfg.CPCount))
		case "keepalived":
			r.StepEvent(fmt.Sprintf("  - ✓ keepalived configured (VIP: %s)", lbVIP))
			Emit(r, Event{T: "vip", IP: lbVIP})
		}
	}
	return nil
}

// StepSetupLoadBalancer installs and configures HAProxy + keepalived on the LB VM.
func StepSetupLoadBalancer(deps Deps) func(context.Context, core.Config, proxmox.Client, Options, Reporter) error {
	return func(ctx context.Context, cfg core.Config, _ proxmox.Client, _ Options, r Reporter) error {
		lbs := LBPlans(cfg)
		if len(lbs) == 0 {
			r.StepEvent("  - LB not enabled or single control-plane, skipping")
			return nil
		}
		lbVIP := strings.TrimSpace(cfg.LBVIP)
		if len(lbs) > 1 && lbVIP == "" {
			return fmt.Errorf("LB_COUNT=2 needs LB_VIP (the shared address both load balancers announce)")
		}
		for i, lb := range lbs {
			if strings.TrimSpace(lb.IP) == "" {
				return fmt.Errorf("%s has no IP (LB_IP / LB2_IP)", lb.Name)
			}
			if err := setupOneLB(ctx, deps, r, cfg, lb, lbVIP, i == 0, lbPeers(lbs, i)); err != nil {
				return fmt.Errorf("%s: %w", lb.Name, err)
			}
		}
		if len(lbs) > 1 {
			r.StepEvent(fmt.Sprintf("  - ✓ load balancer pair ready: VIP %s moves to %s if %s fails", lbVIP, lbs[1].Name, lbs[0].Name))
			Emit(r, Event{T: "vip", IP: lbVIP, Pair: true})
		}
		return nil
	}
}

// lbPeers returns the addresses of the other load balancers (keepalived unicast peers).
func lbPeers(lbs []VMPlan, self int) []string {
	peers := make([]string, 0, len(lbs))
	for j, other := range lbs {
		if j != self {
			peers = append(peers, other.IP)
		}
	}
	return peers
}

func setupOneLB(ctx context.Context, deps Deps, r Reporter, cfg core.Config, lb VMPlan, lbVIP string, primary bool, peers []string) error {
	lbIP := strings.TrimSpace(lb.IP)
	r.StepEvent(fmt.Sprintf("  - waiting for cloud-init on %s (%s)", lb.Name, lbIP))
	cloudInitDone := make(chan struct{})
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		elapsed := 10
		for {
			select {
			case <-cloudInitDone:
				return
			case <-ticker.C:
				r.StepEvent(fmt.Sprintf("  - %s cloud-init still running (%ds)...", lb.Name, elapsed))
				elapsed += 10
			}
		}
	}()
	_, ciErr := deps.VMSSSH(cfg, lbIP, "bash -lc "+ShellEscape(`
timeout 180 sudo cloud-init status --wait 2>/dev/null || true
until sudo flock --nonblock /var/lib/dpkg/lock-frontend true 2>/dev/null; do
  sleep 2
done
`))
	close(cloudInitDone)
	if ciErr != nil {
		return fmt.Errorf("cloud-init wait on LB: %w", ciErr)
	}
	r.StepEvent(fmt.Sprintf("  - checking for pre-installed LB packages on %s", lb.Name))
	if err := installLBPackagesIfMissing(ctx, deps, r, cfg, lbIP); err != nil {
		return err
	}
	r.StepEvent(fmt.Sprintf("  - configuring HAProxy on %s", lbIP))
	if err := configureLBServices(deps, r, cfg, lbIP, lbVIP, primary, peers); err != nil || !Hardened(cfg) {
		return err
	}
	return vmSSHStep(deps, r, cfg, lb, "harden the system", HardenNodeScript)
}

// vmSSHStep runs a labelled bash script on a VM and streams failure output.
func vmSSHStep(deps Deps, r Reporter, cfg core.Config, p VMPlan, label, script string) error {
	r.StepEvent(fmt.Sprintf("  %s › %s", p.Name, label))
	out, err := deps.VMSSSH(cfg, p.IP, "bash -lc "+ShellEscape("set -euo pipefail\n"+script))
	if err != nil {
		r.StepEvent(fmt.Sprintf("  ✗ %s › %s failed: %v", p.Name, label, err))
		lines := TailNonEmptyLines(out, 20)
		if len(lines) == 0 {
			r.StepEvent("    (no output — check TEMPLATE_USER / TEMPLATE_SSH_KEY_FILE)")
		}
		for _, line := range lines {
			r.StepEvent(fmt.Sprintf("    %s", line))
		}
	}
	return err
}

// installK8sOnVM runs all per-VM provisioning steps sequentially.
func installK8sOnVM(deps Deps, r Reporter, cfg core.Config, p VMPlan, codename, k8sMinor, k8sMinorPrev string) error {
	if err := vmSSHStep(deps, r, cfg, p, "wait for cloud-init + resize disk", `
sudo cloud-init status --wait 2>/dev/null || true
ROOT_PART=$(df / --output=source | tail -1)
ROOT_DEV=$(echo "$ROOT_PART" | sed 's/[0-9]*$//')
PART_NUM=$(echo "$ROOT_PART" | grep -o '[0-9]*$')
DEV_NAME=$(basename "$ROOT_DEV")
for f in /sys/class/block/${DEV_NAME}/device/rescan \
          /sys/class/scsi_disk/*/device/rescan; do
  [ -f "$f" ] && echo 1 | sudo tee "$f" >/dev/null 2>&1 || true
done
sudo partprobe "$ROOT_DEV" 2>/dev/null || true
sudo growpart "$ROOT_DEV" "$PART_NUM" || true
FS_TYPE=$(findmnt -n -o FSTYPE / 2>/dev/null || echo ext4)
case "$FS_TYPE" in
  xfs)  sudo xfs_growfs / ;;
  *)    sudo resize2fs "$ROOT_PART" ;;
esac
echo "disk resize done: $(df -h / | tail -1)"
`); err != nil {
		return err
	}

	if err := vmSSHStep(deps, r, cfg, p, "system config", fmt.Sprintf(`
sudo hostnamectl set-hostname --static %s || true
printf "overlay\nbr_netfilter\n" | sudo tee /etc/modules-load.d/k8s.conf >/dev/null
sudo modprobe overlay || true
sudo modprobe br_netfilter || true
printf "net.bridge.bridge-nf-call-iptables = 1\nnet.bridge.bridge-nf-call-ip6tables = 1\nnet.ipv4.ip_forward = 1\nfs.inotify.max_user_instances = 8192\nfs.inotify.max_user_watches = 524288\n" | sudo tee /etc/sysctl.d/k8s.conf >/dev/null
sudo sysctl --system -q || true
sudo swapoff -a || true
sudo sed -i "/swap/d" /etc/fstab || true
`, p.Name)); err != nil {
		return err
	}

	if err := vmSSHStep(deps, r, cfg, p, "install packages if missing", fmt.Sprintf(`
if ! command -v containerd >/dev/null 2>&1; then
  echo "containerd not found — installing k8s packages from scratch"
  sudo mkdir -p /etc/apt/keyrings
  curl -fsSL https://download.docker.com/linux/ubuntu/gpg | sudo gpg --batch --yes --dearmor -o /etc/apt/keyrings/docker.gpg
  sudo chmod a+r /etc/apt/keyrings/docker.gpg
  echo "deb [arch=amd64 signed-by=/etc/apt/keyrings/docker.gpg] https://download.docker.com/linux/ubuntu %s stable" | sudo tee /etc/apt/sources.list.d/docker.list >/dev/null
  curl -fsSL https://pkgs.k8s.io/core:/stable:/v%s/deb/Release.key | sudo gpg --batch --dearmor -o /etc/apt/keyrings/kubernetes-apt-keyring.gpg
  echo "deb [signed-by=/etc/apt/keyrings/kubernetes-apt-keyring.gpg] https://pkgs.k8s.io/core:/stable:/v%s/deb/ /" | sudo tee /etc/apt/sources.list.d/kubernetes.list >/dev/null
  curl -fsSL https://pkgs.k8s.io/core:/stable:/v%s/deb/Release.key | sudo gpg --batch --dearmor -o /etc/apt/keyrings/kubernetes-apt-keyring-prev.gpg
  echo "deb [signed-by=/etc/apt/keyrings/kubernetes-apt-keyring-prev.gpg] https://pkgs.k8s.io/core:/stable:/v%s/deb/ /" | sudo tee /etc/apt/sources.list.d/kubernetes-prev.list >/dev/null
  sudo apt-get -o Acquire::Retries=3 update -qq
  sudo DEBIAN_FRONTEND=noninteractive apt-get -o Acquire::Retries=3 install -y --no-install-recommends \
    containerd.io kubelet kubeadm kubectl conntrack socat nfs-common ca-certificates curl gpg qemu-guest-agent
  sudo apt-mark hold kubelet kubeadm kubectl >/dev/null 2>&1
  sudo mkdir -p /etc/containerd
  containerd config default | sudo tee /etc/containerd/config.toml >/dev/null
  sudo sed -i "s/SystemdCgroup = false/SystemdCgroup = true/" /etc/containerd/config.toml
  echo "package install complete"
else
  echo "containerd already present, skipping install"
fi
`, codename, k8sMinor, k8sMinor, k8sMinorPrev, k8sMinorPrev)); err != nil {
		return err
	}

	if Hardened(cfg) {
		if err := vmSSHStep(deps, r, cfg, p, "harden the system", HardenNodeScript); err != nil {
			return err
		}
	}

	if err := vmSSHStep(deps, r, cfg, p, "enable services", `
sudo systemctl enable containerd -q
sudo systemctl restart containerd
sudo systemctl enable kubelet -q
sudo systemctl enable qemu-guest-agent -q
sudo systemctl start qemu-guest-agent 2>/dev/null || echo "WARN: qemu-guest-agent did not start (virtio channel may not be present yet)"
`); err != nil {
		return err
	}

	r.StepEvent(fmt.Sprintf("  ✓ %s ready", p.Name))
	EmitVM(r, p, "prepared")
	return nil
}

// StepInstallK8sPackages installs Kubernetes packages on all non-LB VMs in parallel.
//
//nolint:gocognit // Linear sequence of apt operations; splitting hurts readability.
func StepInstallK8sPackages(deps Deps) func(context.Context, core.Config, proxmox.Client, Options, Reporter) error {
	return func(ctx context.Context, cfg core.Config, _ proxmox.Client, _ Options, r Reporter) error {
		allPlans := BuildVMPlan(cfg)
		plans := make([]VMPlan, 0, len(allPlans))
		for _, p := range allPlans {
			if p.Role == cluster.RoleLB {
				r.StepEvent(fmt.Sprintf("  - skipping %s (load balancer, no k8s packages needed)", p.Name))
				continue
			}
			plans = append(plans, p)
		}
		total := len(plans)

		k8sVersion, err := deps.LatestStableK8sVersion()
		if err != nil {
			return fmt.Errorf("fetch kubernetes version: %w", err)
		}
		k8sVersion = strings.TrimPrefix(strings.TrimSpace(k8sVersion), "v")
		k8sMinor := k8sVersion
		if parts := strings.SplitN(k8sVersion, ".", 3); len(parts) >= 2 {
			k8sMinor = parts[0] + "." + parts[1]
		}
		// Fallback repo: previous minor version supplies cri-tools and kubernetes-cni
		// when those packages are missing from a newly-released version's core repo.
		k8sMinorPrev := k8sMinor
		if parts := strings.SplitN(k8sMinor, ".", 2); len(parts) == 2 {
			if m, err := strconv.Atoi(parts[1]); err == nil && m > 0 {
				k8sMinorPrev = parts[0] + "." + strconv.Itoa(m-1)
			}
		}
		codename := strings.TrimSpace(cfg.EnvString("UBUNTU_CODENAME"))
		if codename == "" {
			codename = "noble"
		}

		r.StepEvent(fmt.Sprintf("  installing k8s packages on %d VMs in parallel", total))

		type result struct {
			name string
			err  error
		}
		results := make(chan result, total)
		for _, p := range plans {
			p := p
			go func() {
				results <- result{name: p.Name, err: installK8sOnVM(deps, r, cfg, p, codename, k8sMinor, k8sMinorPrev)}
			}()
		}

		var firstErr error
		for range plans {
			res := <-results
			if res.err != nil && firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", res.name, res.err)
			}
		}
		return firstErr
	}
}
