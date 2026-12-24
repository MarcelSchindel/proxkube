package install

// helpers.go — pure helpers: SSH key loading, state persistence, string/IP
// utilities, VM plan builder, node label/taint application, and auto-detect.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/MarcelSchindel/proxkube/internal/cluster"
	"github.com/MarcelSchindel/proxkube/internal/core"
)

// LoadTemplateSSHKey reads and trims the public key at path (~ expanded).
func LoadTemplateSSHKey(path string) (string, error) {
	p := core.ExpandHome(strings.TrimSpace(path))
	if p == "" {
		return "", fmt.Errorf("TEMPLATE_SSH_KEY_FILE is empty")
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return "", fmt.Errorf("read TEMPLATE_SSH_KEY_FILE %s: %w", p, err)
	}
	return strings.TrimSpace(string(b)), nil
}

// StatePath returns the JSON state file path for a given config file.
func StatePath(cfgPath string) string {
	base := ".pkgo-install-state.json"
	if cfgPath == "" {
		return base
	}
	return filepath.Join(filepath.Dir(cfgPath), "."+filepath.Base(cfgPath)+".pkgo-install-state.json")
}

// WriteState serialises s to path as indented JSON.
func WriteState(path string, s State) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

// SplitNonEmptyLines splits s on newlines and returns non-blank, trimmed lines.
func SplitNonEmptyLines(s string) []string {
	raw := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(raw))
	for _, l := range raw {
		l = strings.TrimSpace(l)
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

// TailNonEmptyLines returns the last maxLines non-empty lines of s.
func TailNonEmptyLines(s string, maxLines int) []string {
	if maxLines <= 0 {
		return nil
	}
	lines := SplitNonEmptyLines(s)
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return lines
}

// ParseCSV splits s on commas and returns non-empty trimmed items.
func ParseCSV(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	raw := strings.Split(s, ",")
	out := make([]string, 0, len(raw))
	for _, it := range raw {
		it = strings.TrimSpace(it)
		if it != "" {
			out = append(out, it)
		}
	}
	return out
}

// ParseKeyValueCSV parses a "key=value,..." string into a map.
func ParseKeyValueCSV(s string) map[string]string {
	items := ParseCSV(s)
	if len(items) == 0 {
		return nil
	}
	out := map[string]string{}
	for _, it := range items {
		p := strings.SplitN(it, "=", 2)
		if len(p) != 2 {
			continue
		}
		k := strings.TrimSpace(p[0])
		v := strings.TrimSpace(p[1])
		if k == "" || v == "" {
			continue
		}
		out[k] = v
	}
	return out
}

// ShellEscape single-quotes s for safe use in shell commands.
func ShellEscape(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// CollectIPsCSV returns a comma-separated list of IPs starting at start.
func CollectIPsCSV(start string, count int) string {
	if count <= 0 {
		return ""
	}
	items := make([]string, 0, count)
	for i := 0; i < count; i++ {
		items = append(items, core.IncrementIPv4(start, i))
	}
	return strings.Join(items, ", ")
}

// EnvProvided returns true if key is set to a non-blank value in cfg.RawEnv.
func EnvProvided(cfg *core.Config, key string) bool {
	if cfg == nil || cfg.RawEnv == nil {
		return false
	}
	v, ok := cfg.RawEnv[key]
	return ok && strings.TrimSpace(v) != ""
}

// PveNodeForIndex returns the Proxmox node name for VM index idx, cycling
// through cfg.ProxmoxNodes if set.
func PveNodeForIndex(cfg core.Config, idx int) string {
	nodesRaw := strings.TrimSpace(cfg.ProxmoxNodes)
	if nodesRaw == "" {
		return cfg.ProxmoxNode
	}
	raw := strings.Split(nodesRaw, ",")
	nodes := make([]string, 0, len(raw))
	for _, n := range raw {
		n = strings.TrimSpace(n)
		if n != "" {
			nodes = append(nodes, n)
		}
	}
	if len(nodes) == 0 {
		return cfg.ProxmoxNode
	}
	return nodes[idx%len(nodes)]
}

// splitNodes parses a comma-separated node list.
func splitNodes(list string) []string {
	var out []string
	for _, n := range strings.Split(list, ",") {
		if n = strings.TrimSpace(n); n != "" {
			out = append(out, n)
		}
	}
	return out
}

// placeNode picks the Proxmox node of the i-th VM of a role: the role's own
// list (CP_PVE_NODES …) when set, else the global round-robin index idx.
func placeNode(cfg core.Config, roleList string, i, idx int) string {
	if nodes := splitNodes(roleList); len(nodes) > 0 {
		return nodes[i%len(nodes)]
	}
	return PveNodeForIndex(cfg, idx)
}

// LBPlans returns the load balancer VMs: one, or a keepalived pair (LB_COUNT=2).
func LBPlans(cfg core.Config) []VMPlan {
	if !cfg.LBEnabled || cfg.CPCount+len(cfg.ExternalCPIPs()) <= 1 {
		return nil
	}
	out := []VMPlan{{
		VMID: cfg.LBVMID, Name: cluster.VMNameLB(cfg.ClusterName), IP: cfg.LBIP,
		Cores: cfg.LBCores, Memory: cfg.LBMemory, Disk: cfg.LBDisk,
		Gateway: cfg.LBGateway, DNS: cfg.LBDNS, Mask: cfg.LBNetmask, Role: cluster.RoleLB,
	}}
	if cfg.LBCount >= 2 {
		second := out[0]
		second.VMID = cfg.LB2VMID
		second.Name = cluster.VMNameLB(cfg.ClusterName) + "-2"
		second.IP = cfg.SecondLBIP()
		out = append(out, second)
	}
	return out
}

// BuildVMPlan maps the cluster config to an ordered list of VMPlan structs
// (LBs first, then CPs, then workers).
func BuildVMPlan(cfg core.Config) []VMPlan {
	out := make([]VMPlan, 0, cfg.CPCount+cfg.WorkerCount+2)
	idx := 0
	for i, lb := range LBPlans(cfg) {
		lb.Node = placeNode(cfg, cfg.LBPveNodes, i, idx)
		out = append(out, lb)
		idx++
	}
	for i := 0; i < cfg.CPCount; i++ {
		out = append(out, VMPlan{
			VMID:    cfg.CPVMIDStart + i,
			Name:    cluster.VMNameCP(cfg.ClusterName, i+1),
			IP:      core.IncrementIPv4(cfg.CPIPStart, i),
			Cores:   cfg.CPCores,
			Memory:  cfg.CPMemory,
			Disk:    cfg.CPDisk,
			Gateway: cfg.CPGateway,
			DNS:     cfg.CPDNS,
			Mask:    cfg.CPNetmask,
			Node:    placeNode(cfg, cfg.CPPveNodes, i, idx),
			Role:    cluster.RoleCP,
		})
		idx++
	}
	for i := 0; i < cfg.WorkerCount; i++ {
		out = append(out, VMPlan{
			VMID:    cfg.WorkerVMIDStart + i,
			Name:    cluster.VMNameWorker(cfg.ClusterName, i+1),
			IP:      core.IncrementIPv4(cfg.WorkerIPStart, i),
			Cores:   cfg.WorkerCores,
			Memory:  cfg.WorkerMemory,
			Disk:    cfg.WorkerDisk,
			Gateway: cfg.WorkerGateway,
			DNS:     cfg.WorkerDNS,
			Mask:    cfg.WorkerNetmask,
			Node:    placeNode(cfg, cfg.WorkerPveNodes, i, idx),
			Role:    cluster.RoleWorker,
		})
		idx++
	}
	return out
}

// WorkerNode returns the Proxmox node for worker index i (scale add).
func WorkerNode(cfg core.Config, i int) string {
	return placeNode(cfg, cfg.WorkerPveNodes, i, len(LBPlans(cfg))+cfg.CPCount+i)
}

// PlanNodes returns every Proxmox node the plan uses, primary node first.
func PlanNodes(cfg core.Config) []string {
	out := []string{cfg.ProxmoxNode}
	seen := map[string]bool{cfg.ProxmoxNode: true}
	for _, p := range BuildVMPlan(cfg) {
		if p.Node != "" && !seen[p.Node] {
			seen[p.Node] = true
			out = append(out, p.Node)
		}
	}
	return out
}

// ApplyNodeLabelsAndTaints applies kubectl label and taint commands for a
// single node via the first control-plane SSH session.
func ApplyNodeLabelsAndTaints(deps Deps, cfg core.Config, node string, labels map[string]string, taints []string) error {
	cp1 := core.IncrementIPv4(cfg.CPIPStart, 0)
	for k, v := range labels {
		cmd := fmt.Sprintf("kubectl label node %s %s=%s --overwrite", ShellEscape(node), ShellEscape(k), ShellEscape(v))
		if _, err := deps.VMSSSH(cfg, cp1, cmd); err != nil {
			return err
		}
	}
	for _, t := range taints {
		cmd := fmt.Sprintf("kubectl taint node %s %s --overwrite", ShellEscape(node), ShellEscape(t))
		if _, err := deps.VMSSSH(cfg, cp1, cmd); err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "already has taint") {
				continue
			}
			return err
		}
	}
	return nil
}

