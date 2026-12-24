// Package upgrade manages Kubernetes version upgrades and OS rolling upgrades
// for proxkube-managed clusters.
package upgrade

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/MarcelSchindel/proxkube/internal/cluster"
	"github.com/MarcelSchindel/proxkube/internal/core"
	k8shelpers "github.com/MarcelSchindel/proxkube/internal/k8s"
	kctl "github.com/MarcelSchindel/proxkube/internal/kubectl"
	certpkg "github.com/MarcelSchindel/proxkube/internal/lifecycle/cert"
	"github.com/MarcelSchindel/proxkube/internal/proxmox"
	sshpkg "github.com/MarcelSchindel/proxkube/internal/ssh"
)

// NodeInfo describes one cluster node for upgrade purposes.
type NodeInfo struct {
	Name    string
	IP      string
	Role    string // "control-plane" | "worker" | "master"
	Version string
	VMID    int
}

// Data holds upgrade state for the whole cluster.
type Data struct {
	CurrentVersion string
	LatestVersion  string
	Nodes          []NodeInfo
}

// GatherData queries the k8s API for current node versions and fetches the
// latest stable Kubernetes release from upstream.
func GatherData(cfg core.Config) (Data, error) {
	cs, err := core.NewK8sClient(cfg)
	if err != nil {
		return Data{}, fmt.Errorf("k8s client: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	nodeList, err := cs.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return Data{}, fmt.Errorf("list nodes: %w", err)
	}

	var data Data
	for _, n := range nodeList.Items {
		data.CurrentVersion = n.Status.NodeInfo.KubeletVersion
		data.Nodes = append(data.Nodes, NodeInfo{
			Name:    n.Name,
			IP:      k8shelpers.NodeInternalIP(n),
			Role:    k8shelpers.NodeRole(n),
			Version: n.Status.NodeInfo.KubeletVersion,
		})
	}
	data.LatestVersion = FetchLatestK8sVersion()
	return data, nil
}

// FetchLatestK8sVersion fetches the latest stable Kubernetes version string
// from the upstream distribution endpoint.
func FetchLatestK8sVersion() string {
	hc := &http.Client{Timeout: 5 * time.Second}
	resp, err := hc.Get("https://dl.k8s.io/release/stable.txt")
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// RunUpgradePipeline executes kubeadm upgrade on each node in sequence:
// first CP with `apply`, remaining CPs with `node`, then workers.
func RunUpgradePipeline(cfg core.Config, targetVersion string, onLine func(string)) error {
	data, err := GatherData(cfg)
	if err != nil {
		return err
	}

	onLine(fmt.Sprintf("Current version : %s", data.CurrentVersion))
	onLine(fmt.Sprintf("Target version  : %s", targetVersion))
	onLine("")

	var cps, workers []NodeInfo
	for _, n := range data.Nodes {
		if n.Role == "control-plane" || n.Role == "master" {
			cps = append(cps, n)
		} else {
			workers = append(workers, n)
		}
	}

	if len(cps) > 0 {
		if err := upgradeControlPlaneFirst(cfg, cps[0], targetVersion, onLine); err != nil {
			return fmt.Errorf("upgrade %s: %w", cps[0].Name, err)
		}
		for _, cp := range cps[1:] {
			if err := upgradeNode(cfg, cp, onLine); err != nil {
				return fmt.Errorf("upgrade %s: %w", cp.Name, err)
			}
		}
	}
	for _, w := range workers {
		if err := upgradeNode(cfg, w, onLine); err != nil {
			return fmt.Errorf("upgrade %s: %w", w.Name, err)
		}
	}

	onLine("")
	onLine("✓ Cluster upgrade complete — run 'proxkube status' to verify.")
	return nil
}

func upgradeControlPlaneFirst(cfg core.Config, node NodeInfo, version string, onLine func(string)) error {
	cp1 := core.IncrementIPv4(cfg.CPIPStart, 0)
	ip := node.IP
	if ip == "" {
		ip = cp1
	}

	onLine(fmt.Sprintf("── %s (control-plane, primary) ──", node.Name))

	onLine(fmt.Sprintf("  → Draining %s…", node.Name))
	if _, err := kctl.Run(cfg, "drain", node.Name, "--ignore-daemonsets", "--delete-emptydir-data", "--force"); err != nil {
		return fmt.Errorf("drain: %w", err)
	}
	onLine("  ✓ Drained")

	ver := strings.TrimPrefix(version, "v")
	installCmd := fmt.Sprintf(
		`sudo apt-get update -qq && sudo apt-get install -y --allow-change-held-packages kubeadm=%s-* && sudo kubeadm upgrade apply %s --yes`,
		ver, version,
	)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	if err := sshpkg.VMStream(ctx, cfg, ip, installCmd, func(l string) { onLine("  " + l) }); err != nil {
		return fmt.Errorf("kubeadm upgrade apply: %w", err)
	}

	if err := upgradeKubelet(cfg, ip, ver, onLine); err != nil {
		return err
	}

	onLine(fmt.Sprintf("  → Uncordoning %s…", node.Name))
	if _, err := kctl.Run(cfg, "uncordon", node.Name); err != nil {
		return fmt.Errorf("uncordon: %w", err)
	}
	onLine("  ✓ Uncordoned")
	onLine("")
	return nil
}

func upgradeNode(cfg core.Config, node NodeInfo, onLine func(string)) error {
	onLine(fmt.Sprintf("── %s (%s) ──", node.Name, node.Role))

	onLine(fmt.Sprintf("  → Draining %s…", node.Name))
	if _, err := kctl.Run(cfg, "drain", node.Name, "--ignore-daemonsets", "--delete-emptydir-data", "--force"); err != nil {
		return fmt.Errorf("drain: %w", err)
	}
	onLine("  ✓ Drained")

	ver := strings.TrimPrefix(node.Version, "v")
	nodeCmd := fmt.Sprintf(
		`sudo apt-get update -qq && sudo apt-get install -y --allow-change-held-packages kubeadm=%s-* && sudo kubeadm upgrade node`,
		ver,
	)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	if err := sshpkg.VMStream(ctx, cfg, node.IP, nodeCmd, func(l string) { onLine("  " + l) }); err != nil {
		return fmt.Errorf("kubeadm upgrade node: %w", err)
	}

	if err := upgradeKubelet(cfg, node.IP, ver, onLine); err != nil {
		return err
	}

	onLine(fmt.Sprintf("  → Uncordoning %s…", node.Name))
	if _, err := kctl.Run(cfg, "uncordon", node.Name); err != nil {
		return fmt.Errorf("uncordon: %w", err)
	}
	onLine("  ✓ Uncordoned")
	onLine("")
	return nil
}

func upgradeKubelet(cfg core.Config, ip, ver string, onLine func(string)) error {
	onLine("  → Upgrading kubelet + kubectl…")
	cmd := fmt.Sprintf(
		`sudo apt-get install -y --allow-change-held-packages kubelet=%s-* kubectl=%s-* && sudo systemctl daemon-reload && sudo systemctl restart kubelet`,
		ver, ver,
	)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if err := sshpkg.VMStream(ctx, cfg, ip, cmd, func(l string) { onLine("  " + l) }); err != nil {
		return fmt.Errorf("kubelet upgrade: %w", err)
	}
	time.Sleep(5 * time.Second)
	onLine("  ✓ Kubelet upgraded")
	return nil
}

// GatherOSUpgradeNodes lists all cluster nodes with their roles and Proxmox VMIDs.
func GatherOSUpgradeNodes(cfg core.Config) ([]NodeInfo, error) {
	cs, err := core.NewK8sClient(cfg)
	if err != nil {
		return nil, fmt.Errorf("k8s client: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	nodeList, err := cs.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list nodes: %w", err)
	}

	cpPrefix := cluster.VMPrefixCP(cfg.ClusterName)
	workerPrefix := cluster.VMPrefixWorker(cfg.ClusterName)

	var nodes []NodeInfo
	for _, n := range nodeList.Items {
		nodes = append(nodes, NodeInfo{
			Name: n.Name,
			IP:   k8shelpers.NodeInternalIP(n),
			Role: k8shelpers.NodeRole(n),
			VMID: nodeVMID(n.Name, cpPrefix, workerPrefix, cfg),
		})
	}

	sort.Slice(nodes, func(i, j int) bool {
		if nodes[i].Role != nodes[j].Role {
			return nodes[i].Role == "control-plane"
		}
		return nodes[i].Name < nodes[j].Name
	})
	return nodes, nil
}

// RollingOSUpgrade upgrades all cluster nodes one at a time via apt dist-upgrade + reboot.
// For each node: drain/cordon → optional VM snapshot → apt upgrade → reboot → wait → uncordon.
func RollingOSUpgrade(cfg core.Config, snapBefore bool, onLine func(string)) error {
	nodes, err := GatherOSUpgradeNodes(cfg)
	if err != nil {
		return fmt.Errorf("gather nodes: %w", err)
	}

	var pc proxmox.Client
	if snapBefore {
		var pcErr error
		pc, pcErr = proxmox.New(cfg)
		if pcErr != nil {
			onLine("⚠ Proxmox client unavailable — snapshots will be skipped: " + pcErr.Error())
			pc = nil
		}
	}

	globalCtx, globalCancel := context.WithTimeout(context.Background(), 4*time.Hour)
	defer globalCancel()

	for _, node := range nodes {
		onLine(fmt.Sprintf("══ %s (%s) ══", node.Name, node.Role))

		drainOrCordonNode(cfg, node, onLine)

		if snapBefore && pc != nil && node.VMID > 0 {
			snapName := safeSnapName("pre-os-upg")
			onLine(fmt.Sprintf("  → Snapshotting VM %d as %q…", node.VMID, snapName))
			snapCtx, snapCancel := context.WithTimeout(globalCtx, 10*time.Minute)
			if snapErr := pc.CreateVMSnapshot(snapCtx, cfg.ProxmoxNode, node.VMID, snapName, "pre-os-upgrade"); snapErr != nil {
				onLine(fmt.Sprintf("  ⚠ snapshot failed: %v (continuing)", snapErr))
			} else {
				onLine(fmt.Sprintf("  ✓ Snapshot %q created", snapName))
			}
			snapCancel()
		}

		if node.IP == "" {
			onLine(fmt.Sprintf("  ⚠ no IP found for %s — skipping apt upgrade", node.Name))
		} else if err := aptUpgradeAndReboot(globalCtx, cfg, node, onLine); err != nil {
			return err
		}

		onLine(fmt.Sprintf("  → Uncordoning %s…", node.Name))
		if _, err := kctl.Run(cfg, "uncordon", node.Name); err != nil {
			onLine(fmt.Sprintf("  ⚠ uncordon: %v", err))
		} else {
			onLine("  ✓ Uncordoned")
		}
		onLine("")
	}

	onLine(fmt.Sprintf("✓ Rolling OS upgrade complete — %d node(s) upgraded.", len(nodes)))
	return nil
}

func drainOrCordonNode(cfg core.Config, node NodeInfo, onLine func(string)) {
	if node.Role == "worker" {
		onLine(fmt.Sprintf("  → Draining %s…", node.Name))
		if _, err := kctl.Run(cfg, "drain", node.Name,
			"--ignore-daemonsets", "--delete-emptydir-data", "--force"); err != nil {
			onLine(fmt.Sprintf("  ⚠ drain warning: %v (continuing)", err))
		} else {
			onLine("  ✓ Drained")
		}
	} else {
		onLine(fmt.Sprintf("  → Cordoning %s…", node.Name))
		if _, err := kctl.Run(cfg, "cordon", node.Name); err != nil {
			onLine(fmt.Sprintf("  ⚠ cordon warning: %v (continuing)", err))
		} else {
			onLine("  ✓ Cordoned")
		}
	}
}

func aptUpgradeAndReboot(ctx context.Context, cfg core.Config, node NodeInfo, onLine func(string)) error {
	onLine("  → Running apt dist-upgrade…")
	upgradeCmd := "sudo DEBIAN_FRONTEND=noninteractive apt-get update -qq 2>&1 && " +
		"sudo DEBIAN_FRONTEND=noninteractive apt-get dist-upgrade -y 2>&1 && " +
		"sudo DEBIAN_FRONTEND=noninteractive apt-get autoremove -y 2>&1"
	upgCtx, upgCancel := context.WithTimeout(ctx, 30*time.Minute)
	if err := sshpkg.VMStream(upgCtx, cfg, node.IP, upgradeCmd, func(l string) { onLine("    " + l) }); err != nil {
		upgCancel()
		return fmt.Errorf("%s: apt upgrade: %w", node.Name, err)
	}
	upgCancel()
	onLine("  ✓ Packages upgraded")

	onLine("  → Rebooting…")
	_, _ = sshpkg.VM(cfg, node.IP, "sudo shutdown -r now 2>/dev/null || sudo reboot 2>/dev/null || true")
	time.Sleep(15 * time.Second)

	onLine(fmt.Sprintf("  → Waiting for SSH on %s (%s)…", node.Name, node.IP))
	if err := core.WaitForTCP(ctx, node.IP, 22, 8*time.Minute, 5*time.Second); err != nil {
		return fmt.Errorf("%s: SSH did not recover after reboot: %w", node.Name, err)
	}
	onLine(fmt.Sprintf("  ✓ %s SSH reachable", node.Name))

	if node.Role == "control-plane" || node.Role == "master" {
		onLine("  → Waiting for API server /healthz…")
		if err := certpkg.WaitAPIServerHealthy(cfg, 120*time.Second); err != nil {
			return fmt.Errorf("%s: API server did not recover: %w", node.Name, err)
		}
		onLine("  ✓ API server healthy")
	}
	return nil
}

func nodeVMID(name, cpPrefix, workerPrefix string, cfg core.Config) int {
	if strings.HasPrefix(name, cpPrefix) {
		var idx int
		if _, e := fmt.Sscanf(strings.TrimPrefix(name, cpPrefix), "%d", &idx); e == nil && idx >= 1 {
			return cfg.CPVMIDStart + idx - 1
		}
	} else if strings.HasPrefix(name, workerPrefix) {
		var idx int
		if _, e := fmt.Sscanf(strings.TrimPrefix(name, workerPrefix), "%d", &idx); e == nil && idx >= 1 {
			return cfg.WorkerVMIDStart + idx - 1
		}
	}
	return 0
}

// safeSnapName builds a Proxmox-safe snapshot name (max 40 chars).
func safeSnapName(prefix string) string {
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
