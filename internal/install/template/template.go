// Package template handles the Proxmox template lifecycle: cloud-image download,
// virt-customize baking, VM template creation, SSH key injection, and cloud-init
// verification.
package template

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/install"
	"github.com/MarcelSchindel/proxkube/internal/proxmox"
	sshpkg "github.com/MarcelSchindel/proxkube/internal/ssh"
)

// Deps bundles the injectable dependencies used by this package so that no
// import from cmd/proxkube is needed and all side-effects can be faked in
// tests.
type Deps struct {
	// PveSSH runs cmd on the Proxmox host and returns combined stdout+stderr.
	PveSSH func(cfg core.Config, cmd string) (string, error)
	// Eventf emits a progress line to the install reporter / TUI.
	Eventf func(format string, args ...any)
	// LatestStableK8sVersion fetches the latest stable Kubernetes version string.
	LatestStableK8sVersion func() (string, error)
}

// PVERunner is re-exported so cmd/proxkube can satisfy it with the ssh package
// type without importing this package's internals.
type PVERunner = sshpkg.PVERunner

// CreateTemplateOnProxmox automates the full cloud-image template lifecycle on
// a Proxmox host: download → bake → qm create → importdisk → qm template.
func CreateTemplateOnProxmox(deps Deps, cfg core.Config) error {
	codename := strings.TrimSpace(cfg.EnvString("UBUNTU_CODENAME"))
	if codename == "" {
		codename = "noble"
	}
	distro, imageURL, imgExt, err := CloudImageForCodename(codename)
	if err != nil {
		return err
	}
	imgFile := fmt.Sprintf("/tmp/%s-cloudimg.%s", codename, imgExt)
	templateName := fmt.Sprintf("%s-%s-template", distro, codename)
	bridge := strings.TrimSpace(cfg.EnvString("PROXMOX_BRIDGE"))
	if bridge == "" {
		bridge = "vmbr0"
	}

	netdev := install.ShellEscape(bridge)
	if len(cfg.HetznerHosts()) > 0 {
		netdev += ",mtu=1" // take over the bridge's MTU: a Hetzner vSwitch carries 1400 bytes only
	}

	deps.Eventf("  - fetching latest stable Kubernetes version")
	k8sVersion, err := deps.LatestStableK8sVersion()
	if err != nil {
		return fmt.Errorf("fetch latest kubernetes version: %w", err)
	}
	k8sVersion = strings.TrimPrefix(strings.TrimSpace(k8sVersion), "v")
	deps.Eventf("  - latest stable Kubernetes: v%s", k8sVersion)

	deps.Eventf("  - downloading %s cloud image (%s)", distro, codename)
	if _, err := deps.PveSSH(cfg, fmt.Sprintf(
		"wget -q -O %s %s || curl -fsSL -o %s %s",
		install.ShellEscape(imgFile), install.ShellEscape(imageURL),
		install.ShellEscape(imgFile), install.ShellEscape(imageURL),
	)); err != nil {
		return fmt.Errorf("download cloud image: %w", err)
	}

	if err := slimCloudImage(deps, cfg, imgFile, codename, k8sVersion); err != nil {
		deps.Eventf("  - WARN: image build failed: %v", err)
		// A partial virt-customize run leaves the image in a corrupted state.
		// Re-download the clean image so qm importdisk doesn't fail on a broken file.
		deps.Eventf("  - re-downloading clean image to recover from failed build...")
		if _, dlErr := deps.PveSSH(cfg, fmt.Sprintf(
			"rm -f %s && (wget -q -O %s %s || curl -fsSL -o %s %s)",
			install.ShellEscape(imgFile),
			install.ShellEscape(imgFile), install.ShellEscape(imageURL),
			install.ShellEscape(imgFile), install.ShellEscape(imageURL),
		)); dlErr != nil {
			return fmt.Errorf("re-download cloud image after build failure: %w", dlErr)
		}
		deps.Eventf("  - clean image ready — VMs will use apt-get at runtime (no pre-baked packages)")
	}

	deps.Eventf("  - creating the template VM")
	createCmd := fmt.Sprintf(
		"qm create %d --name %s --memory 2048 --cores 2 --net0 virtio,bridge=%s --ostype l26 --machine q35 --bios ovmf --efidisk0 %s:0,efitype=4m 2>/dev/null || qm create %d --name %s --memory 2048 --cores 2 --net0 virtio,bridge=%s --ostype l26",
		cfg.TemplateVMID, install.ShellEscape(templateName), netdev, install.ShellEscape(cfg.ProxmoxStorage),
		cfg.TemplateVMID, install.ShellEscape(templateName), netdev,
	)
	if _, err := deps.PveSSH(cfg, createCmd); err != nil {
		return fmt.Errorf("qm create template vm: %w", err)
	}
	deps.Eventf("  - copying the image to the VM storage (can take a few minutes)")
	if _, err := deps.PveSSH(cfg, fmt.Sprintf(
		"qm importdisk %d %s %s --format %s",
		cfg.TemplateVMID, install.ShellEscape(imgFile), install.ShellEscape(cfg.ProxmoxStorage), install.ShellEscape(cfg.DiskFormat),
	)); err != nil {
		return fmt.Errorf("qm importdisk: %w", err)
	}
	diskPathOut, err := deps.PveSSH(cfg, fmt.Sprintf("qm config %d | awk '/^unused0:/{print $2}'", cfg.TemplateVMID))
	if err != nil {
		return fmt.Errorf("read imported disk path: %w", err)
	}
	diskPath := strings.TrimSpace(diskPathOut)
	if diskPath == "" {
		return fmt.Errorf("disk path not found after importdisk (unused0 empty)")
	}
	// ide2 is unsupported on q35 machines (no IDE controller); use scsi1 for
	// cloud-init which works on both q35 and i440fx with virtio-scsi-pci.
	setCmd := fmt.Sprintf(
		"qm set %d --scsihw virtio-scsi-pci --scsi0 %s --scsi1 %s:cloudinit --boot order=scsi0 --serial0 socket --vga serial0 --agent "+proxmox.Agent+" --ipconfig0 ip=dhcp",
		cfg.TemplateVMID, install.ShellEscape(diskPath), install.ShellEscape(cfg.ProxmoxStorage),
	)
	if _, err := deps.PveSSH(cfg, setCmd); err != nil {
		return fmt.Errorf("qm set template vm: %w", err)
	}
	// Disable cloud-init package upgrades on first boot (PVE 7.3+).
	// Speeds up VM startup significantly; falls back silently on older Proxmox.
	if _, err := deps.PveSSH(cfg, fmt.Sprintf("qm set %d --ciupgrade 0 2>/dev/null || true", cfg.TemplateVMID)); err == nil {
		deps.Eventf("  - cloud-init package upgrade disabled (ciupgrade=0)")
	}
	if _, err := deps.PveSSH(cfg, fmt.Sprintf("qm template %d", cfg.TemplateVMID)); err != nil {
		return fmt.Errorf("qm template: %w", err)
	}
	_, _ = deps.PveSSH(cfg, fmt.Sprintf("rm -f %s", install.ShellEscape(imgFile)))
	deps.Eventf("  - template VMID %d created (%s %s)", cfg.TemplateVMID, distro, codename)
	return nil
}

