package scale

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/core"
	installpkg "github.com/MarcelSchindel/proxkube/internal/install"
	"github.com/MarcelSchindel/proxkube/internal/lifecycle/upgrade"
	sshpkg "github.com/MarcelSchindel/proxkube/internal/ssh"
)

// ExternalNode describes a machine outside Proxmox (mini PC, Raspberry Pi …)
// that joins the cluster as a worker.
type ExternalNode struct {
	Name string // Kubernetes node name / hostname
	IP   string
	User string // SSH user with passwordless sudo; proxkube's key must be authorized
	// ControlPlane joins the machine as an additional control plane (etcd
	// member) instead of a worker – the third "vote" that keeps a cluster on
	// two Proxmox hosts running when one host fails. It keeps the
	// control-plane taint, so no apps are scheduled on it.
	ControlPlane bool
}

// minControlPlaneMB is the RAM an external control plane needs (etcd,
// API server, controller manager, scheduler, kubelet, CNI).
const minControlPlaneMB = 1800

var nodeNameRE = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)

// ValidateExternalNode checks name and address before anything is touched.
func ValidateExternalNode(n ExternalNode) error {
	switch {
	case !nodeNameRE.MatchString(n.Name):
		return fmt.Errorf("invalid node name %q (lowercase letters, digits and '-')", n.Name)
	case strings.TrimSpace(n.IP) == "" || strings.ContainsAny(n.IP, " ;&|$`"):
		return fmt.Errorf("invalid host %q", n.IP)
	case n.User == "" || strings.ContainsAny(n.User, " ;&|$`@"):
		return fmt.Errorf("invalid user %q", n.User)
	}
	return nil
}

// osSupported reports whether /etc/os-release describes Ubuntu or Debian
// (the node preparation uses apt and the pkgs.k8s.io deb repository).
func osSupported(osRelease string) bool {
	for _, l := range strings.Split(osRelease, "\n") {
		if strings.HasPrefix(l, "ID=") || strings.HasPrefix(l, "ID_LIKE=") {
			v := strings.Trim(strings.TrimPrefix(strings.TrimPrefix(l, "ID="), "ID_LIKE="), `"`)
			if strings.Contains(v, "ubuntu") || strings.Contains(v, "debian") {
				return true
			}
		}
	}
	return false
}

// JoinExternalNode prepares a non-Proxmox machine with the same steps as a
// new worker VM and joins it to the cluster. The machine's network config is
// left alone (no gateway/netplan changes).
func JoinExternalNode(cfg core.Config, deps Deps, n ExternalNode, onLine func(string)) error {
	if err := ValidateExternalNode(n); err != nil {
		return err
	}
	ext := cfg
	ext.TemplateUser = n.User
	ext.WorkerGateway = "" // keep the device's own network setup
	runner := sshpkg.NewVMRunner(ext)

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Minute)
	defer cancel()

	onLine(fmt.Sprintf("→ Checking SSH and sudo on %s@%s…", n.User, n.IP))
	out, err := runner.RunCtx(ctx, n.IP, "sudo -n true && cat /etc/os-release && uname -m && free -m | awk '/Mem:/ {print $2\" MB RAM\"}'")
	if err != nil {
		return fmt.Errorf("SSH/sudo check failed — is proxkube's public key in ~/.ssh/authorized_keys and sudo passwordless? %w\n%s", err, strings.TrimSpace(out))
	}
	if !osSupported(out) {
		return fmt.Errorf("unsupported OS (need Ubuntu or Debian):\n%s", strings.TrimSpace(out))
	}
	if n.ControlPlane {
		if err := checkExternalControlPlane(cfg, out); err != nil {
			return err
		}
	}
	for _, l := range tailLines(out, 2) {
		onLine("  " + l)
	}

	onLine(fmt.Sprintf("→ Preparing %s (container runtime, kubeadm, kubelet)…", n.Name))
	if err := prepareExternal(ctx, ext, deps, runner, n, onLine); err != nil {
		return fmt.Errorf("prepare %s: %w", n.Name, err)
	}

	joinCmd, err := externalJoinCommand(cfg, deps, n, onLine)
	if err != nil {
		return err
	}
	as := ""
	if n.ControlPlane {
		as = " as control plane (etcd member)"
	}
	onLine(fmt.Sprintf("→ Joining %s%s…", n.Name, as))
	if out, err := runner.RunCtx(ctx, n.IP, "sudo "+joinCmd); err != nil {
		for _, l := range tailLines(out, 10) {
			onLine("    " + l)
		}
		return fmt.Errorf("join: %w", err)
	}
	onLine("→ Approving kubelet CSRs…")
	approveCSRsWithRetry(deps, 1, onLine)
	if n.ControlPlane {
		if _, err := deps.Kubectl("label", "node", n.Name, "proxkube.io/external=true", userLabel(n.User), "--overwrite"); err != nil {
			onLine(fmt.Sprintf("  ⚠ label node: %v", err))
		}
		onLine(fmt.Sprintf("✓ %s joined as control plane – etcd now has one more member.", n.Name))
		if !containsIP(cfg.ExternalCPIPs(), n.IP) {
			onLine(fmt.Sprintf("  Note: add CP_EXTERNAL_IPS=%q to the .env so the load balancers use %s as API server.", n.IP, n.Name))
		}
		return nil
	}
	if _, err := deps.Kubectl("label", "node", n.Name, "proxkube.io/external=true", userLabel(n.User), "node-role.kubernetes.io/worker=", "--overwrite"); err != nil {
		onLine(fmt.Sprintf("  ⚠ label node: %v", err))
	}
	onLine(fmt.Sprintf("✓ %s joined the cluster as a worker.", n.Name))
	return nil
}

