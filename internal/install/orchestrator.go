package install

// orchestrator.go — top-level installer: builds the step list, manages
// context cancellation, writes install-state after each step, and delegates
// to the per-phase step* functions.

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/proxmox"
)

// PlanSteps returns the ordered list of steps (ID, Name, Timeout only) for the
// given options. Callers use this to construct a reporter before calling Run.
func PlanSteps(opts Options) []Step {
	steps := []Step{}
	if opts.Reinstall {
		steps = append(steps, Step{
			ID: "reinstall_cleanup", Name: "Destroy existing VMs and template", Timeout: 5 * time.Minute,
		})
	}
	steps = append(steps,
		Step{ID: "ensure_ssh_key", Name: "Ensure SSH keypair", Timeout: 30 * time.Second},
		Step{ID: "host_network", Name: "Ensure host bridge and NAT", Timeout: 2 * time.Minute},
		Step{ID: "preflight_vmid", Name: "Preflight VMID conflicts", Timeout: 45 * time.Second},
		Step{ID: "template_exists", Name: "Template existence check", Timeout: 45 * time.Second},
		Step{ID: "create_vms", Name: "Create VMs from template", Timeout: 30 * time.Minute},
		Step{ID: "start_vms", Name: "Start VMs", Timeout: 5 * time.Minute},
		Step{ID: "wait_ssh", Name: "Wait for SSH reachability", Timeout: 12 * time.Minute},
		Step{ID: "setup_lb", Name: "Configure load balancer (HAProxy + keepalived)", Timeout: 12 * time.Minute},
		Step{ID: "install_k8s", Name: "Install Kubernetes packages", Timeout: 60 * time.Minute},
		Step{ID: "init_cp", Name: "Initialize control plane", Timeout: 15 * time.Minute},
		Step{ID: "install_cni", Name: "Install CNI", Timeout: 10 * time.Minute},
		Step{ID: "join_cps", Name: "Join additional control planes", Timeout: 15 * time.Minute},
		Step{ID: "join_workers", Name: "Join worker nodes", Timeout: 15 * time.Minute},
		Step{ID: "approve_csrs", Name: "Approve kubelet serving certificates", Timeout: 3 * time.Minute},
		Step{ID: "wait_nodes", Name: "Wait for all nodes Ready", Timeout: 15 * time.Minute},
		Step{ID: "node_meta", Name: "Apply node labels and taints", Timeout: 10 * time.Minute},
		Step{ID: "kubeconfig", Name: "Fetch kubeconfig to local host", Timeout: 2 * time.Minute},
		Step{ID: "kubeconfig_pve", Name: "Upload kubeconfig to Proxmox", Timeout: 2 * time.Minute},
		Step{ID: "helm_pve", Name: "Install Helm on Proxmox host", Timeout: 3 * time.Minute},
		Step{ID: "inventory", Name: "Write cluster inventory file", Timeout: 2 * time.Minute},
	)
	return steps
}

// Run executes the full install workflow.  It wires together all step
// functions, runs them in order with per-step timeouts, and calls the
// reporter at each lifecycle event.
func Run(cfg core.Config, cfgPath string, opts Options, r Reporter, pc proxmox.Client, deps Deps) error {
	// templateAutoCreatedThisRun tracks whether we auto-created the cloud-image
	// template in this run so we can delete it on rollback.
	templateAutoCreatedThisRun := false

	steps := buildSteps(deps, opts, &templateAutoCreatedThisRun)

	r.Header(cfgPath, opts.Debug, opts.Trace)

	if err := AutoDetectInputs(deps, r, &cfg); err != nil {
		r.StepEvent(fmt.Sprintf("  - autodetect warning: %v", err))
	}

	rootCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	statePath := StatePath(cfgPath)
	for i, s := range steps {
		start := time.Now()
		timeout := s.Timeout
		if timeout <= 0 {
			timeout = 2 * time.Minute
		}
		r.StepStart(i+1, len(steps), s.ID, s.Name, timeout)
		Emit(r, Event{T: "step", Idx: i + 1, Total: len(steps), ID: s.ID, Name: s.Name, State: "start"})
		ctx, cancel := context.WithTimeout(rootCtx, timeout)
		err := s.Run(ctx, cfg, pc, opts, r)
		cancel()
		if err != nil {
			r.StepFailed(s.Name, time.Since(start), err)
			Emit(r, Event{T: "step", Idx: i + 1, Total: len(steps), ID: s.ID, Name: s.Name, State: "failed",
				MS: time.Since(start).Milliseconds(), Error: err.Error()})
			r.StepEvent("  - installer aborted, running cleanup rollback")
			cerr := cleanupInstallFailure(deps, cfg, pc, templateAutoCreatedThisRun, r)
			Emit(r, Event{T: "done", State: "failed"})
			if cerr != nil {
				r.StepEvent(fmt.Sprintf("  - rollback warning: %v", cerr))
			} else {
				r.StepEvent("  - rollback complete: VMs cleaned")
			}
			return fmt.Errorf("%s failed after %s: %w", s.ID, time.Since(start).Round(time.Millisecond), err)
		}
		r.StepDone(s.Name, time.Since(start))
		Emit(r, Event{T: "step", Idx: i + 1, Total: len(steps), ID: s.ID, Name: s.Name, State: "done", MS: time.Since(start).Milliseconds()})
		_ = WriteState(statePath, State{
			LastCompletedStep: s.ID,
			UpdatedAt:         time.Now().UTC(),
		})
	}
	time.Sleep(1200 * time.Millisecond)
	r.Done(statePath, core.ExpandHome(cfg.KubeconfigPath))
	Emit(r, Event{T: "done", State: "ok"})
	return nil
}