// ParseSSHPollOutput splits combined SSH output into log lines and a status token.
// Lines prefixed with "__STATUS__:" are treated as the status sentinel.
func ParseSSHPollOutput(combined string) (logLines []string, status string) {
	status = "running"
	for _, line := range install.SplitNonEmptyLines(combined) {
		if strings.HasPrefix(line, "__STATUS__:") {
			status = strings.TrimPrefix(line, "__STATUS__:")
		} else {
			logLines = append(logLines, line)
		}
	}
	return logLines, status
}

// CloudImageForCodename resolves a codename to a (distro, imageURL, ext) tuple.
func CloudImageForCodename(codename string) (distro, imageURL, ext string, err error) {
	c := strings.ToLower(strings.TrimSpace(codename))
	switch c {
	case "bookworm":
		return "debian", "https://cloud.debian.org/images/cloud/bookworm/latest/debian-12-genericcloud-amd64.qcow2", "qcow2", nil
	case "noble":
		return "ubuntu", "https://cloud-images.ubuntu.com/noble/current/noble-server-cloudimg-amd64.img", "img", nil
	case "jammy":
		return "ubuntu", "https://cloud-images.ubuntu.com/jammy/current/jammy-server-cloudimg-amd64.img", "img", nil
	default:
		if strings.HasPrefix(c, "ubuntu-") {
			cc := strings.TrimPrefix(c, "ubuntu-")
			return "ubuntu", fmt.Sprintf("https://cloud-images.ubuntu.com/%s/current/%s-server-cloudimg-amd64.img", cc, cc), "img", nil
		}
		return "", "", "", fmt.Errorf("unsupported UBUNTU_CODENAME '%s' (use jammy|noble|bookworm)", codename)
	}
}