func prepareExternal(ctx context.Context, cfg core.Config, deps Deps, ssh sshpkg.VMRunner, n ExternalNode, onLine func(string)) error {
	if err := prepareWorkerNode(ctx, cfg, ssh, deps.K8sVersion, n.Name, n.IP, true, onLine); err != nil || !n.ControlPlane {
		return err
	}
	return installpkg.HardenExternalControlPlane(cfg, func(cmd string) error { _, err := ssh.RunCtx(ctx, n.IP, cmd); return err })
}

// externalJoinCommand builds the kubeadm join command for the device (with
// certificate key for a control plane).
func externalJoinCommand(cfg core.Config, deps Deps, n ExternalNode, onLine func(string)) (string, error) {
	cp1 := core.IncrementIPv4(cfg.CPIPStart, 0)
	onLine("→ Fetching kubeadm join command from the control plane…")
	joinOut, err := deps.SSH.Run(cp1, "sudo kubeadm token create --print-join-command")
	if err != nil {
		return "", fmt.Errorf("fetch join command: %w", err)
	}
	joinCmd := strings.TrimSpace(joinOut)
	if joinCmd == "" {
		return "", fmt.Errorf("empty join command")
	}
	joinCmd += " --node-name " + shellEscape(n.Name)
	if !n.ControlPlane {
		return joinCmd, nil
	}
	onLine("→ Uploading control-plane certificates (valid 2 h)…")
	keyOut, err := deps.SSH.Run(cp1, "sudo kubeadm init phase upload-certs --upload-certs | tail -n 1")
	certKey := strings.TrimSpace(keyOut)
	if err != nil || certKey == "" {
		return "", fmt.Errorf("upload certs: %w %s", err, certKey)
	}
	return joinCmd + " --control-plane --certificate-key " + shellEscape(certKey) + " --apiserver-advertise-address " + shellEscape(n.IP), nil
}

// checkExternalControlPlane refuses a control-plane join that cannot work:
// without a load balancer the cluster endpoint is cp1's own address, and a
// machine below ~1.8 GB RAM starves etcd.
func checkExternalControlPlane(cfg core.Config, probe string) error {
	if !cfg.LBEnabled {
		return fmt.Errorf("an extra control plane needs the API load balancer (LB_ENABLED=\"true\", ideally LB_COUNT=2) – " +
			"otherwise the cluster endpoint is cp-1 and fails with it")
	}
	if mb := memMBFromProbe(probe); mb > 0 && mb < minControlPlaneMB {
		return fmt.Errorf("the device has %d MB RAM – a control plane needs at least %d MB", mb, minControlPlaneMB)
	}
	return nil
}

// memMBFromProbe reads the "<n> MB RAM" line of the SSH probe.
func memMBFromProbe(probe string) int {
	for _, l := range strings.Split(probe, "\n") {
		var mb int
		if _, err := fmt.Sscanf(strings.TrimSpace(l), "%d MB RAM", &mb); err == nil {
			return mb
		}
	}
	return 0
}

func containsIP(list []string, ip string) bool {
	for _, x := range list {
		if x == ip {
			return true
		}
	}
	return false
}

// userLabel keeps the user, later updates log in with it too.
func userLabel(user string) string { return upgrade.UserLabel + "=" + user }
