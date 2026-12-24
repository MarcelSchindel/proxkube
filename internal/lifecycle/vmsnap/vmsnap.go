// Package vmsnap manages Proxmox VM snapshots for all cluster VMs.
package vmsnap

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

// VMRef identifies a cluster VM.
type VMRef struct {
	VMID int
	Name string
	Role string
	Node string // Proxmox node the VM lives on
}

// VMSnapInfo holds snapshot metadata for one cluster VM.
type VMSnapInfo struct {
	VMID      int
	VMName    string
	Role      string
	Snapshots []proxmox.VMSnapshot
	Err       error
}

// ClusterSnapData holds snapshot data for all cluster VMs.
type ClusterSnapData struct {
	VMs []VMSnapInfo
}

// ClusterVMRefs returns all VMs that belong to the cluster, discovered live
// from Proxmox (matching cluster-name prefix). Falls back to cfg-derived VMIDs
// if Proxmox is unreachable.
func ClusterVMRefs(cfg core.Config, pc proxmox.Client) []VMRef {
	lbName := cluster.VMNameLB(cfg.ClusterName)
	cpPrefix := cluster.VMPrefixCP(cfg.ClusterName)
	workerPrefix := cluster.VMPrefixWorker(cfg.ClusterName)

	seen := map[int]VMRef{}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	nodes := proxmox.SearchNodes(ctx, pc, cfg.ProxmoxNode, cfg.ProxmoxNodes, cfg.CPPveNodes, cfg.WorkerPveNodes, cfg.LBPveNodes)
	if vms, err := proxmox.ListAllVMs(ctx, pc, nodes); err == nil {
		for _, vm := range vms {
			name := strings.TrimSpace(vm.Name)
			role := ""
			switch {
			case cfg.LBEnabled && cluster.IsLBName(cfg.ClusterName, name):
				role = "LB"
			case strings.HasPrefix(name, cpPrefix):
				role = "CP"
			case strings.HasPrefix(name, workerPrefix):
				role = "Worker"
			default:
				continue
			}
			seen[vm.VMID] = VMRef{VMID: vm.VMID, Name: name, Role: role, Node: vm.Node}
		}
	}
	if cfg.LBEnabled && cfg.CPCount > 1 {
		if _, ok := seen[cfg.LBVMID]; !ok {
			seen[cfg.LBVMID] = VMRef{VMID: cfg.LBVMID, Name: lbName, Role: "LB", Node: cfg.ProxmoxNode}
		}
	}
	for i := 0; i < cfg.CPCount; i++ {
		vmid := cfg.CPVMIDStart + i
		if _, ok := seen[vmid]; !ok {
			seen[vmid] = VMRef{VMID: vmid, Name: cluster.VMNameCP(cfg.ClusterName, i+1), Role: "CP", Node: cfg.ProxmoxNode}
		}
	}
	for i := 0; i < cfg.WorkerCount; i++ {
		vmid := cfg.WorkerVMIDStart + i
		if _, ok := seen[vmid]; !ok {
			seen[vmid] = VMRef{VMID: vmid, Name: cluster.VMNameWorker(cfg.ClusterName, i+1), Role: "Worker", Node: cfg.ProxmoxNode}
		}
	}

	out := make([]VMRef, 0, len(seen))
	for _, r := range seen {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].VMID < out[j].VMID })
	return out
}

// GatherSnapshots lists snapshots on every cluster VM.
func GatherSnapshots(cfg core.Config) (ClusterSnapData, error) {
	pc, err := proxmox.New(cfg)
	if err != nil {
		return ClusterSnapData{}, err
	}

	refs := ClusterVMRefs(cfg, pc)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	infos := make([]VMSnapInfo, 0, len(refs))
	for _, r := range refs {
		snaps, snapErr := pc.ListVMSnapshots(ctx, r.Node, r.VMID)
		var realSnaps []proxmox.VMSnapshot
		for _, s := range snaps {
			if s.Name != "current" {
				realSnaps = append(realSnaps, s)
			}
		}
		sort.Slice(realSnaps, func(i, j int) bool {
			return realSnaps[i].SnapTime > realSnaps[j].SnapTime
		})
		infos = append(infos, VMSnapInfo{
			VMID: r.VMID, VMName: r.Name, Role: r.Role,
			Snapshots: realSnaps, Err: snapErr,
		})
	}
	return ClusterSnapData{VMs: infos}, nil
}

// CreateSnapshotAllVMs creates a snapshot on every cluster VM in parallel.
func CreateSnapshotAllVMs(cfg core.Config, snapName, desc string, onLine func(string)) error {
	pc, err := proxmox.New(cfg)
	if err != nil {
		return err
	}

	refs := ClusterVMRefs(cfg, pc)

	type result struct {
		name string
		err  error
	}
	results := make(chan result, len(refs))

	for _, r := range refs {
		r := r
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()
			onLine(fmt.Sprintf("→ Snapshotting %s (VMID %d)…", r.Name, r.VMID))
			snapErr := pc.CreateVMSnapshot(ctx, r.Node, r.VMID, snapName, desc)
			if snapErr == nil {
				onLine(fmt.Sprintf("✓ %s — done", r.Name))
			} else {
				onLine(fmt.Sprintf("✗ %s — %v", r.Name, snapErr))
			}
			results <- result{r.Name, snapErr}
		}()
	}

	var firstErr error
	for range refs {
		if r := <-results; r.err != nil && firstErr == nil {
			firstErr = fmt.Errorf("%s: %w", r.name, r.err)
		}
	}
	return firstErr
}

