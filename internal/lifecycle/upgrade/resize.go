package upgrade

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/proxmox"
)

// ResizeVM says which VM gets how much.
type ResizeVM struct {
	Node     string // in Kubernetes
	PVENode  string
	VMID     int
	Cores    int
	MemoryMB int
}

// vmPower is the part of Proxmox a change of size needs.
type vmPower interface {
	SetVMConfig(ctx context.Context, node string, vmid int, params map[string]string) error
	ShutdownVM(ctx context.Context, node string, vmid int, timeout time.Duration) error
	StartVM(ctx context.Context, node string, vmid int) error
}

// Resize changes cores and memory of the VM of a node. Proxmox takes the new
// size at the next start, so it is set first: until then nothing has happened.
// Then the node is emptied, shut down properly and started again.
func Resize(cfg core.Config, pc proxmox.Client, vm ResizeVM, onLine func(string)) error {
	p := &pipeline{onLine: onLine, emit: func(Event) {}, actions: realActions(cfg)}
	return p.resize(pc, vm)
}

func (p *pipeline) resize(pc vmPower, vm ResizeVM) error {
	nodes, err := p.nodes()
	if err != nil {
		return err
	}
	var n NodeInfo
	for _, x := range nodes {
		if x.Name == vm.Node {
			n = x
		}
	}
	if n.Name == "" {
		return fmt.Errorf("node %s not found", vm.Node)
	}
	if err := p.copies(); err != nil {
		return fmt.Errorf("%w – nothing was changed", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	p.onLine(fmt.Sprintf("→ %s gets %d cores and %d MB", n.Name, vm.Cores, vm.MemoryMB))
	if err := pc.SetVMConfig(ctx, vm.PVENode, vm.VMID, map[string]string{"cores": strconv.Itoa(vm.Cores), "memory": strconv.Itoa(vm.MemoryMB)}); err != nil {
		return fmt.Errorf("set the size: %w – nothing was changed", err)
	}
	if hasElsewhere(n, nodes) {
		p.onLine("→ moving the workloads to other nodes")
		defer func() {
			if err := p.uncordon(n.Name); err != nil {
				p.onLine(fmt.Sprintf("WARN: %s is still closed for new workloads (%v) – kubectl uncordon %s", n.Name, err, n.Name))
			}
		}()
		if err := p.kubectl("drain", n.Name, "--ignore-daemonsets", "--delete-emptydir-data", "--force", "--timeout=10m"); err != nil {
			return fmt.Errorf("drain: %w – the VM keeps running, it gets the new size at its next start", err)
		}
	}
	err = p.restart(n, func() error {
		p.onLine("→ shutting the VM down")
		if err := pc.ShutdownVM(ctx, vm.PVENode, vm.VMID, 3*time.Minute); err != nil {
			return fmt.Errorf("shut down: %w", err)
		}
		p.onLine("→ starting it again")
		if err := pc.StartVM(ctx, vm.PVENode, vm.VMID); err != nil {
			return fmt.Errorf("the VM %d is off and does not start: %w", vm.VMID, err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := p.ready(n.Name, n.Version); err != nil {
		return err
	}
	if err := p.copies(); err != nil {
		return err
	}
	p.onLine(fmt.Sprintf("✓ %s is back with %d cores and %d MB", n.Name, vm.Cores, vm.MemoryMB))
	return nil
}