// buildSteps constructs the ordered list of install steps.
func buildSteps(deps Deps, opts Options, templateAutoCreatedThisRun *bool) []Step {
	steps := []Step{}
	if opts.Reinstall {
		steps = append(steps, Step{
			ID: "reinstall_cleanup", Name: "Destroy existing VMs and template", Timeout: 5 * time.Minute,
			Run: StepReinstallCleanup(deps),
		})
	}
	steps = append(steps,
		Step{ID: "ensure_ssh_key", Name: "Ensure SSH keypair", Timeout: 30 * time.Second, Run: StepEnsureSSHKey(deps)},
		Step{ID: "host_network", Name: "Ensure host bridge and NAT", Timeout: 2 * time.Minute, Run: StepEnsureHostNetwork(deps)},
		Step{ID: "preflight_vmid", Name: "Preflight VMID conflicts", Timeout: 45 * time.Second, Run: StepPreflightVMIDConflicts(deps)},
		Step{ID: "template_exists", Name: "Template existence check", Timeout: 45 * time.Second, Run: StepTemplateExists(deps, templateAutoCreatedThisRun)},
		Step{ID: "create_vms", Name: "Create VMs from template", Timeout: 30 * time.Minute, Run: StepCreateVMs(deps)},
		Step{ID: "start_vms", Name: "Start VMs", Timeout: 5 * time.Minute, Run: StepStartVMs(deps)},
		Step{ID: "wait_ssh", Name: "Wait for SSH reachability", Timeout: 12 * time.Minute, Run: StepWaitForSSH(deps)},
		Step{ID: "setup_lb", Name: "Configure load balancer (HAProxy + keepalived)", Timeout: 12 * time.Minute, Run: StepSetupLoadBalancer(deps)},
		Step{ID: "install_k8s", Name: "Install Kubernetes packages", Timeout: 60 * time.Minute, Run: StepInstallK8sPackages(deps)},
		Step{ID: "init_cp", Name: "Initialize control plane", Timeout: 15 * time.Minute, Run: StepInitControlPlane(deps)},
		Step{ID: "install_cni", Name: "Install CNI", Timeout: 10 * time.Minute, Run: StepInstallCNI(deps)},
		Step{ID: "join_cps", Name: "Join additional control planes", Timeout: 15 * time.Minute, Run: StepJoinControlPlanes(deps)},
		Step{ID: "join_workers", Name: "Join worker nodes", Timeout: 15 * time.Minute, Run: StepJoinWorkers(deps)},
		Step{ID: "approve_csrs", Name: "Approve kubelet serving certificates", Timeout: 3 * time.Minute, Run: StepApproveKubeletCSRs(deps)},
		Step{ID: "wait_nodes", Name: "Wait for all nodes Ready", Timeout: 15 * time.Minute, Run: StepWaitForAllNodesReady(deps)},
		Step{ID: "node_meta", Name: "Apply node labels and taints", Timeout: 10 * time.Minute, Run: StepApplyNodeMetadata(deps)},
		Step{ID: "kubeconfig", Name: "Fetch kubeconfig to local host", Timeout: 2 * time.Minute, Run: StepFetchKubeconfig(deps)},
		Step{ID: "kubeconfig_pve", Name: "Upload kubeconfig to Proxmox", Timeout: 2 * time.Minute, Run: StepSetupKubectlOnProxmox(deps)},
		Step{ID: "helm_pve", Name: "Install Helm on Proxmox host", Timeout: 3 * time.Minute, Run: StepInstallHelmOnProxmox(deps)},
		Step{ID: "inventory", Name: "Write cluster inventory file", Timeout: 2 * time.Minute, Run: StepWriteInventory(deps)},
	)
	return steps
}

// cleanupInstallFailure destroys all cluster VMs and optionally the
// auto-created template after an install failure.
func cleanupInstallFailure(deps Deps, cfg core.Config, pc proxmox.Client, deleteTemplate bool, r Reporter) error {
	var firstErr error
	for _, vm := range deps.DestroyVMPlan(cfg) {
		if err := deps.DestroyVMByID(cfg, pc, vm.VMID, vm.Node); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		Emit(r, Event{T: "vm", VMID: vm.VMID, Node: vm.Node, State: "removed"})
	}
	if deleteTemplate {
		if err := deps.DestroyVMByID(cfg, pc, cfg.TemplateVMID, cfg.ProxmoxNode); err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("remove auto-created template vmid %d: %w", cfg.TemplateVMID, err)
			}
		}
	}
	return firstErr
}