// AddonEnabled returns "true"/"false" for an addon feature flag in cfg.
func AddonEnabled(cfg core.Config, key string) string {
	v := strings.TrimSpace(cfg.EnvString(key))
	if v == "" {
		return "false"
	}
	if strings.EqualFold(v, "true") || v == "1" || strings.EqualFold(v, "yes") {
		return "true"
	}
	return "false"
}

// AutoDetectInputs fills in missing network/storage config by querying the
// Proxmox host. Errors are non-fatal (callers should log them).
func AutoDetectInputs(deps Deps, r Reporter, cfg *core.Config) error {
	if cfg == nil {
		return nil
	}
	deployTarget := strings.ToLower(strings.TrimSpace(cfg.EnvString("DEPLOY_TARGET")))
	if !EnvProvided(cfg, "PROXMOX_STORAGE") {
		if storage, err := deps.DetectProxmoxStorage(*cfg); err == nil && storage != "" {
			cfg.ProxmoxStorage = storage
			r.StepEvent(fmt.Sprintf("  - auto storage: %s", storage))
		}
	}
	if deployTarget == "hetzner" {
		return ApplyHetznerNetworkDefaults(r, cfg)
	}
	return ApplyDetectedNetworkDefaults(deps, r, cfg)
}

// ApplyHetznerNetworkDefaults fills in IP/gateway/DNS defaults for a Hetzner
// bare-metal Proxmox deployment using a private vmbr1 NAT network.
func ApplyHetznerNetworkDefaults(r Reporter, cfg *core.Config) error {
	privateNet := strings.TrimSpace(cfg.EnvString("HETZNER_PRIVATE_NET"))
	if privateNet == "" {
		privateNet = "10.10.10"
	}
	vmGW := strings.TrimSpace(cfg.EnvString("HETZNER_VM_GW"))
	if vmGW == "" {
		vmGW = privateNet + ".1"
	}
	if !EnvProvided(cfg, "CP_IP_START") {
		cfg.CPIPStart = privateNet + ".200"
	}
	if !EnvProvided(cfg, "WORKER_IP_START") {
		cfg.WorkerIPStart = privateNet + ".210"
	}
	if !EnvProvided(cfg, "CP_GATEWAY") {
		cfg.CPGateway = vmGW
	}
	if !EnvProvided(cfg, "WORKER_GATEWAY") {
		cfg.WorkerGateway = vmGW
	}
	if !EnvProvided(cfg, "CP_DNS") {
		cfg.CPDNS = "8.8.8.8"
	}
	if !EnvProvided(cfg, "WORKER_DNS") {
		cfg.WorkerDNS = "8.8.8.8"
	}
	if !EnvProvided(cfg, "CP_NETMASK") {
		cfg.CPNetmask = "24"
	}
	if !EnvProvided(cfg, "WORKER_NETMASK") {
		cfg.WorkerNetmask = "24"
	}
	if !EnvProvided(cfg, "LB_IP") {
		cfg.LBIP = privateNet + ".199"
	}
	if !EnvProvided(cfg, "LB_VIP") {
		cfg.LBVIP = privateNet + ".198"
	}
	if !EnvProvided(cfg, "LB_GATEWAY") {
		cfg.LBGateway = vmGW
	}
	if !EnvProvided(cfg, "LB_DNS") {
		cfg.LBDNS = "8.8.8.8"
	}
	if !EnvProvided(cfg, "LB_NETMASK") {
		cfg.LBNetmask = "24"
	}
	if strings.TrimSpace(cfg.EnvString("PROXMOX_BRIDGE")) == "" {
		cfg.RawEnv["PROXMOX_BRIDGE"] = "vmbr1"
	}
	r.StepEvent(fmt.Sprintf("  - auto network (hetzner): %s.0/24 gw %s", privateNet, vmGW))
	return nil
}

