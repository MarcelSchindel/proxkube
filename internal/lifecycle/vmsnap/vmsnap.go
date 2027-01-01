// Package vmsnap manages Proxmox VM snapshots for all cluster VMs.
package vmsnap

import (
	"context"
	"errors"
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

// ClusterVMRefs returns the VMs of the cluster as Proxmox lists them. The
// numbers in the config are not used: a VM that is gone may have left its
// number to one that has nothing to do with the cluster.
func ClusterVMRefs(cfg core.Config, pc proxmox.Client) ([]VMRef, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	nodes := proxmox.SearchNodes(ctx, pc, cfg.ProxmoxNode, cfg.ProxmoxNodes, cfg.CPPveNodes, cfg.WorkerPveNodes, cfg.LBPveNodes)
	vms, err := proxmox.ListAllVMs(ctx, pc, nodes)
	if err != nil {
		return nil, err
	}
	var out []VMRef
	for _, vm := range vms {
		name := strings.TrimSpace(vm.Name)
		role := ""
		switch {
		case cfg.LBEnabled && cluster.IsLBName(cfg.ClusterName, name):
			role = "LB"
		case strings.HasPrefix(name, cluster.VMPrefixCP(cfg.ClusterName)):
			role = "CP"
		case strings.HasPrefix(name, cluster.VMPrefixWorker(cfg.ClusterName)):
			role = "Worker"
		default:
			continue
		}
		out = append(out, VMRef{VMID: vm.VMID, Name: name, Role: role, Node: vm.Node})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].VMID < out[j].VMID })
	return out, nil
}

// GatherSnapshots lists snapshots on every cluster VM.
func GatherSnapshots(cfg core.Config) (ClusterSnapData, error) {
	pc, err := proxmox.New(cfg)
	if err != nil {
		return ClusterSnapData{}, err
	}

	refs, err := ClusterVMRefs(cfg, pc)
	if err != nil {
		return ClusterSnapData{}, err
	}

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

// neverFreeze sets proxmox.Agent for VMs of earlier versions, before the first
// snapshot begins.
func neverFreeze(pc proxmox.Client, refs []VMRef) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	for _, r := range refs {
		if err := pc.SetVMConfig(ctx, r.Node, r.VMID, map[string]string{"agent": proxmox.Agent}); err != nil {
			return fmt.Errorf("no snapshot: %s could freeze the cluster: %w", r.Name, err)
		}
	}
	return nil
}

