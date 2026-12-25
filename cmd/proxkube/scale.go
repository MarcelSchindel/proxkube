package main

// scale.go — shim: worker scale logic lives in internal/lifecycle/scale.

import (
	"context"
	"fmt"
	"time"

	scalepkg "github.com/MarcelSchindel/proxkube/internal/lifecycle/scale"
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
		K8sVersion:  latestStableKubernetesVersion,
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

func scaleInWorker(cfg runtimeConfig, worker workerNodeInfo, onLine func(string)) error {
	pc, err := newProxmoxClient(cfg)
	if err != nil {
		return err
	}
	return scalepkg.ScaleInWithDeps(cfg, newRealScaleDeps(cfg, pc), worker, onLine)
}

func replaceWorker(cfg runtimeConfig, worker workerNodeInfo, onLine func(string)) error {
	pc, err := newProxmoxClient(cfg)
	if err != nil {
		return err
	}
	sshKey, err := loadTemplateSSHKey(cfg.TemplateSSHKeyFile)
	if err != nil {
		return err
	}
	return scalepkg.ReplaceWorkerWithDeps(cfg, newRealScaleDeps(cfg, pc), sshKey, worker, onLine)
}

func findOrphanVMs(cfg runtimeConfig) ([]orphanVM, error) {
	pc, err := newProxmoxClient(cfg)
	if err != nil {
		return nil, fmt.Errorf("proxmox client: %w", err)
	}
	k8sClient, _ := newKubernetesClient(cfg) // nil is handled by FindOrphanVMs
	return scalepkg.FindOrphanVMs(cfg, pc, k8sClient)
}

func scalePruneOrphans(cfg runtimeConfig, dryRun bool, onLine func(string)) ([]orphanVM, error) {
	pc, err := newProxmoxClient(cfg)
	if err != nil {
		return nil, fmt.Errorf("proxmox client: %w", err)
	}
	k8sClient, _ := newKubernetesClient(cfg)
	destroyFn := func(vmid int, node string) error {
		return destroyVMByID(cfg, pc, vmid, node)
	}
	return scalepkg.PruneOrphans(cfg, pc, k8sClient, dryRun, destroyFn, onLine)
}