// ApplyDetectedNetworkDefaults auto-detects the Proxmox host network and fills
// in IP/gateway/DNS/netmask defaults for a standard home-lab deployment.
func ApplyDetectedNetworkDefaults(deps Deps, r Reporter, cfg *core.Config) error {
	base, prefix, gw, err := deps.DetectHostNetwork(*cfg)
	if err != nil {
		return err
	}
	// The gateway is not necessarily a resolver (e.g. a Proxmox host doing NAT for its VMs):
	// prefer the resolver the Proxmox host itself uses.
	dns := gw
	if deps.DetectHostDNS != nil {
		if d := deps.DetectHostDNS(*cfg); d != "" {
			dns = d
		}
	}
	if !EnvProvided(cfg, "CP_GATEWAY") {
		cfg.CPGateway = gw
	}
	if !EnvProvided(cfg, "WORKER_GATEWAY") {
		cfg.WorkerGateway = gw
	}
	if !EnvProvided(cfg, "CP_DNS") {
		cfg.CPDNS = dns
	}
	if !EnvProvided(cfg, "WORKER_DNS") {
		cfg.WorkerDNS = dns
	}
	if !EnvProvided(cfg, "CP_NETMASK") {
		cfg.CPNetmask = prefix
	}
	if !EnvProvided(cfg, "WORKER_NETMASK") {
		cfg.WorkerNetmask = prefix
	}
	if !EnvProvided(cfg, "CP_IP_START") {
		cfg.CPIPStart = base + ".200"
	}
	if !EnvProvided(cfg, "WORKER_IP_START") {
		cfg.WorkerIPStart = base + ".210"
	}
	if !EnvProvided(cfg, "LB_IP") {
		cfg.LBIP = base + ".199"
	}
	if !EnvProvided(cfg, "LB_VIP") {
		cfg.LBVIP = base + ".198"
	}
	if !EnvProvided(cfg, "LB_GATEWAY") {
		cfg.LBGateway = gw
	}
	if !EnvProvided(cfg, "LB_DNS") {
		cfg.LBDNS = dns
	}
	if !EnvProvided(cfg, "LB_NETMASK") {
		cfg.LBNetmask = prefix
	}
	r.StepEvent(fmt.Sprintf("  - auto network: %s.0/%s gw %s dns %s", base, prefix, gw, dns))
	return nil
}