// EncodeSSHKeys URL-encodes keys the way the Proxmox API stores the sshkeys option.
func EncodeSSHKeys(keys string) string {
	return strings.ReplaceAll(url.QueryEscape(keys), "+", "%20")
}

// SetVMSSHKeyOnNode injects pubKey into the VM's cloud-init keys. For a VM on
// another node of a Proxmox cluster (node != "" and not the host proxkube
// talks to) it goes through pvesh, which the cluster forwards to that node –
// qm only sees VMs of the local node.
func SetVMSSHKeyOnNode(pve PVERunner, localNode, node string, vmid int, pubKey string) error {
	if node == "" || node == localNode {
		return SetVMSSHKey(pve, vmid, pubKey)
	}
	key := strings.TrimSpace(pubKey)
	if key == "" {
		return fmt.Errorf("empty ssh public key")
	}
	cmd := fmt.Sprintf("pvesh set /nodes/%s/qemu/%d/config --sshkeys %s",
		install.ShellEscape(node), vmid, install.ShellEscape(EncodeSSHKeys(key+"\n")))
	if out, err := pve.Run(cmd); err != nil {
		return fmt.Errorf("set ssh key on vm %d (node %s) failed: %s: %w", vmid, node, strings.TrimSpace(out), err)
	}
	return nil
}

// SetVMSSHKey injects pubKey into the VM's cloud-init authorized-keys via the
// PVE host.
func SetVMSSHKey(pve PVERunner, vmid int, pubKey string) error {
	key := strings.TrimSpace(pubKey)
	if key == "" {
		return fmt.Errorf("empty ssh public key")
	}
	b64 := base64.StdEncoding.EncodeToString([]byte(key + "\n"))
	tmpFile := fmt.Sprintf("/tmp/pkgo-%d.pub", vmid)
	script := fmt.Sprintf(
		"set -euo pipefail; echo '%s' | base64 -d > %s; qm set %d --sshkeys %s; rm -f %s",
		b64, tmpFile, vmid, tmpFile, tmpFile,
	)
	cmd := "bash -lc " + install.ShellEscape(script)
	out, err := pve.Run(cmd)
	if err != nil {
		detail := strings.TrimSpace(out)
		if detail == "" {
			return fmt.Errorf("set ssh key on vm %d: %w", vmid, err)
		}
		lower := strings.ToLower(detail)
		if strings.Contains(lower, "cloud-init") || strings.Contains(lower, "ide2") || strings.Contains(lower, "not enabled") {
			return fmt.Errorf("set ssh key on vm %d failed: %s (hint: template/clone needs a cloud-init drive, e.g. ide2: <storage>:cloudinit)", vmid, detail)
		}
		return fmt.Errorf("set ssh key on vm %d failed: %s", vmid, detail)
	}
	return nil
}

// VerifyVMCloudInitAccess checks that the VM has a valid ciuser and sshkeys
// configured in its cloud-init config.
func VerifyVMCloudInitAccess(deps Deps, cfg core.Config, node string, vmid int, expectedUser string) error {
	var ciUser, sshkeysLine string
	if node == "" || node == cfg.ProxmoxNode {
		out, err := deps.PveSSH(cfg, fmt.Sprintf("qm config %d", vmid))
		if err != nil {
			return fmt.Errorf("qm config read failed: %w", err)
		}
		ciUser, sshkeysLine = parseQMCloudInit(out)
	} else {
		out, err := deps.PveSSH(cfg, fmt.Sprintf("pvesh get /nodes/%s/qemu/%d/config --output-format json", install.ShellEscape(node), vmid))
		if err != nil {
			return fmt.Errorf("pvesh config read failed (node %s): %w", node, err)
		}
		var conf map[string]any
		if start := strings.Index(out, "{"); start >= 0 && json.Unmarshal([]byte(out[start:]), &conf) == nil {
			ciUser, _ = conf["ciuser"].(string)
			sshkeysLine, _ = conf["sshkeys"].(string)
		}
	}
	if strings.TrimSpace(expectedUser) != "" && ciUser != expectedUser {
		return fmt.Errorf("ciuser mismatch (expected '%s', got '%s')", expectedUser, ciUser)
	}
	if strings.TrimSpace(sshkeysLine) == "" {
		return fmt.Errorf("missing sshkeys in qm config")
	}
	deps.Eventf("  - cloud-init access verified for VMID %d (ciuser=%s)", vmid, ciUser)
	return nil
}

