package main

// install_native.go — shim: delegates runInstallNative to internal/install.
// All orchestration logic lives in internal/install/orchestrator.go.

import (
	"context"
	"os"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/MarcelSchindel/proxkube/internal/install"
	sshpkg "github.com/MarcelSchindel/proxkube/internal/ssh"
)

// installStep is kept here so that installer_ui_reporter.go (which uses
// []installStep for the plan display) continues to compile unchanged.
// Only ID, Name, and Timeout are used by reporters; Run is never called.
type installStep struct {
	ID      string
	Name    string
	Timeout time.Duration
	Run     func(context.Context, runtimeConfig, ProxmoxClient, installOptions) error
}

// runInstallCLI shows the installation as a picture when somebody watches.
func runInstallCLI(cfg runtimeConfig, cfgPath string, args []string) error {
	opts := parseInstallOptions(args)
	if !term.IsTerminal(int(os.Stdout.Fd())) || !stdinIsTerminal() || strings.EqualFold(strings.TrimSpace(os.Getenv("PKGO_TUI")), "false") {
		return runInstallNative(cfg, cfgPath, opts)
	}
	spec := jobSpec{title: "Install " + cfg.ClusterName, args: []string{"install"}, done: "⏎ opens proxkube"}
	for flag, on := range map[string]bool{"--reinstall": opts.Reinstall, "--debug": opts.Debug, "--trace": opts.Trace} {
		if on {
			spec.args = append(spec.args, flag)
		}
	}
	return runPage(cfg, cfgPath, secCluster, "install", job(spec))
}

func runInstallNative(cfg runtimeConfig, cfgPath string, opts installOptions) error {
	pc, err := newProxmoxClient(cfg)
	if err != nil {
		return err
	}

	iOpts := install.Options{
		Debug:     opts.Debug,
		Trace:     opts.Trace,
		Reinstall: opts.Reinstall,
	}

	plan := install.PlanSteps(iOpts)
	shimSteps := make([]installStep, len(plan))
	for i, s := range plan {
		shimSteps[i] = installStep{ID: s.ID, Name: s.Name, Timeout: s.Timeout}
	}

	reporter := newInstallReporter(shimSteps)
	setInstallReporter(reporter)
	defer reporter.Close()
	defer setInstallReporter(&plainInstallReporter{})

	return install.Run(cfg, cfgPath, iOpts, reporter, pc, buildInstallDeps())
}

// buildInstallDeps wires all the cmd/proxkube helper functions into the
// install.Deps struct that internal/install expects.
func buildInstallDeps() install.Deps {
	return install.Deps{
		VMSSSH:      sshpkg.VM,
		VMSSHCtx:    vmSSHCtx,
		VMSSHStream: vmSSHStream,
		PveSSH:      pveSSH,
		NewPVERunner: func(cfg runtimeConfig) install.PVERunner {
			return newPVERunner(cfg)
		},
		WriteRemoteFile:         writeRemoteFile,
		WaitVM:                  sshpkg.WaitVM,
		VerifyVMCloudInitAccess: verifyVMCloudInitAccess,
		SetVMSSHKey: func(pve install.PVERunner, cfg runtimeConfig, node string, vmid int, pubKey string) error {
			return setVMSSHKeyOnNode(pve.(PVERunner), cfg, node, vmid, pubKey)
		},
		DestroyVM: func(cfg runtimeConfig, pc ProxmoxClient, vm install.DestroyVM) error {
			return destroyVMByID(cfg, pc, destroyVM{VMID: vm.VMID, Name: vm.Name, Node: vm.Node})
		},
		DestroyVMPlan: func(cfg runtimeConfig) []install.DestroyVM {
			raw := destroyVMPlan(cfg)
			out := make([]install.DestroyVM, len(raw))
			for i, v := range raw {
				out[i] = install.DestroyVM{VMID: v.VMID, Name: v.Name, Node: v.Node}
			}
			return out
		},
		CreateTemplateOnProxmox:       createTemplateOnProxmox,
		LatestStableK8sVersion:        latestStableKubernetesVersion,
		ParseSSHPollOutput:            parseSSHPollOutput,
		BuildHAProxyConfig:            buildHAProxyConfig,
		BuildKeepalivedConfig:         buildKeepalivedConfig,
		LabelNamespaceIfExists:        labelNamespaceIfExists,
		CleanupKnownHostsLocal:        cleanupKnownHostsLocal,
		CleanupKubeConfigContextLocal: cleanupKubeConfigContextLocal,
		CleanupKnownHostsOnProxmox:    cleanupKnownHostsOnProxmox,
		CleanupKubectlOnProxmox:       cleanupKubectlOnProxmox,
		EnvBool:                       envBool,
		DetectProxmoxStorage:          detectProxmoxStorage,
		DetectHostNetwork:             detectHostNetwork,
		DetectHostDNS:                 detectHostDNS,
	}
}
