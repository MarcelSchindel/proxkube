package ssh

import (
	"context"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

// VMRunner abstracts SSH access to cluster VMs. The real implementation
// delegates to VM/VMCtx/VMStream; tests provide a fake without touching the
// network.
type VMRunner interface {
	Run(ip, cmd string) (string, error)
	RunCtx(ctx context.Context, ip, cmd string) (string, error)
	Stream(ctx context.Context, ip, cmd string, onLine func(string)) error
}

// PVERunner abstracts SSH access to the Proxmox host itself. The real
// implementation delegates to Run; tests provide a fake.
type PVERunner interface {
	Run(cmd string) (string, error)
}

// NewVMRunner returns a VMRunner backed by the real SSH client.
func NewVMRunner(cfg core.Config) VMRunner { return &realVMRunner{cfg: cfg} }

// NewPVERunner returns a PVERunner backed by the real SSH client.
func NewPVERunner(cfg core.Config) PVERunner { return realPVERunner{cfg: cfg} }

type realVMRunner struct{ cfg core.Config }

func (r *realVMRunner) Run(ip, cmd string) (string, error) {
	return VM(r.cfg, ip, cmd)
}
func (r *realVMRunner) RunCtx(ctx context.Context, ip, cmd string) (string, error) {
	return VMCtx(ctx, r.cfg, ip, cmd)
}
func (r *realVMRunner) Stream(ctx context.Context, ip, cmd string, onLine func(string)) error {
	return VMStream(ctx, r.cfg, ip, cmd, onLine)
}

type realPVERunner struct{ cfg core.Config }

func (r realPVERunner) Run(cmd string) (string, error) {
	return Run(r.cfg, cmd)
}