func parseQMCloudInit(out string) (ciUser, sshkeys string) {
	for _, line := range install.SplitNonEmptyLines(out) {
		l := strings.TrimSpace(line)
		if strings.HasPrefix(l, "ciuser:") {
			ciUser = strings.TrimSpace(strings.TrimPrefix(l, "ciuser:"))
		}
		if strings.HasPrefix(l, "sshkeys:") {
			sshkeys = strings.TrimSpace(strings.TrimPrefix(l, "sshkeys:"))
		}
	}
	return ciUser, sshkeys
}

// installLibguestfsTools installs libguestfs-tools on the PVE host in the
// background and streams log output to the TUI until completion.
func installLibguestfsTools(deps Deps, cfg core.Config) error {
	deps.Eventf("  - virt-customize not found, installing libguestfs-tools...")
	lgLogFile := "/tmp/proxkube-libguestfs-install.log"
	launchCmd := fmt.Sprintf(
		"nohup bash -c 'DEBIAN_FRONTEND=noninteractive apt-get update -qq >>%s 2>&1 && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends libguestfs-tools >>%s 2>&1 && touch %s.done || touch %s.fail' >/dev/null 2>&1 &",
		lgLogFile, lgLogFile, lgLogFile, lgLogFile,
	)
	if _, err := deps.PveSSH(cfg, launchCmd); err != nil {
		return fmt.Errorf("launch libguestfs-tools install: %w", err)
	}
	deadline := time.Now().Add(15 * time.Minute)
	shownLines := 0
	pollInterval := 3 * time.Second
	for {
		time.Sleep(pollInterval)
		combined, _ := deps.PveSSH(cfg, fmt.Sprintf(
			`tail -n +%d %s 2>/dev/null; echo "__STATUS__:$(if [ -f %s.done ]; then echo done; elif [ -f %s.fail ]; then echo fail; else echo running; fi)"`,
			shownLines+1, lgLogFile, lgLogFile, lgLogFile,
		))
		logLines, status := ParseSSHPollOutput(combined)
		shownLines += len(logLines) // hundreds of apt lines, only of interest after a failure
		if status == "done" {
			deps.Eventf("  - ✓ libguestfs-tools installed")
			_, _ = deps.PveSSH(cfg, fmt.Sprintf("rm -f %s %s.done %s.fail", lgLogFile, lgLogFile, lgLogFile))
			return nil
		}
		if status == "fail" {
			tail, _ := deps.PveSSH(cfg, fmt.Sprintf("tail -n 20 %s 2>/dev/null", lgLogFile))
			for _, line := range install.SplitNonEmptyLines(tail) {
				deps.Eventf("  [libguestfs] %s", line)
			}
			_, _ = deps.PveSSH(cfg, fmt.Sprintf("rm -f %s %s.done %s.fail", lgLogFile, lgLogFile, lgLogFile))
			return fmt.Errorf("libguestfs-tools install failed (see [libguestfs] lines above)")
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timeout waiting for libguestfs-tools install (15m)")
		}
		if pollInterval < 8*time.Second {
			pollInterval += 2 * time.Second
		}
	}
}

// emitImgbuildHeartbeat prints a progress line when no log output has appeared
// for silentThreshold, and resets silentSince to now.
func emitImgbuildHeartbeat(deps Deps, buildStart time.Time, silentSince *time.Time, silentThreshold time.Duration) {
	if time.Since(*silentSince) >= silentThreshold {
		deps.Eventf("  [imgbuild] ... still running (%ds elapsed)", int(time.Since(buildStart).Seconds()))
		*silentSince = time.Now()
	}
}

