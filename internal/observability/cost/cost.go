// Package cost gathers CPU/memory/disk/network utilisation metrics for all
// cluster VMs from the Proxmox API.
package cost

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/cluster"
	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/proxmox"
)

// VMRow holds resource utilisation for one cluster VM.
type VMRow struct {
	VMID      int
	Name      string
	Role      string
	Status    string
	CPUPct    float64
	CPUs      int
	MemUsed   uint64
	MemMax    uint64
	DiskUsed  uint64
	DiskMax   uint64
	DiskKnown bool // false when guest agent unavailable (VM stopped / no agent)
	NetIn     uint64
	NetOut    uint64
	Err       error
}

// ClusterData holds cost rows for all cluster VMs.
type ClusterData struct {
	ClusterName string
	Rows        []VMRow
}

// GatherClusterData queries Proxmox for current utilisation of all cluster VMs.
func GatherClusterData(cfg core.Config) (ClusterData, error) {
	pc, err := proxmox.New(cfg)
	if err != nil {
		return ClusterData{}, fmt.Errorf("proxmox client: %w", err)
	}

	refs, err := listVMRefs(cfg, pc)
	if err != nil {
		return ClusterData{}, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	rows := make([]VMRow, 0, len(refs))
	for _, ref := range refs {
		rows = append(rows, fetchVMRow(ctx, pc, cfg, ref))
	}
	return ClusterData{ClusterName: cfg.ClusterName, Rows: rows}, nil
}

// FmtBytes formats a byte count as a human-readable string (G/M/K/B suffix).
func FmtBytes(b uint64) string {
	const (
		KB = 1024
		MB = 1024 * KB
		GB = 1024 * MB
	)
	switch {
	case b >= GB:
		return fmt.Sprintf("%.1fG", float64(b)/float64(GB))
	case b >= MB:
		return fmt.Sprintf("%.1fM", float64(b)/float64(MB))
	case b >= KB:
		return fmt.Sprintf("%.1fK", float64(b)/float64(KB))
	default:
		return fmt.Sprintf("%dB", b)
	}
}

type vmRef struct {
	vmid int
	name string
	role string
	node string
}

func listVMRefs(cfg core.Config, pc proxmox.Client) ([]vmRef, error) {
	listCtx, listCancel := context.WithTimeout(context.Background(), 20*time.Second)
	allVMs, err := proxmox.ListAllVMs(listCtx, pc, proxmox.SearchNodes(listCtx, pc, cfg.ProxmoxNode, cfg.ProxmoxNodes, cfg.CPPveNodes, cfg.WorkerPveNodes, cfg.LBPveNodes))
	listCancel()
	if err != nil {
		return nil, fmt.Errorf("list VMs: %w", err)
	}

	prefix := cfg.ClusterName + "-"
	roleOrder := map[string]int{"LB": 0, "CP": 1, "Worker": 2}
	var refs []vmRef
	for _, vm := range allVMs {
		if !strings.HasPrefix(vm.Name, prefix) {
			continue
		}
		suffix := strings.TrimPrefix(vm.Name, prefix)
		var role string
		switch {
		case suffix == string(cluster.RoleLB) || strings.HasPrefix(suffix, string(cluster.RoleLB)+"-"):
			role = "LB"
		case suffix == string(cluster.RoleCP) || strings.HasPrefix(suffix, string(cluster.RoleCP)+"-"):
			role = "CP"
		case suffix == string(cluster.RoleWorker) || strings.HasPrefix(suffix, string(cluster.RoleWorker)+"-"):
			role = "Worker"
		default:
			continue
		}
		refs = append(refs, vmRef{vm.VMID, vm.Name, role, vm.Node})
	}
	sort.Slice(refs, func(i, j int) bool {
		oi, oj := roleOrder[refs[i].role], roleOrder[refs[j].role]
		if oi != oj {
			return oi < oj
		}
		return refs[i].name < refs[j].name
	})
	return refs, nil
}

func fetchVMRow(ctx context.Context, pc proxmox.Client, cfg core.Config, ref vmRef) VMRow {
	stat, statErr := pc.GetVMCurrentStatus(ctx, ref.node, ref.vmid)
	if statErr != nil {
		return VMRow{VMID: ref.vmid, Name: ref.name, Role: ref.role, Status: "error", Err: statErr}
	}
	diskUsed, diskKnown := fetchRootFsDiskUsed(pc, ref.node, ref.vmid, stat.Status)
	return VMRow{
		VMID:      ref.vmid,
		Name:      ref.name,
		Role:      ref.role,
		Status:    stat.Status,
		CPUPct:    stat.CPU * 100,
		CPUs:      stat.CPUs,
		MemUsed:   stat.Mem,
		MemMax:    stat.MaxMem,
		DiskUsed:  diskUsed,
		DiskMax:   stat.MaxDisk,
		DiskKnown: diskKnown,
		NetIn:     stat.NetIn,
		NetOut:    stat.NetOut,
	}
}

func fetchRootFsDiskUsed(pc proxmox.Client, node string, vmid int, status string) (uint64, bool) {
	if status != "running" {
		return 0, false
	}
	agentCtx, agentCancel := context.WithTimeout(context.Background(), 5*time.Second)
	fsInfo, fsErr := pc.GetVMFsInfo(agentCtx, node, vmid)
	agentCancel()
	if fsErr != nil {
		return 0, false
	}
	for _, fs := range fsInfo {
		if fs.MountPoint == "/" {
			return fs.UsedBytes, true
		}
	}
	return 0, false
}
