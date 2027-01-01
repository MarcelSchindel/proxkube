// Package install contains the orchestration logic for the `proxkube install`
// command: step definitions, state persistence, and the step runner.
//
// The public surface is deliberately narrow: callers build an Installer via
// New, then call Run. All Proxmox/SSH/Kubernetes interactions are injected
// through the Deps struct so that each piece can be tested in isolation.
package install

import (
	"context"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/cluster"
	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/proxmox"
)

// Reporter is the install-event sink used by the TUI / plain-text reporter
// in cmd/proxkube. All methods are safe to call from goroutines.
type Reporter interface {
	Header(configPath string, debug, trace bool)
	StepStart(idx, total int, id, name string, timeout time.Duration)
	StepEvent(msg string)
	StepDone(name string, elapsed time.Duration)
	StepFailed(name string, elapsed time.Duration, err error)
	Done(statePath, kubeconfigPath string)
	Close()
}

// Options carries the parsed CLI flags for the install command.
type Options struct {
	unfinished string // mark of an installation that was cut off
	Debug      bool
	Trace      bool
	Reinstall  bool
}

// State is persisted to disk after each completed step so that a re-run can
// skip already-completed work.
type State struct {
	LastCompletedStep string    `json:"last_completed_step"`
	UpdatedAt         time.Time `json:"updated_at"`
	// Building is the mark of the VMs while an installation is running. It
	// stays if the computer goes off in the middle.
	Building string `json:"building,omitempty"`
}

// VMPlan describes a single VM that the installer will create.
type VMPlan struct {
	VMID    int
	Name    string
	IP      string
	Cores   int
	Memory  int
	Disk    string
	Gateway string
	DNS     string
	Mask    string
	Node    string
	Role    cluster.NodeRole
}

// Step is a single named install phase with an optional timeout and a run
// function that receives an explicit reporter so progress can be streamed.
type Step struct {
	ID      string
	Name    string
	Timeout time.Duration
	Run     func(ctx context.Context, cfg core.Config, pc proxmox.Client, opts Options, r Reporter) error
}

// Deps bundles functions and callbacks that the install steps need but that
// live outside the install package (SSH helpers, destroy logic, etc.).
// All fields must be set before passing Deps to Run.
type Deps struct {
	// VMSSSH runs cmd on ip via SSH using the cluster VM credentials.
	VMSSSH func(cfg core.Config, ip, cmd string) (string, error)
	// VMSSHCtx is the context-aware variant.
	VMSSHCtx func(ctx context.Context, cfg core.Config, ip, cmd string) (string, error)
	// VMSSHStream runs cmd on ip and calls onLine for each output line.
	VMSSHStream func(ctx context.Context, cfg core.Config, ip, cmd string, onLine func(string)) error
	// PveSSH runs cmd on the Proxmox host.
	PveSSH func(cfg core.Config, cmd string) (string, error)
	// NewPVERunner returns a PVERunner for use with SetVMSSHKey.
	NewPVERunner func(cfg core.Config) PVERunner
	// WriteRemoteFile writes content to remotePath on ip via SSH.
	WriteRemoteFile func(cfg core.Config, ip, remotePath, content, mode string) error
	// WaitVM waits until the SSH port of a VM answers.
	WaitVM func(ctx context.Context, cfg core.Config, ip string, timeout, interval time.Duration) error
	// SetVMSSHKey injects pubKey into the VM's cloud-init authorized-keys.
	SetVMSSHKey func(pve PVERunner, cfg core.Config, node string, vmid int, pubKey string) error
	// VerifyVMCloudInitAccess checks SSH login with the template user.
	VerifyVMCloudInitAccess func(cfg core.Config, node string, vmid int, expectedUser string) error
	// DestroyVM stops and deletes a VM, if the one with its number has its name.
	DestroyVM func(cfg core.Config, pc proxmox.Client, vm DestroyVM) error
	// DestroyVMPlan returns the ordered list of VMs to destroy.
	DestroyVMPlan func(cfg core.Config) []DestroyVM
	// CreateTemplateOnProxmox auto-creates the cloud-image template.
	CreateTemplateOnProxmox func(cfg core.Config) error
	// LatestStableK8sVersion fetches the latest stable Kubernetes version string.
	LatestStableK8sVersion func() (string, error)
	// ParseSSHPollOutput splits combined poll output into log lines and a status string.
	ParseSSHPollOutput func(combined string) (logLines []string, status string)
	// BuildHAProxyConfig returns the HAProxy configuration for the cluster.
	BuildHAProxyConfig func(cfg core.Config) string
	// BuildKeepalivedConfig returns the keepalived configuration for the given VIP.
	BuildKeepalivedConfig func(clusterName, vip string, primary bool, iface string, peers []string) string
	// LabelNamespaceIfExists adds a PSA enforcement label to a namespace.
	LabelNamespaceIfExists func(cfg core.Config, ns, enforce string)
	// CleanupKnownHostsLocal removes cluster IPs from the local known_hosts.
	CleanupKnownHostsLocal func(cfg core.Config)
	// CleanupKubeConfigContextLocal removes the cluster context from the local kubeconfig.
	CleanupKubeConfigContextLocal func(cfg core.Config)
	// CleanupKnownHostsOnProxmox removes cluster IPs from known_hosts on the PVE host.
	CleanupKnownHostsOnProxmox func(cfg core.Config)
	// CleanupKubectlOnProxmox removes the kubeconfig and kubectl from the PVE host.
	CleanupKubectlOnProxmox func(cfg core.Config)
	// EnvBool reads a boolean env-key from cfg.RawEnv.
	EnvBool func(cfg core.Config, key string, def bool) bool
	// DetectProxmoxStorage returns the best available Proxmox storage pool.
	DetectProxmoxStorage func(cfg core.Config) (string, error)
	// DetectHostNetwork detects the Proxmox host's primary network.
	DetectHostNetwork func(cfg core.Config) (base, prefix, gw string, err error)
	// DetectHostDNS returns the Proxmox host's own IPv4 resolver ("" if unknown).
	// Optional: when nil, VMs use the gateway as DNS server.
	DetectHostDNS func(cfg core.Config) string
}

// LineReporter adapts a line callback to Reporter (only StepEvent is used) –
// for helpers like CloneToNode called outside the installer.
type LineReporter func(string)

func (f LineReporter) Header(string, bool, bool)                         {}
func (f LineReporter) StepStart(int, int, string, string, time.Duration) {}
func (f LineReporter) StepEvent(msg string)                              { f(msg) }
func (f LineReporter) StepDone(string, time.Duration)                    {}
func (f LineReporter) StepFailed(string, time.Duration, error)           {}
func (f LineReporter) Done(string, string)                               {}
func (f LineReporter) Close()                                            {}

// PVERunner is the interface used by SetVMSSHKey; it matches internal/ssh.PVERunner.
type PVERunner interface {
	Run(cmd string) (string, error)
}

// DestroyVM is a VM to destroy during reinstall / rollback.
type DestroyVM struct {
	VMID int
	Name string
	Node string
}