// pollImageBuild streams build log lines from logFile on the PVE host until
// the build sentinel (__IMGBUILD_OK__ / __IMGBUILD_FAIL__) appears or the
// 45-minute deadline is exceeded.
func pollImageBuild(deps Deps, cfg core.Config, logFile string) error {
	deadline := time.Now().Add(45 * time.Minute)
	buildStart := time.Now()
	shownLines := 0
	pollInterval := 3 * time.Second
	silentSince := time.Now()
	for {
		time.Sleep(pollInterval)
		combined, _ := deps.PveSSH(cfg, fmt.Sprintf(
			`tail -n +%d %s 2>/dev/null; echo "__STATUS__:$(if grep -q __IMGBUILD_OK__ %s 2>/dev/null; then echo done; elif grep -q __IMGBUILD_FAIL__ %s 2>/dev/null; then echo fail; else echo running; fi)"`,
			shownLines+1, logFile, logFile, logFile,
		))
		logLines, status := ParseSSHPollOutput(combined)
		for _, line := range logLines {
			deps.Eventf("  [imgbuild] %s", line)
			silentSince = time.Now()
		}
		if len(logLines) == 0 {
			emitImgbuildHeartbeat(deps, buildStart, &silentSince, 30*time.Second)
		}
		shownLines += len(logLines)
		if status == "done" {
			deps.Eventf("  - image built successfully")
			_, _ = deps.PveSSH(cfg, "rm -f /tmp/proxkube-imgbuild.sh "+logFile)
			return nil
		}
		if status == "fail" {
			tail, _ := deps.PveSSH(cfg, fmt.Sprintf("tail -n 30 %s 2>/dev/null", logFile))
			for _, line := range install.SplitNonEmptyLines(tail) {
				deps.Eventf("  [imgbuild] %s", line)
			}
			_, _ = deps.PveSSH(cfg, "rm -f /tmp/proxkube-imgbuild.sh "+logFile)
			return fmt.Errorf("virt-customize failed (see [imgbuild] lines above)")
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timeout waiting for image build (45m)")
		}
		if pollInterval < 10*time.Second {
			pollInterval += 2 * time.Second
		}
	}
}

