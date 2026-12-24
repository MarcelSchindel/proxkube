// Package status gathers Proxmox VM and Kubernetes status data for display
// in the proxkube TUI status view.
package status

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/MarcelSchindel/proxkube/internal/cluster"
	"github.com/MarcelSchindel/proxkube/internal/core"
	k8shelpers "github.com/MarcelSchindel/proxkube/internal/k8s"
	"github.com/MarcelSchindel/proxkube/internal/proxmox"
)

// ── data types ────────────────────────────────────────────────────────────────

// VMStatusRow is one Proxmox VM row in the status view.
type VMStatusRow struct {
	VMID   int    `json:"vmid"`
	Name   string `json:"name"`
	Status string `json:"status"`
	Node   string `json:"node,omitempty"` // Proxmox host the VM runs on ("" when unknown)
}

// NodeStatusRow is one Kubernetes node row.
type NodeStatusRow struct {
	Name    string `json:"name"`
	Ready   string `json:"ready"`
	Role    string `json:"role"`
	IP      string `json:"ip"`
	Version string `json:"version"`
}

// PodStatusRow is one kube-system pod row.
type PodStatusRow struct {
	Name     string `json:"name"`
	Ready    string `json:"ready"`
	Phase    string `json:"phase"`
	Restarts int32  `json:"restarts"`
	Node     string `json:"node"`
}

// NodeResRow holds resource summary for one node.
type NodeResRow struct {
	Name string `json:"name"`
	CPU  string `json:"cpu"`
	Mem  string `json:"mem"`
	Pods string `json:"pods"`
}

// Data is the complete gathered status for one cluster (`proxkube status --json`).
type Data struct {
	ClusterName   string          `json:"cluster"`
	VMs           []VMStatusRow   `json:"vms"`
	VMHint        string          `json:"vm_hint,omitempty"`
	VMAPIok       bool            `json:"vm_api_ok"`
	K8sReachable  bool            `json:"k8s_reachable"`
	K8sErr        string          `json:"k8s_error,omitempty"`
	Nodes         []NodeStatusRow `json:"nodes"`
	Pods          []PodStatusRow  `json:"pods"`
	PodsTrimmed   int             `json:"pods_trimmed,omitempty"`
	NodeRes       []NodeResRow    `json:"node_resources"`
	InventoryPath string          `json:"inventory"`
}

// VMHit is an intermediate classification result used internally.
type VMHit struct {
	VMID int
	Name string
	St   string
	Kind int // 0 lb, 1 cp, 2 worker
	Idx  int
}

// ── deps ──────────────────────────────────────────────────────────────────────

// Deps bundles the injectable dependencies that require cmd-level resources.
type Deps struct {
	// NewProxmoxClient creates a Proxmox API client from the config.
	NewProxmoxClient func(cfg core.Config) (proxmox.Client, error)
	// NewK8sClient creates a Kubernetes clientset from the config.
	NewK8sClient func(cfg core.Config) (*kubernetes.Clientset, error)
}

// ── pure helpers ──────────────────────────────────────────────────────────────

// ParseTrailingInt extracts a trailing integer from a string (e.g. "worker-3" → 3).
// Returns 0 if no trailing digits are present.
func ParseTrailingInt(s string) int {
	i := len(s)
	for i > 0 && s[i-1] >= '0' && s[i-1] <= '9' {
		i--
	}
	if i == len(s) {
		return 0
	}
	n := 0
	for _, c := range s[i:] {
		n = n*10 + int(c-'0')
	}
	return n
}

// ClassifyProxmoxVMs maps a raw Proxmox VM list to typed VMHit entries,
// sorted by kind then index then name.
func ClassifyProxmoxVMs(cfg core.Config, proxmoxVMs []proxmox.VMStatus) []VMHit {
	cpPrefix := cluster.VMPrefixCP(cfg.ClusterName)
	workerPrefix := cluster.VMPrefixWorker(cfg.ClusterName)
	var hits []VMHit
	for _, vm := range proxmoxVMs {
		name := strings.TrimSpace(vm.Name)
		switch {
		case cfg.LBEnabled && cluster.IsLBName(cfg.ClusterName, name):
			hits = append(hits, VMHit{VMID: vm.VMID, Name: name, St: strings.TrimSpace(vm.Status), Kind: 0})
		case strings.HasPrefix(name, cpPrefix):
			idx := ParseTrailingInt(strings.TrimPrefix(name, cpPrefix))
			hits = append(hits, VMHit{VMID: vm.VMID, Name: name, St: strings.TrimSpace(vm.Status), Kind: 1, Idx: idx})
		case strings.HasPrefix(name, workerPrefix):
			idx := ParseTrailingInt(strings.TrimPrefix(name, workerPrefix))
			hits = append(hits, VMHit{VMID: vm.VMID, Name: name, St: strings.TrimSpace(vm.Status), Kind: 2, Idx: idx})
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Kind != hits[j].Kind {
			return hits[i].Kind < hits[j].Kind
		}
		if hits[i].Idx != hits[j].Idx {
			return hits[i].Idx < hits[j].Idx
		}
		return hits[i].Name < hits[j].Name
	})
	return hits
}