// CreateSnapshotAllVMs creates a snapshot on every cluster VM in parallel.
func CreateSnapshotAllVMs(cfg core.Config, snapName, desc string, onLine func(string)) error {
	pc, err := newClient(cfg)
	if err != nil {
		return err
	}

	refs, err := ClusterVMRefs(cfg, pc)
	if err != nil {
		return err
	}
	if err := neverFreeze(pc, refs); err != nil {
		return err
	}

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

// RollbackAllVMs takes the cluster back to a snapshot. All VMs are off before
// the first one changes: a control plane that still runs would hand its newer
// data to those that were taken back, while the data of the apps is old.
func RollbackAllVMs(cfg core.Config, snapName string, onLine func(string)) error {
	pc, err := newClient(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	back, err := withSnapshot(ctx, cfg, pc, snapName, onLine)
	if err != nil {
		return err
	}
	step := func(title, want string, do func(VMRef) error) error {
		onLine("→ " + title)
		for _, r := range back {
			if err := do(r); err != nil {
				return fmt.Errorf("%s: %w (start it again with the same command, it goes on)", r.Name, err)
			}
		}
		for _, r := range back {
			if err := waitFor(ctx, pc, r, want); err != nil {
				return err
			}
		}
		return nil
	}
	if err := step("Switching off all VMs…", "stopped", func(r VMRef) error { return pc.StopVM(ctx, r.Node, r.VMID) }); err != nil {
		return err
	}
	if err := step(fmt.Sprintf("Taking all VMs back to %q…", snapName), "", func(r VMRef) error {
		err := pc.RollbackVMSnapshot(ctx, r.Node, r.VMID, snapName)
		if err == nil {
			onLine("  ✓ " + r.Name)
		}
		return err
	}); err != nil {
		return err
	}
	if err := step("Starting all VMs…", "running", func(r VMRef) error { return pc.StartVM(ctx, r.Node, r.VMID) }); err != nil {
		return err
	}
	onLine("✓ The cluster is back at " + snapName + ". Kubernetes answers again in some minutes.")
	return nil
}

// withSnapshot returns the VMs that can go back. All control planes must be
// among them, they only work together in the same state.
func withSnapshot(ctx context.Context, cfg core.Config, pc proxmox.Client, snapName string, onLine func(string)) ([]VMRef, error) {
	refs, err := ClusterVMRefs(cfg, pc)
	if err != nil {
		return nil, err
	}
	var back []VMRef
	missing := ""
	for _, r := range refs {
		s, err := findSnapshot(ctx, pc, r, snapName)
		switch {
		case err != nil:
			return nil, fmt.Errorf("%s: %w", r.Name, err)
		case s != nil && s.SnapState != "":
			return nil, fmt.Errorf("the snapshot %q of %s is not complete: nothing was changed, delete it", snapName, r.Name)
		case s != nil:
			back = append(back, r)
		case r.Role == "CP":
			missing = r.Name
		default:
			onLine(fmt.Sprintf("⚠ %s has no snapshot %q and stays as it is", r.Name, snapName))
		}
	}
	if len(back) == 0 {
		return nil, fmt.Errorf("no cluster VM has a snapshot named %q", snapName)
	}
	if missing != "" {
		return nil, fmt.Errorf("%s has no snapshot %q: the control planes only work together in the same state, nothing was changed", missing, snapName)
	}
	return back, nil
}

// waitFor waits until the VM is in the state, "" does not wait.
func waitFor(ctx context.Context, pc proxmox.Client, r VMRef, want string) error {
	for want != "" {
		if st, err := pc.GetVMCurrentStatus(ctx, r.Node, r.VMID); err == nil && st.Status == want {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s is not %s: %w", r.Name, want, ctx.Err())
		case <-time.After(pollEvery):
		}
	}
	return nil
}

// replaced by tests
var (
	newClient = proxmox.New
	pollEvery = 2 * time.Second
)

// DeleteSnapshotAllVMs removes the snapshot from every cluster VM that has it.
func DeleteSnapshotAllVMs(cfg core.Config, snapName string, onLine func(string)) error {
	pc, err := newClient(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	refs, err := ClusterVMRefs(cfg, pc)
	if err != nil {
		return err
	}
	var failed []error
	for _, r := range refs {
		s, err := findSnapshot(ctx, pc, r, snapName)
		if err == nil && s == nil {
			continue
		}
		if err == nil {
			err = pc.DeleteVMSnapshot(ctx, r.Node, r.VMID, snapName, s.SnapState != "")
		}
		if err != nil { // the others can still go
			onLine(fmt.Sprintf("✗ %s — %v", r.Name, err))
			failed = append(failed, fmt.Errorf("%s: %w", r.Name, err))
			continue
		}
		onLine(fmt.Sprintf("✓ %s: snapshot %q deleted", r.Name, snapName))
	}
	return errors.Join(failed...)
}

// findSnapshot returns the snapshot of a VM with this name, nil if it has none.
func findSnapshot(ctx context.Context, pc proxmox.Client, r VMRef, name string) (*proxmox.VMSnapshot, error) {
	snaps, err := pc.ListVMSnapshots(ctx, r.Node, r.VMID)
	if err != nil {
		return nil, err
	}
	for i := range snaps {
		if snaps[i].Name == name {
			return &snaps[i], nil
		}
	}
	return nil, nil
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