// slimCloudImage uses virt-customize on the PVE host to fully prepare the
// cloud image before Proxmox import. Every package needed at runtime is
// installed here — no apt-get runs on any VM after cloning.
//
// What gets baked in:
//   - K8s packages (kubelet, kubeadm, kubectl) from pkgs.k8s.io
//   - containerd.io from download.docker.com, pre-configured with SystemdCgroup
//   - conntrack, socat, nfs-common, ca-certificates, curl, gpg
//   - haproxy, keepalived (LB), qemu-guest-agent
//   - All services disabled — enabled per-role at runtime
//   - Unwanted packages (snapd, apport, ufw, …) purged
//   - cloud-init state + machine-id reset for per-clone identity
//
// libguestfs-tools is auto-installed on the PVE host if missing.
// Build output is streamed to the TUI in real time.
// Failure is non-fatal — caller logs a warning and continues.
func slimCloudImage(deps Deps, cfg core.Config, imgFile, codename, k8sVersion string) error {
	deps.Eventf("  - checking virt-customize on PVE host")
	if _, err := deps.PveSSH(cfg, "which virt-customize >/dev/null 2>&1"); err != nil {
		if err := installLibguestfsTools(deps, cfg); err != nil {
			return err
		}
	} else {
		deps.Eventf("  - ✓ virt-customize available")
	}

	// Purging packages inside virt-customize is unreliable: many Ubuntu packages
	// (snapd, open-vm-tools, ...) have prerm/postrm scripts that call systemctl,
	// which fails in the virt-customize environment (no running systemd). Even
	// with || true the failing scripts leave dpkg in a broken state that causes
	// virt-customize to exit non-zero. The disk savings (~100MB) are not worth
	// the instability, so we skip the purge step entirely.
	//
	// Instead, we disable and mask the relevant services after install so they
	// don't consume resources at runtime.

	// All packages needed across LB, CP and Worker roles.
	// Services are disabled after install; each role enables what it needs.
	installPkgs := "kubelet kubeadm kubectl containerd.io conntrack socat " +
		"nfs-common haproxy keepalived qemu-guest-agent ca-certificates curl gpg"

	// pkgs.k8s.io repo URLs use major.minor only (e.g. v1.35), not the full
	// patch version (e.g. v1.35.4). The packages themselves carry the full version.
	k8sMinor := k8sVersion
	if parts := strings.SplitN(k8sVersion, ".", 3); len(parts) >= 2 {
		k8sMinor = parts[0] + "." + parts[1]
	}
	k8sMinorPrev := k8sMinor
	if parts := strings.SplitN(k8sMinor, ".", 2); len(parts) == 2 {
		if m, err := strconv.Atoi(parts[1]); err == nil && m > 0 {
			k8sMinorPrev = parts[0] + "." + strconv.Itoa(m-1)
		}
	}

	// Single virt-customize invocation: mounts the image once, runs all commands
	// in sequence, unmounts once. Multiple invocations caused silent failures
	// (virt-customize returning non-zero with no error message) when re-examining
	// the image after a previous invocation modified it.
	//
	// Progress is shown via 'true # [N/N] ...' markers: virt-customize logs
	// "Running: true # [N/N] ..." for each, which the TUI streams as [imgbuild] lines.
	img := install.ShellEscape(imgFile)
	buildScript := fmt.Sprintf(`#!/bin/bash
set -euo pipefail
echo "Image build started."
virt-customize --quiet -a %s \
  --run-command 'true # [1/5] Configure apt + add K8s/Docker repos' \
  --run-command 'mkdir -p /etc/apt/apt.conf.d /etc/apt/keyrings' \
  --run-command 'printf "Acquire::Languages \"none\";\nAPT::Install-Recommends \"false\";\nAPT::Install-Suggests \"false\";\nAcquire::http::Pipeline-Depth \"10\";\nAcquire::IndexTargets::deb::DEP-11::DefaultEnabled \"false\";\nAcquire::IndexTargets::deb::DEP-11-icons-small::DefaultEnabled \"false\";\nAcquire::IndexTargets::deb::DEP-11-icons::DefaultEnabled \"false\";\nAcquire::IndexTargets::deb::Contents-deb::DefaultEnabled \"false\";\n" > /etc/apt/apt.conf.d/99proxkube' \
  --run-command 'if [ -f /etc/apt/sources.list.d/ubuntu.sources ]; then sed -i "s/^Components:.*/Components: main universe/" /etc/apt/sources.list.d/ubuntu.sources; elif [ -f /etc/apt/sources.list ]; then sed -i "s/ multiverse| restricted//g" /etc/apt/sources.list; fi' \
  --run-command 'curl -fsSL https://pkgs.k8s.io/core:/stable:/v%s/deb/Release.key | gpg --batch --dearmor -o /etc/apt/keyrings/kubernetes-apt-keyring.gpg' \
  --run-command 'echo "deb [signed-by=/etc/apt/keyrings/kubernetes-apt-keyring.gpg] https://pkgs.k8s.io/core:/stable:/v%s/deb/ /" > /etc/apt/sources.list.d/kubernetes.list' \
  --run-command 'curl -fsSL https://pkgs.k8s.io/core:/stable:/v%s/deb/Release.key | gpg --batch --dearmor -o /etc/apt/keyrings/kubernetes-apt-keyring-prev.gpg' \
  --run-command 'echo "deb [signed-by=/etc/apt/keyrings/kubernetes-apt-keyring-prev.gpg] https://pkgs.k8s.io/core:/stable:/v%s/deb/ /" > /etc/apt/sources.list.d/kubernetes-prev.list' \
  --run-command 'curl -fsSL https://download.docker.com/linux/ubuntu/gpg | gpg --batch --yes --dearmor -o /etc/apt/keyrings/docker.gpg' \
  --run-command 'chmod a+r /etc/apt/keyrings/docker.gpg' \
  --run-command 'echo "deb [arch=amd64 signed-by=/etc/apt/keyrings/docker.gpg] https://download.docker.com/linux/ubuntu %s stable" > /etc/apt/sources.list.d/docker.list' \
  --run-command 'true # [2/4] Install Kubernetes + containerd (~3-5 min)' \
  --run-command 'apt-get -o Acquire::Retries=3 update' \
  --run-command 'DEBIAN_FRONTEND=noninteractive apt-get -o Acquire::Retries=3 install -y --no-install-recommends %s' \
  --run-command 'apt-mark hold kubelet kubeadm kubectl >/dev/null 2>&1' \
  --run-command 'true # [3/4] Configure containerd + kernel modules' \
  --run-command 'mkdir -p /etc/containerd' \
  --run-command 'containerd config default > /etc/containerd/config.toml' \
  --run-command 'sed -i "s/SystemdCgroup = false/SystemdCgroup = true/" /etc/containerd/config.toml' \
  --run-command 'printf "overlay\nbr_netfilter\n" > /etc/modules-load.d/k8s.conf' \
  --run-command 'printf "net.bridge.bridge-nf-call-iptables=1\nnet.bridge.bridge-nf-call-ip6tables=1\nnet.ipv4.ip_forward=1\nfs.inotify.max_user_instances=8192\nfs.inotify.max_user_watches=524288\n" > /etc/sysctl.d/k8s.conf' \
  --run-command 'true # [4/4] Disable services + cleanup' \
  --run-command 'systemctl mask rpcbind rpcbind.socket >/dev/null 2>&1 || true' \
  --run-command 'systemctl disable kubelet containerd haproxy keepalived qemu-guest-agent >/dev/null 2>&1 || true' \
  --run-command 'apt-get clean >/dev/null 2>&1' \
  --run-command 'rm -rf /var/lib/apt/lists/* /var/log/apt /var/log/dpkg.log /var/log/ubuntu-advantage* /tmp/* /var/tmp/*' \
  --run-command 'cloud-init clean --logs >/dev/null 2>&1 || true' \
  --run-command 'truncate -s 0 /etc/machine-id'
echo "Image build complete."
`,
		img,
		k8sMinor, k8sMinor, // K8s current version repo: key URL + list URL
		k8sMinorPrev, k8sMinorPrev, // K8s prev version repo: fallback for cri-tools/kubernetes-cni
		codename, // Docker repo codename
		installPkgs,
	)

	// Write via base64 to avoid any heredoc/quoting issues with special chars.
	logFile := "/tmp/proxkube-imgbuild.log"
	deps.Eventf("  - writing build script to PVE host")
	scriptB64 := base64.StdEncoding.EncodeToString([]byte(buildScript))
	writeCmd := fmt.Sprintf("printf '%%s' '%s' | base64 -d > /tmp/proxkube-imgbuild.sh && chmod +x /tmp/proxkube-imgbuild.sh", scriptB64)
	if _, err := deps.PveSSH(cfg, writeCmd); err != nil {
		return fmt.Errorf("write build script to PVE: %w", err)
	}

	// Truncate the log file before launching so that a stale __IMGBUILD_OK__ or
	// __IMGBUILD_FAIL__ sentinel from a previous run does not cause the polling
	// loop to immediately declare success/failure for the new build.
	if _, err := deps.PveSSH(cfg, fmt.Sprintf("truncate -s 0 %s 2>/dev/null; true", logFile)); err != nil {
		deps.Eventf("  - WARN: could not clear build log: %v", err)
	}

	// Use 'nohup bash -c "..." >/dev/null 2>&1 &' so that all SSH file
	// descriptors are closed immediately and pveSSH returns without blocking.
	// The actual output goes to logFile via redirection inside the subshell.
	deps.Eventf("  - launching image build in background")
	launchScript := fmt.Sprintf(
		"nohup bash -c 'bash /tmp/proxkube-imgbuild.sh >>%s 2>&1 && echo __IMGBUILD_OK__ >>%s || echo __IMGBUILD_FAIL__ >>%s' >/dev/null 2>&1 &",
		logFile, logFile, logFile,
	)
	if _, err := deps.PveSSH(cfg, launchScript); err != nil {
		return fmt.Errorf("launch image build on PVE: %w", err)
	}

	deps.Eventf("  - building image (installing all K8s packages via virt-customize)...")
	deps.Eventf("  - this runs once — cloned VMs need no apt-get at runtime")

	return pollImageBuild(deps, cfg, logFile)
}