// RollbackVMSnapshot rolls back a single VM to the given snapshot.
func RollbackVMSnapshot(cfg core.Config, vmid int, snapName string, onLine func(string)) error {
	pc, err := proxmox.New(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	onLine(fmt.Sprintf("→ Rolling back VMID %d to snapshot %q…", vmid, snapName))
	if err := pc.RollbackVMSnapshot(ctx, nodeOfVM(ctx, cfg, pc, vmid), vmid, snapName); err != nil {
		return err
	}
	onLine("✓ Rollback complete")
	return nil
}

// RollbackAllVMs rolls every cluster VM that has the snapshot back to it and
// starts the VM again (snapshots are taken without RAM state, so Proxmox
// leaves the VM stopped after the rollback). VMs without the snapshot are
// skipped; it is an error when no VM has it.
func RollbackAllVMs(cfg core.Config, snapName string, onLine func(string)) error {
	pc, err := proxmox.New(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	found := 0
	for _, r := range ClusterVMRefs(cfg, pc) {
		if !hasSnapshot(ctx, pc, r.Node, r.VMID, snapName) {
			continue
		}
		found++
		onLine(fmt.Sprintf("→ Rolling back %s (VMID %d) to %q…", r.Name, r.VMID, snapName))
		if err := pc.RollbackVMSnapshot(ctx, r.Node, r.VMID, snapName); err != nil {
			return fmt.Errorf("%s: %w", r.Name, err)
		}
		if st, err := pc.GetVMCurrentStatus(ctx, r.Node, r.VMID); err == nil && st.Status != "running" {
			onLine(fmt.Sprintf("→ Starting %s…", r.Name))
			if err := pc.StartVM(ctx, r.Node, r.VMID); err != nil {
				return fmt.Errorf("start %s: %w", r.Name, err)
			}
		}
		onLine(fmt.Sprintf("✓ %s rolled back", r.Name))
	}
	if found == 0 {
		return fmt.Errorf("no cluster VM has a snapshot named %q", snapName)
	}
	return nil
}

// DeleteSnapshotAllVMs removes the snapshot from every cluster VM that has it.
func DeleteSnapshotAllVMs(cfg core.Config, snapName string, onLine func(string)) error {
	pc, err := proxmox.New(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	for _, r := range ClusterVMRefs(cfg, pc) {
		if !hasSnapshot(ctx, pc, r.Node, r.VMID, snapName) {
			continue
		}
		if err := pc.DeleteVMSnapshot(ctx, r.Node, r.VMID, snapName); err != nil {
			return fmt.Errorf("%s: %w", r.Name, err)
		}
		onLine(fmt.Sprintf("✓ %s: snapshot %q deleted", r.Name, snapName))
	}
	return nil
}

func hasSnapshot(ctx context.Context, pc proxmox.Client, node string, vmid int, name string) bool {
	snaps, err := pc.ListVMSnapshots(ctx, node, vmid)
	if err != nil {
		return false
	}
	for _, s := range snaps {
		if s.Name == name {
			return true
		}
	}
	return false
}

// DeleteVMSnapshot deletes a snapshot from a single VM.
func DeleteVMSnapshot(cfg core.Config, vmid int, snapName string) error {
	pc, err := proxmox.New(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	return pc.DeleteVMSnapshot(ctx, nodeOfVM(ctx, cfg, pc, vmid), vmid, snapName)
}

// nodeOfVM finds the Proxmox node of vmid (PROXMOX_NODE when not found).
func nodeOfVM(ctx context.Context, cfg core.Config, pc proxmox.Client, vmid int) string {
	nodes := proxmox.SearchNodes(ctx, pc, cfg.ProxmoxNode, cfg.ProxmoxNodes, cfg.CPPveNodes, cfg.WorkerPveNodes, cfg.LBPveNodes)
	vms, _ := proxmox.ListAllVMs(ctx, pc, nodes)
	return proxmox.NodeOf(vms, vmid, cfg.ProxmoxNode)
}

// SnapTimeFmt formats a Unix epoch snapshot timestamp for display.
func SnapTimeFmt(epoch int64) string {
	if epoch == 0 {
		return "—"
	}
	return time.Unix(epoch, 0).Local().Format("2006-01-02 15:04")
}

// SafeSnapName builds a Proxmox-safe snapshot name (max 40 chars,
// alphanumeric + dash + underscore) from prefix + current UTC timestamp.
func SafeSnapName(prefix string) string {
	ts := time.Now().UTC().Format("20060102-150405")
	name := prefix + "-" + ts
	var b strings.Builder
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	s := b.String()
	if len(s) > 40 {
		s = s[len(s)-40:]
	}
	return s
}
