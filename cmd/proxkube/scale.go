package main

// scale.go — shim: worker scale logic lives in internal/lifecycle/scale.

import (
	"context"
	"fmt"
	"time"

	scalepkg "github.com/MarcelSchindel/proxkube/internal/lifecycle/scale"
	upgradepkg "github.com/MarcelSchindel/proxkube/internal/lifecycle/upgrade"
	sshpkg "github.com/MarcelSchindel/proxkube/internal/ssh"
)

// Type aliases so all callers in scale_ui*.go compile unchanged.
type workerNodeInfo = scalepkg.WorkerNodeInfo
type scaleData = scalepkg.ScaleData
type orphanVM = scalepkg.OrphanVM

func gatherScaleData(cfg runtimeConfig) (scaleData, error) {
	return scalepkg.GatherScaleData(cfg)
}

func newRealScaleDeps(cfg runtimeConfig, pc ProxmoxClient) scalepkg.Deps {
	return scalepkg.Deps{
		PC:  pc,
		SSH: newVMSSHRunner(cfg),
		PVE: newPVERunner(cfg),
		WaitSSH: func(ctx context.Context, ip string) error {
			return sshpkg.WaitVM(ctx, cfg, ip, 8*time.Minute, 5*time.Second)
		},
		Kubectl:     func(args ...string) (string, error) { return kubectlRun(cfg, args...) },
		K8sVersion:  func() (string, error) { return upgradepkg.ClusterVersion(cfg) },
		ApproveCSRs: func() (int, []string) { return approveKubeletCSRs(cfg) },
		CSRSleep:    func() { time.Sleep(5 * time.Second) },
	}
}

func scaleOutWorkers(cfg runtimeConfig, count int, onLine func(string)) error {
	pc, err := newProxmoxClient(cfg)
	if err != nil {
		return err
	}
	return scalepkg.ScaleOutWithDeps(cfg, newRealScaleDeps(cfg, pc), count, onLine)
}

func scaleInWorker(cfg runtimeConfig, worker workerNodeInfo, force bool, onLine func(string)) error {
	pc, err := newProxmoxClient(cfg)
	if err != nil {
		return err
	}
	return scalepkg.RemoveWorker(cfg, newRealScaleDeps(cfg, pc), worker, force, onLine)
}

func findOrphanVMs(cfg runtimeConfig) ([]orphanVM, error) {
	pc, err := newProxmoxClient(cfg)
	if err != nil {
		return nil, fmt.Errorf("proxmox client: %w", err)
	}
	k8sClient, err := newKubernetesClient(cfg)
	if err != nil {
		return nil, err
	}
	return scalepkg.FindOrphanVMs(cfg, pc, k8sClient)
}

func scalePruneOrphans(cfg runtimeConfig, dryRun bool, onLine func(string)) ([]orphanVM, error) {
	pc, err := newProxmoxClient(cfg)
	if err != nil {
		return nil, fmt.Errorf("proxmox client: %w", err)
	}
	k8sClient, err := newKubernetesClient(cfg)
	if err != nil {
		return nil, err
	}
	destroyFn := func(o orphanVM, node string) error {
		return destroyVMByID(cfg, pc, destroyVM{VMID: o.VMID, Name: o.Name, Node: node})
	}
	return scalepkg.PruneOrphans(cfg, pc, k8sClient, dryRun, destroyFn, onLine)
}