// FallbackVMRows returns cfg-derived expected VMIDs when Proxmox API is unavailable.
func FallbackVMRows(cfg core.Config) []VMStatusRow {
	expected := make([]int, 0, cfg.CPCount+cfg.WorkerCount+1)
	if cfg.LBEnabled && cfg.CPCount > 1 {
		expected = append(expected, cfg.LBVMID)
	}
	for i := 0; i < cfg.CPCount; i++ {
		expected = append(expected, cfg.CPVMIDStart+i)
	}
	for i := 0; i < cfg.WorkerCount; i++ {
		expected = append(expected, cfg.WorkerVMIDStart+i)
	}
	rows := make([]VMStatusRow, 0, len(expected))
	for _, vmid := range expected {
		rows = append(rows, VMStatusRow{VMID: vmid})
	}
	return rows
}

// ── data gathering ────────────────────────────────────────────────────────────

// GatherProxmoxVMRows queries the Proxmox API and populates d.VMs / d.VMAPIok /
// d.VMHint. On API failure it falls back to a cfg-derived expected list.
func GatherProxmoxVMRows(cfg core.Config, d *Data, deps *Deps) {
	d.VMHint = "unknown (set PROXMOX_API_TOKEN_ID/SECRET)"
	var proxmoxVMs []proxmox.VMStatus
	nodeOf := map[int]string{}
	if cfg.ProxmoxTokenID != "" && cfg.ProxmoxTokenSecret != "" {
		if client, err := deps.NewProxmoxClient(cfg); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			nodes := proxmox.SearchNodes(ctx, client, cfg.ProxmoxNode, cfg.ProxmoxNodes, cfg.CPPveNodes, cfg.WorkerPveNodes, cfg.LBPveNodes)
			if vms, err := proxmox.ListAllVMs(ctx, client, nodes); err == nil {
				d.VMAPIok = true
				d.VMHint = ""
				for _, v := range vms {
					proxmoxVMs = append(proxmoxVMs, v.VMStatus)
					nodeOf[v.VMID] = v.Node
				}
			} else {
				d.VMHint = "api error: " + err.Error()
			}
		}
	}

	for _, h := range ClassifyProxmoxVMs(cfg, proxmoxVMs) {
		d.VMs = append(d.VMs, VMStatusRow{VMID: h.VMID, Name: h.Name, Status: h.St, Node: nodeOf[h.VMID]})
	}
	if !d.VMAPIok {
		d.VMs = append(d.VMs, FallbackVMRows(cfg)...)
	}
}

// GatherK8sStatusRows populates d.Nodes, d.NodeRes, and d.Pods from the
// Kubernetes API. Sets d.K8sReachable / d.K8sErr accordingly.
func GatherK8sStatusRows(cfg core.Config, d *Data, deps *Deps) {
	client, err := deps.NewK8sClient(cfg)
	if err != nil {
		d.K8sErr = err.Error()
		return
	}
	d.K8sReachable = true
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	nodes, err := client.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err == nil {
		sort.Slice(nodes.Items, func(i, j int) bool {
			return nodes.Items[i].Name < nodes.Items[j].Name
		})
		for _, n := range nodes.Items {
			d.Nodes = append(d.Nodes, NodeStatusRow{
				Name:    n.Name,
				Ready:   k8shelpers.NodeReadyStatus(n),
				Role:    k8shelpers.NodeRole(n),
				IP:      k8shelpers.NodeInternalIP(n),
				Version: n.Status.NodeInfo.KubeletVersion,
			})
			d.NodeRes = append(d.NodeRes, NodeResRow{
				Name: n.Name,
				CPU:  n.Status.Allocatable.Cpu().String() + " / " + n.Status.Capacity.Cpu().String(),
				Mem:  n.Status.Allocatable.Memory().String() + " / " + n.Status.Capacity.Memory().String(),
				Pods: n.Status.Allocatable.Pods().String(),
			})
		}
	}

	pods, err := client.CoreV1().Pods("kube-system").List(ctx, metav1.ListOptions{})
	if err == nil {
		sort.Slice(pods.Items, func(i, j int) bool { return pods.Items[i].Name < pods.Items[j].Name })
		limit := len(pods.Items)
		if limit > 25 {
			d.PodsTrimmed = len(pods.Items) - 25
			limit = 25
		}
		for i := 0; i < limit; i++ {
			p := pods.Items[i]
			d.Pods = append(d.Pods, PodStatusRow{
				Name:     p.Name,
				Ready:    k8shelpers.PodReady(p),
				Phase:    string(p.Status.Phase),
				Restarts: k8shelpers.PodRestarts(p),
				Node:     p.Spec.NodeName,
			})
		}
	}
}

// GatherData builds a complete Data struct for the given cluster config.
func GatherData(cfg core.Config, deps *Deps) (Data, error) {
	d := Data{
		ClusterName:   cfg.ClusterName,
		InventoryPath: filepath.Join(cfg.LogDir, cfg.ClusterName+"-inventory.yaml"),
	}
	GatherProxmoxVMRows(cfg, &d, deps)
	GatherK8sStatusRows(cfg, &d, deps)
	return d, nil
}
