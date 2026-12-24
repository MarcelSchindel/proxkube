// Package scale implements the worker-node scale-out, scale-in, and replace
// operations for a proxkube-managed Kubernetes cluster. All Proxmox API calls,
// SSH interactions, and external side-effects are injected through the Deps
// struct so that the business logic is fully testable without a real cluster.
package scale

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/MarcelSchindel/proxkube/internal/core"
	installpkg "github.com/MarcelSchindel/proxkube/internal/install"
	"github.com/MarcelSchindel/proxkube/internal/proxmox"
	sshpkg "github.com/MarcelSchindel/proxkube/internal/ssh"
)

// ── data types ────────────────────────────────────────────────────────────────

// WorkerNodeInfo describes a single worker node as seen by both Proxmox and
// Kubernetes.
type WorkerNodeInfo struct {
	Name   string
	VMID   int
	IP     string
	Status string // k8s Ready/NotReady/Unknown
	Node   string // Proxmox node of the VM ("" = look it up)
}

// ScaleData holds the discovered state of the worker fleet.
type ScaleData struct {
	Workers []WorkerNodeInfo
	MaxIdx  int // highest existing worker index (0-based)
}

// ScaleWorkerPlan describes a single worker VM to be provisioned during
// scale-out.
type ScaleWorkerPlan struct {
	Idx  int
	VMID int
	Name string
	IP   string
	Node string // Proxmox node (WORKER_PVE_NODES / PROXMOX_NODES placement)
}

// ── deps ──────────────────────────────────────────────────────────────────────

// Deps bundles all injectable dependencies used by scale operations.
// Every field must be non-nil before calling any exported function.
type Deps struct {
	PC          proxmox.Client
	SSH         sshpkg.VMRunner
	PVE         sshpkg.PVERunner
	WaitSSH     func(ctx context.Context, ip string) error // waits until port 22 is reachable
	Kubectl     func(args ...string) (string, error)       // runs kubectl against the cluster
	K8sVersion  func() (string, error)                     // fetches latest stable k8s version
	ApproveCSRs func() (int, []string)                     // approves pending kubelet CSRs
	CSRSleep    func()                                     // sleep between CSR approval retries
}

// ── data gathering ────────────────────────────────────────────────────────────

// GatherScaleData queries Kubernetes for live node state and merges it with the
// worker range declared in cfg to produce a consistent view of the fleet.
func GatherScaleData(cfg core.Config) (ScaleData, error) {
	cs, err := core.NewK8sClient(cfg)
	if err != nil {
		return ScaleData{}, fmt.Errorf("k8s client: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	nodeList, err := cs.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return ScaleData{}, fmt.Errorf("list nodes: %w", err)
	}

	prefix := workerPrefix(cfg.ClusterName)
	k8sStatus, discovered := parseK8sWorkerNodes(nodeList.Items, prefix)

	// union of cfg-declared workers and live-discovered workers
	idxSet := map[int]bool{}
	for i := 1; i <= cfg.WorkerCount; i++ {
		idxSet[i] = true
	}
	for idx := range discovered {
		idxSet[idx] = true
	}
	indexes := make([]int, 0, len(idxSet))
	for idx := range idxSet {
		indexes = append(indexes, idx)
	}
	sort.Ints(indexes)

	var workers []WorkerNodeInfo
	maxIdx := -1
	for _, idx := range indexes {
		name := workerName(cfg.ClusterName, idx)
		k8s := k8sStatus[name]
		if k8s == "" {
			k8s = "Unknown"
		}
		workers = append(workers, WorkerNodeInfo{
			Name:   name,
			VMID:   cfg.WorkerVMIDStart + idx - 1,
			IP:     core.IncrementIPv4(cfg.WorkerIPStart, idx-1),
			Status: k8s,
		})
		if idx-1 > maxIdx {
			maxIdx = idx - 1
		}
	}
	return ScaleData{Workers: workers, MaxIdx: maxIdx}, nil
}

// parseK8sWorkerNodes extracts worker node status and discovered indexes from a
// node list.
func parseK8sWorkerNodes(items []corev1.Node, prefix string) (map[string]string, map[int]bool) {
	k8sStatus := map[string]string{}
	discovered := map[int]bool{}
	for _, n := range items {
		if !isWorkerNode(n) {
			continue
		}
		k8sStatus[n.Name] = nodeReadyStr(n)
		if strings.HasPrefix(n.Name, prefix) {
			if idx, e := strconv.Atoi(strings.TrimPrefix(n.Name, prefix)); e == nil && idx >= 1 {
				discovered[idx] = true
			}
		}
	}
	return k8sStatus, discovered
}

func isWorkerNode(n corev1.Node) bool {
	for k := range n.Labels {
		if strings.Contains(k, "control-plane") || strings.Contains(k, "master") {
			return false
		}
	}
	return true
}

func nodeReadyStr(n corev1.Node) string {
	for _, c := range n.Status.Conditions {
		if string(c.Type) == "Ready" && string(c.Status) == "True" {
			return "Ready"
		}
	}
	return "NotReady"
}

// ── scale-out ─────────────────────────────────────────────────────────────────

// ScaleOutWithDeps provisions count new worker VMs and joins them to the
// cluster using the provided dependencies.
func ScaleOutWithDeps(cfg core.Config, deps Deps, count int, onLine func(string)) error {
	cfg.WorkerGateway = resolveWorkerGateway(cfg)
	startIdx := findMaxWorkerIdx(cfg)
	onLine(fmt.Sprintf("Adding %d worker(s) starting at index %d", count, startIdx+1))

	sshKey, err := loadSSHKey(cfg.TemplateSSHKeyFile)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Minute)
	defer cancel()

	workers := make([]ScaleWorkerPlan, count)
	for i := range count {
		idx := startIdx + i
		workers[i] = ScaleWorkerPlan{
			Idx:  idx,
			VMID: cfg.WorkerVMIDStart + idx,
			Name: workerName(cfg.ClusterName, idx+1),
			IP:   core.IncrementIPv4(cfg.WorkerIPStart, idx),
			Node: installpkg.WorkerNode(cfg, idx),
		}
	}

	if err := ScaleCreateVMs(ctx, cfg, deps.PC, deps.PVE, workers, sshKey, onLine); err != nil {
		return err
	}
	if err := ScaleStartVMs(ctx, cfg, deps.PC, workers, onLine); err != nil {
		return err
	}
	if err := scalePrepareNodes(ctx, cfg, deps, workers, onLine); err != nil {
		return err
	}
	if err := scaleJoinCluster(ctx, cfg, deps, count, workers, onLine); err != nil {
		return err
	}

	onLine("")
	onLine(fmt.Sprintf("✓ Successfully added %d worker(s)", count))
	onLine("  Run 'proxkube status' to verify nodes are Ready.")
	return nil
}

func resolveWorkerGateway(cfg core.Config) string {
	if cfg.WorkerGateway != "" {
		return cfg.WorkerGateway
	}
	if gw := strings.TrimSpace(cfg.EnvString("HETZNER_VM_GW")); gw != "" {
		return gw
	}
	if cfg.WorkerIPStart != "" {
		parts := strings.Split(cfg.WorkerIPStart, ".")
		if len(parts) == 4 {
			return strings.Join(parts[:3], ".") + ".1"
		}
	}
	return ""
}

func findMaxWorkerIdx(cfg core.Config) int {
	startIdx := cfg.WorkerCount
	cs, csErr := core.NewK8sClient(cfg)
	if csErr != nil {
		return startIdx
	}
	listCtx, listCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer listCancel()
	nodeList, listErr := cs.CoreV1().Nodes().List(listCtx, metav1.ListOptions{})
	if listErr != nil {
		return startIdx
	}
	prefix := workerPrefix(cfg.ClusterName)
	for _, n := range nodeList.Items {
		if strings.HasPrefix(n.Name, prefix) {
			if idx, e := strconv.Atoi(strings.TrimPrefix(n.Name, prefix)); e == nil && idx > startIdx {
				startIdx = idx
			}
		}
	}
	return startIdx
}

// ScaleCreateVMs clones, configures and resizes all new worker VMs in parallel.
func ScaleCreateVMs(ctx context.Context, cfg core.Config, pc proxmox.Client, pve sshpkg.PVERunner, workers []ScaleWorkerPlan, sshKey string, onLine func(string)) error {
	type result struct {
		name string
		err  error
	}
	results := make(chan result, len(workers))
	var resizeMu sync.Mutex

	for _, w := range workers {
		w := w
		go func() {
			results <- result{w.Name, scaleProvisionOneVM(ctx, cfg, pc, pve, w, sshKey, &resizeMu, onLine)}
		}()
	}

	var firstErr error
	for range workers {
		if r := <-results; r.err != nil && firstErr == nil {
			firstErr = fmt.Errorf("%s: %w", r.name, r.err)
		}
	}
	return firstErr
}

func scaleProvisionOneVM(ctx context.Context, cfg core.Config, pc proxmox.Client, pve sshpkg.PVERunner, w ScaleWorkerPlan, sshKey string, resizeMu *sync.Mutex, onLine func(string)) error {
	if w.Node == "" {
		w.Node = cfg.ProxmoxNode
	}
	checkCtx, checkCancel := context.WithTimeout(ctx, 10*time.Second)
	_, existErr := pc.GetVMCurrentStatus(checkCtx, w.Node, w.VMID)
	checkCancel()
	if existErr != nil {
		onLine(fmt.Sprintf("  → Cloning %s (VMID %d) on %s…", w.Name, w.VMID, w.Node))
		if err := installpkg.CloneToNode(ctx, installpkg.LineReporter(onLine), pc, cfg, w.VMID, w.Name, w.Node); err != nil {
			return err
		}
	} else {
		onLine(fmt.Sprintf("  ⚠ %s (VMID %d) already exists — reusing", w.Name, w.VMID))
	}

	ipConfig := fmt.Sprintf("ip=%s/%s", w.IP, cfg.WorkerNetmask)
	if cfg.WorkerGateway != "" {
		ipConfig += ",gw=" + cfg.WorkerGateway
	}
	params := buildCloudInitParams(cfg.WorkerCores, cfg.WorkerMemory, cfg.VMCPUType, ipConfig, cfg.TemplateUser, cfg.WorkerDNS)
	if err := retryLock(ctx, 12, onLine, func(rctx context.Context) error {
		sctx, sc := context.WithTimeout(rctx, 45*time.Second)
		defer sc()
		return pc.SetVMConfig(sctx, w.Node, w.VMID, params)
	}); err != nil {
		return fmt.Errorf("set config: %w", err)
	}

	if sshKey != "" {
		if err := setSSHKeyOn(pve, cfg, w.Node, w.VMID, sshKey); err != nil {
			return fmt.Errorf("set ssh key: %w", err)
		}
	}

	if cfg.WorkerDisk != "" {
		resizeMu.Lock()
		resizeErr := retryLock(ctx, 12, onLine, func(rctx context.Context) error {
			sctx, sc := context.WithTimeout(rctx, 5*time.Minute)
			defer sc()
			return pc.ResizeVM(sctx, w.Node, w.VMID, "scsi0", cfg.WorkerDisk)
		})
		resizeMu.Unlock()
		if resizeErr != nil {
			return fmt.Errorf("resize: %w", resizeErr)
		}
	}

	onLine(fmt.Sprintf("  ✓ %s created", w.Name))
	return nil
}

// ScaleStartVMs starts each new worker VM sequentially.
func ScaleStartVMs(ctx context.Context, cfg core.Config, pc proxmox.Client, workers []ScaleWorkerPlan, onLine func(string)) error {
	for _, w := range workers {
		onLine(fmt.Sprintf("  → Starting %s…", w.Name))
		if err := retryLock(ctx, 12, onLine, func(rctx context.Context) error {
			sctx, sc := context.WithTimeout(rctx, 60*time.Second)
			defer sc()
			return pc.StartVM(sctx, nodeOr(w.Node, cfg.ProxmoxNode), w.VMID)
		}); err != nil {
			return fmt.Errorf("start %s: %w", w.Name, err)
		}
		time.Sleep(1 * time.Second)
	}
	return nil
}

// scalePrepareNodes waits for SSH on each new worker, then runs full node setup.
func scalePrepareNodes(ctx context.Context, cfg core.Config, deps Deps, workers []ScaleWorkerPlan, onLine func(string)) error {
	for _, w := range workers {
		onLine(fmt.Sprintf("  → Waiting for SSH on %s (%s)…", w.Name, w.IP))
		if err := deps.WaitSSH(ctx, w.IP); err != nil {
			return fmt.Errorf("SSH timeout %s: %w", w.Name, err)
		}
		onLine(fmt.Sprintf("  ✓ %s SSH reachable", w.Name))

		onLine(fmt.Sprintf("  → Preparing %s (cloud-init, system config, services)…", w.Name))
		if err := prepareWorkerNode(ctx, cfg, deps.SSH, deps.K8sVersion, w.Name, w.IP, onLine); err != nil {
			return fmt.Errorf("prepare %s: %w", w.Name, err)
		}
		onLine(fmt.Sprintf("  ✓ %s ready", w.Name))
	}
	return nil
}

// scaleJoinCluster fetches a join token from the first CP, joins each new
// worker, and approves the resulting kubelet CSRs.
func scaleJoinCluster(ctx context.Context, cfg core.Config, deps Deps, count int, workers []ScaleWorkerPlan, onLine func(string)) error {
	cp1 := core.IncrementIPv4(cfg.CPIPStart, 0)
	onLine("  → Fetching kubeadm join command from control-plane…")
	joinOut, err := deps.SSH.Run(cp1, "sudo kubeadm token create --print-join-command")
	if err != nil {
		return fmt.Errorf("fetch join command: %w", err)
	}
	joinCmd := strings.TrimSpace(joinOut)
	if joinCmd == "" {
		return fmt.Errorf("empty join command")
	}

	// build set of nodes already in the cluster to avoid re-joining
	existingNodes := map[string]bool{}
	if cs, csErr := core.NewK8sClient(cfg); csErr == nil {
		listCtx, listCancel := context.WithTimeout(context.Background(), 15*time.Second)
		if nodeList, listErr := cs.CoreV1().Nodes().List(listCtx, metav1.ListOptions{}); listErr == nil {
			for _, n := range nodeList.Items {
				existingNodes[n.Name] = true
			}
		}
		listCancel()
	}

	for _, w := range workers {
		if existingNodes[w.Name] {
			onLine(fmt.Sprintf("  ⚠ %s already in cluster — skipping join", w.Name))
			continue
		}
		onLine(fmt.Sprintf("  → Joining %s to cluster…", w.Name))
		out, joinErr := deps.SSH.Run(w.IP, "sudo "+joinCmd)
		if joinErr != nil {
			for _, l := range tailLines(out, 10) {
				onLine("    " + l)
			}
			return fmt.Errorf("%s join: %w", w.Name, joinErr)
		}
		onLine(fmt.Sprintf("  ✓ %s joined the cluster", w.Name))
	}

	onLine("  → Approving kubelet CSRs…")
	approveCSRsWithRetry(deps, count, onLine)
	return nil
}

func approveCSRsWithRetry(deps Deps, wantCount int, onLine func(string)) {
	totalApproved := 0
	for range 4 {
		n, names := deps.ApproveCSRs()
		for _, name := range names {
			onLine(fmt.Sprintf("  ✓ approved CSR: %s", name))
		}
		totalApproved += n
		if totalApproved >= wantCount {
			break
		}
		deps.CSRSleep()
	}
	if totalApproved == 0 {
		onLine("  ⚠ no pending kubelet CSRs found — approve manually if node stays NotReady")
	}
}

// prepareWorkerNode runs the same setup steps as stepInstallK8sPackages on a
// freshly-cloned VM: cloud-init wait, system config, package install if
// missing, and service enablement.
func prepareWorkerNode(ctx context.Context, cfg core.Config, ssh sshpkg.VMRunner, k8sVersionFn func() (string, error), name, ip string, onLine func(string)) error {
	runScript := func(label, script string) error {
		out, err := ssh.RunCtx(ctx, ip, "bash -lc "+shellEscape("set -euo pipefail\n"+script))
		if err != nil {
			onLine(fmt.Sprintf("    ✗ %s: %v", label, err))
			for _, l := range tailLines(out, 10) {
				onLine("      " + l)
			}
		}
		return err
	}

	codename := strings.TrimSpace(cfg.EnvString("UBUNTU_CODENAME"))
	if codename == "" {
		codename = "noble"
	}

	k8sVersion, err := k8sVersionFn()
	if err != nil {
		// non-fatal: packages may already be installed
		k8sVersion = ""
	}
	k8sVersion = strings.TrimPrefix(strings.TrimSpace(k8sVersion), "v")
	k8sMinor := k8sVersion
	if parts := strings.SplitN(k8sVersion, ".", 3); len(parts) >= 2 {
		k8sMinor = parts[0] + "." + parts[1]
	}

	if err := runScript("cloud-init + disk resize", `
sudo cloud-init status --wait 2>/dev/null || true
ROOT_PART=$(df / --output=source | tail -1)
ROOT_DEV=$(echo "$ROOT_PART" | sed 's/[0-9]*$//')
PART_NUM=$(echo "$ROOT_PART" | grep -o '[0-9]*$')
DEV_NAME=$(basename "$ROOT_DEV")
for f in /sys/class/block/${DEV_NAME}/device/rescan /sys/class/scsi_disk/*/device/rescan; do
  [ -f "$f" ] && echo 1 | sudo tee "$f" >/dev/null 2>&1 || true
done
sudo partprobe "$ROOT_DEV" 2>/dev/null || true
sudo growpart "$ROOT_DEV" "$PART_NUM" || true
FS_TYPE=$(findmnt -n -o FSTYPE / 2>/dev/null || echo ext4)
case "$FS_TYPE" in xfs) sudo xfs_growfs / ;; *) sudo resize2fs "$ROOT_PART" ;; esac
`); err != nil {
		return err
	}

	gwBlock := ""
	if cfg.WorkerGateway != "" {
		dns := cfg.WorkerDNS
		if dns == "" {
			dns = "8.8.8.8"
		}
		gwBlock = fmt.Sprintf(`
# ensure default route (cloud-init may not have applied it)
if ! ip route show | grep -q "^default"; then
  sudo ip route add default via %s 2>/dev/null || true
fi
# write persistent netplan so the route survives reboots
sudo mkdir -p /etc/netplan
sudo tee /etc/netplan/60-k8s-gateway.yaml >/dev/null <<'NETPLAN'
network:
  version: 2
  ethernets:
    eth0:
      nameservers:
        addresses: [%s]
      routes:
        - to: default
          via: %s
NETPLAN
sudo netplan apply 2>/dev/null || true
`, cfg.WorkerGateway, dns, cfg.WorkerGateway)
	}

	if err := runScript("system config", fmt.Sprintf(`
sudo hostnamectl set-hostname --static %s || true
%s
printf "overlay\nbr_netfilter\n" | sudo tee /etc/modules-load.d/k8s.conf >/dev/null
sudo modprobe overlay || true
sudo modprobe br_netfilter || true
printf "net.bridge.bridge-nf-call-iptables = 1\nnet.bridge.bridge-nf-call-ip6tables = 1\nnet.ipv4.ip_forward = 1\nfs.inotify.max_user_instances = 8192\nfs.inotify.max_user_watches = 524288\n" | sudo tee /etc/sysctl.d/k8s.conf >/dev/null
sudo sysctl --system -q || true
sudo swapoff -a || true
sudo sed -i "/swap/d" /etc/fstab || true
`, name, gwBlock)); err != nil {
		return err
	}

	if k8sMinor != "" {
		if err := runScript("install packages if missing", fmt.Sprintf(`
if ! command -v containerd >/dev/null 2>&1; then
  echo "containerd not found — installing from scratch"
  sudo mkdir -p /etc/apt/keyrings
  curl -fsSL https://download.docker.com/linux/ubuntu/gpg | sudo gpg --batch --yes --dearmor -o /etc/apt/keyrings/docker.gpg
  sudo chmod a+r /etc/apt/keyrings/docker.gpg
  echo "deb [arch=amd64 signed-by=/etc/apt/keyrings/docker.gpg] https://download.docker.com/linux/ubuntu %s stable" | sudo tee /etc/apt/sources.list.d/docker.list >/dev/null
  curl -fsSL https://pkgs.k8s.io/core:/stable:/v%s/deb/Release.key | sudo gpg --batch --dearmor -o /etc/apt/keyrings/kubernetes-apt-keyring.gpg
  echo "deb [signed-by=/etc/apt/keyrings/kubernetes-apt-keyring.gpg] https://pkgs.k8s.io/core:/stable:/v%s/deb/ /" | sudo tee /etc/apt/sources.list.d/kubernetes.list >/dev/null
  sudo apt-get -o Acquire::Retries=3 update -qq
  sudo DEBIAN_FRONTEND=noninteractive apt-get -o Acquire::Retries=3 install -y --no-install-recommends \
    containerd.io kubelet kubeadm kubectl conntrack socat nfs-common ca-certificates curl gpg qemu-guest-agent
  sudo apt-mark hold kubelet kubeadm kubectl >/dev/null 2>&1
  sudo mkdir -p /etc/containerd
  containerd config default | sudo tee /etc/containerd/config.toml >/dev/null
  sudo sed -i "s/SystemdCgroup = false/SystemdCgroup = true/" /etc/containerd/config.toml
else
  echo "containerd present, skipping install"
fi
`, codename, k8sMinor, k8sMinor)); err != nil {
			return err
		}
	}

	return runScript("enable services", `
sudo systemctl enable containerd -q
sudo systemctl restart containerd
sudo systemctl enable kubelet -q
sudo systemctl enable qemu-guest-agent -q
sudo systemctl start qemu-guest-agent 2>/dev/null || true
`)
}

// ── scale-in ──────────────────────────────────────────────────────────────────

// ScaleInWithDeps drains, removes from the Kubernetes cluster, and destroys the
// Proxmox VM for one worker node.
func ScaleInWithDeps(cfg core.Config, deps Deps, worker WorkerNodeInfo, onLine func(string)) error {
	onLine(fmt.Sprintf("Removing worker: %s (VMID %d)", worker.Name, worker.VMID))

	// drain
	onLine(fmt.Sprintf("  → Draining %s…", worker.Name))
	if _, err := deps.Kubectl("drain", worker.Name,
		"--ignore-daemonsets", "--delete-emptydir-data", "--force"); err != nil {
		onLine(fmt.Sprintf("  ⚠ drain warning: %v (continuing)", err))
	} else {
		onLine("  ✓ Drained")
	}

	// delete from k8s
	onLine(fmt.Sprintf("  → Deleting node %s from cluster…", worker.Name))
	if cs, csErr := core.NewK8sClient(cfg); csErr != nil {
		onLine(fmt.Sprintf("  ⚠ k8s client: %v (continuing)", csErr))
	} else {
		delCtx, delCancel := context.WithTimeout(context.Background(), 30*time.Second)
		err := cs.CoreV1().Nodes().Delete(delCtx, worker.Name, metav1.DeleteOptions{})
		delCancel()
		if err != nil {
			onLine(fmt.Sprintf("  ⚠ delete node warning: %v (continuing)", err))
		} else {
			onLine("  ✓ Node deleted from cluster")
		}
	}

	// stop VM
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	node := vmNode(ctx, cfg, deps.PC, worker.VMID)
	onLine(fmt.Sprintf("  → Stopping VM %d on %s…", worker.VMID, node))
	if err := deps.PC.StopVM(ctx, node, worker.VMID); err != nil {
		onLine(fmt.Sprintf("  ⚠ stop warning: %v (continuing)", err))
	} else {
		onLine("  ✓ VM stopped")
		time.Sleep(3 * time.Second)
	}

	// destroy VM
	onLine(fmt.Sprintf("  → Destroying VM %d…", worker.VMID))
	if err := deps.PC.DeleteVM(ctx, node, worker.VMID); err != nil {
		return fmt.Errorf("delete VM: %w", err)
	}
	onLine(fmt.Sprintf("  ✓ VM %d destroyed", worker.VMID))
	onLine("")
	onLine(fmt.Sprintf("✓ Worker %s removed successfully", worker.Name))
	return nil
}

// ── replace worker ────────────────────────────────────────────────────────────

// ReplaceWorkerWithDeps replaces a defective worker node:
//  1. drain + delete from k8s + stop + destroy VM
//  2. clone a fresh VM from the template with the same VMID and IP
//  3. prepare, join to cluster, approve CSR
func ReplaceWorkerWithDeps(cfg core.Config, deps Deps, sshKey string, worker WorkerNodeInfo, onLine func(string)) error {
	cfg.WorkerGateway = resolveWorkerGateway(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Minute)
	defer cancel()

	if worker.Node == "" {
		worker.Node = vmNode(ctx, cfg, deps.PC, worker.VMID)
	}
	onLine(fmt.Sprintf("Replacing worker: %s (VMID %d, IP %s, node %s)", worker.Name, worker.VMID, worker.IP, worker.Node))

	replaceWorkerDrainPhase(cfg, deps, worker, onLine)

	if err := replaceWorkerDestroyVM(ctx, cfg, deps, worker, onLine); err != nil {
		return err
	}
	if err := replaceWorkerCloneVM(ctx, cfg, deps, sshKey, worker, onLine); err != nil {
		return err
	}
	if err := replaceWorkerStartAndPrepare(ctx, cfg, deps, worker, onLine); err != nil {
		return err
	}
	if err := replaceWorkerJoin(cfg, deps, worker, onLine); err != nil {
		return err
	}

	onLine("  → Approving kubelet CSR…")
	approveCSRsWithRetry(deps, 1, onLine)

	onLine("")
	onLine(fmt.Sprintf("✓ Worker %s replaced successfully", worker.Name))
	onLine("  Run 'proxkube status' to verify the node is Ready.")
	return nil
}

func replaceWorkerDrainPhase(cfg core.Config, deps Deps, worker WorkerNodeInfo, onLine func(string)) {
	onLine(fmt.Sprintf("  → Draining %s…", worker.Name))
	if _, err := deps.Kubectl("drain", worker.Name,
		"--ignore-daemonsets", "--delete-emptydir-data", "--force"); err != nil {
		onLine(fmt.Sprintf("  ⚠ drain warning: %v (continuing)", err))
	} else {
		onLine("  ✓ Drained")
	}
	onLine(fmt.Sprintf("  → Deleting node %s from cluster…", worker.Name))
	if cs, csErr := core.NewK8sClient(cfg); csErr == nil {
		delCtx, delCancel := context.WithTimeout(context.Background(), 30*time.Second)
		if delErr := cs.CoreV1().Nodes().Delete(delCtx, worker.Name, metav1.DeleteOptions{}); delErr != nil {
			onLine(fmt.Sprintf("  ⚠ delete node: %v (continuing)", delErr))
		} else {
			onLine("  ✓ Node deleted from cluster")
		}
		delCancel()
	}
}

func replaceWorkerDestroyVM(ctx context.Context, cfg core.Config, deps Deps, worker WorkerNodeInfo, onLine func(string)) error {
	onLine(fmt.Sprintf("  → Stopping VM %d…", worker.VMID))
	if err := deps.PC.StopVM(ctx, nodeOr(worker.Node, cfg.ProxmoxNode), worker.VMID); err != nil {
		onLine(fmt.Sprintf("  ⚠ stop warning: %v (continuing)", err))
	} else {
		onLine("  ✓ VM stopped")
		time.Sleep(3 * time.Second)
	}
	onLine(fmt.Sprintf("  → Destroying VM %d…", worker.VMID))
	if err := deps.PC.DeleteVM(ctx, nodeOr(worker.Node, cfg.ProxmoxNode), worker.VMID); err != nil {
		return fmt.Errorf("delete VM: %w", err)
	}
	onLine(fmt.Sprintf("  ✓ VM %d destroyed", worker.VMID))
	return nil
}

func replaceWorkerCloneVM(ctx context.Context, cfg core.Config, deps Deps, sshKey string, worker WorkerNodeInfo, onLine func(string)) error {
	onLine(fmt.Sprintf("  → Cloning %s (VMID %d) from template…", worker.Name, worker.VMID))
	if err := installpkg.CloneToNode(ctx, installpkg.LineReporter(onLine), deps.PC, cfg, worker.VMID, worker.Name, nodeOr(worker.Node, cfg.ProxmoxNode)); err != nil {
		return fmt.Errorf("clone VM: %w", err)
	}
	ipConfig := fmt.Sprintf("ip=%s/%s", worker.IP, cfg.WorkerNetmask)
	if cfg.WorkerGateway != "" {
		ipConfig += ",gw=" + cfg.WorkerGateway
	}
	params := map[string]string{
		"cores": strconv.Itoa(cfg.WorkerCores), "memory": strconv.Itoa(cfg.WorkerMemory),
		"cpu": cfg.VMCPUType, "ipconfig0": ipConfig,
		"ciuser": cfg.TemplateUser, "agent": "enabled=1", "onboot": "1", "startup": "order=3",
	}
	if cfg.WorkerDNS != "" {
		params["nameserver"] = cfg.WorkerDNS
	}
	if err := retryLock(ctx, 12, onLine, func(rctx context.Context) error {
		sctx, sc := context.WithTimeout(rctx, 45*time.Second)
		defer sc()
		return deps.PC.SetVMConfig(sctx, nodeOr(worker.Node, cfg.ProxmoxNode), worker.VMID, params)
	}); err != nil {
		return fmt.Errorf("set config: %w", err)
	}
	if sshKey != "" {
		if err := setSSHKeyOn(deps.PVE, cfg, worker.Node, worker.VMID, sshKey); err != nil {
			return fmt.Errorf("set ssh key: %w", err)
		}
	}
	if cfg.WorkerDisk != "" {
		if err := retryLock(ctx, 12, onLine, func(rctx context.Context) error {
			sctx, sc := context.WithTimeout(rctx, 5*time.Minute)
			defer sc()
			return deps.PC.ResizeVM(sctx, nodeOr(worker.Node, cfg.ProxmoxNode), worker.VMID, "scsi0", cfg.WorkerDisk)
		}); err != nil {
			return fmt.Errorf("resize disk: %w", err)
		}
	}
	onLine(fmt.Sprintf("  ✓ %s created", worker.Name))
	return nil
}

func replaceWorkerStartAndPrepare(ctx context.Context, cfg core.Config, deps Deps, worker WorkerNodeInfo, onLine func(string)) error {
	onLine(fmt.Sprintf("  → Starting %s…", worker.Name))
	if err := retryLock(ctx, 12, onLine, func(rctx context.Context) error {
		sctx, sc := context.WithTimeout(rctx, 60*time.Second)
		defer sc()
		return deps.PC.StartVM(sctx, nodeOr(worker.Node, cfg.ProxmoxNode), worker.VMID)
	}); err != nil {
		return fmt.Errorf("start VM: %w", err)
	}
	onLine(fmt.Sprintf("  → Waiting for SSH on %s (%s)…", worker.Name, worker.IP))
	if err := deps.WaitSSH(ctx, worker.IP); err != nil {
		return fmt.Errorf("SSH timeout %s: %w", worker.Name, err)
	}
	onLine(fmt.Sprintf("  ✓ %s SSH reachable", worker.Name))
	onLine(fmt.Sprintf("  → Preparing %s…", worker.Name))
	if err := prepareWorkerNode(ctx, cfg, deps.SSH, deps.K8sVersion, worker.Name, worker.IP, onLine); err != nil {
		return fmt.Errorf("prepare %s: %w", worker.Name, err)
	}
	onLine(fmt.Sprintf("  ✓ %s ready", worker.Name))
	return nil
}

func replaceWorkerJoin(cfg core.Config, deps Deps, worker WorkerNodeInfo, onLine func(string)) error {
	cp1 := core.IncrementIPv4(cfg.CPIPStart, 0)
	onLine("  → Fetching kubeadm join command…")
	joinOut, err := deps.SSH.Run(cp1, "sudo kubeadm token create --print-join-command")
	if err != nil {
		return fmt.Errorf("fetch join command: %w", err)
	}
	joinCmd := strings.TrimSpace(joinOut)
	if joinCmd == "" {
		return fmt.Errorf("empty join command")
	}
	onLine(fmt.Sprintf("  → Joining %s to cluster…", worker.Name))
	if out, joinErr := deps.SSH.Run(worker.IP, "sudo "+joinCmd); joinErr != nil {
		for _, l := range tailLines(out, 10) {
			onLine("    " + l)
		}
		return fmt.Errorf("%s join: %w", worker.Name, joinErr)
	}
	onLine(fmt.Sprintf("  ✓ %s joined the cluster", worker.Name))
	return nil
}

// ── package-private helpers ───────────────────────────────────────────────────

// workerName returns the canonical worker VM name for a 1-based index.
func workerName(clusterName string, oneBasedIdx int) string {
	return fmt.Sprintf("%s-worker-%d", clusterName, oneBasedIdx)
}

// workerPrefix returns the cluster-specific worker name prefix.
func workerPrefix(clusterName string) string {
	return clusterName + "-worker-"
}

// retryLock retries a Proxmox API call on QEMU lock-file contention errors,
// "worker upid" responses, and HTTP timeouts. onLine receives a log message on
// each retry.
func retryLock(ctx context.Context, maxAttempts int, onLine func(string), fn func(context.Context) error) error {
	var err error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		err = fn(ctx)
		if err == nil {
			return nil
		}
		msg := err.Error()
		retryable := strings.Contains(msg, "worker upid") ||
			isProxmoxLockError(err) ||
			strings.Contains(msg, "deadline exceeded") ||
			strings.Contains(msg, "Client.Timeout") ||
			strings.Contains(msg, "got timeout")
		if !retryable {
			return err
		}
		if attempt < maxAttempts {
			wait := time.Duration(attempt) * 8 * time.Second
			onLine(fmt.Sprintf("  - proxmox lock busy, retrying in %s (attempt %d/%d): %v", wait, attempt, maxAttempts, err))
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(wait):
			}
		}
	}
	return err
}

func isProxmoxLockError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "can't lock") ||
		strings.Contains(msg, "lock file") ||
		(strings.Contains(msg, "lock") && strings.Contains(msg, "timeout"))
}

// buildCloudInitParams constructs the Proxmox cloud-init parameter map.
func buildCloudInitParams(cores, memory int, cpuType, ipConfig, user, dns string) map[string]string {
	params := map[string]string{
		"cores":     strconv.Itoa(cores),
		"memory":    strconv.Itoa(memory),
		"cpu":       strings.TrimSpace(cpuType),
		"ipconfig0": ipConfig,
		"ciuser":    strings.TrimSpace(user),
		"agent":     "enabled=1",
		// nach einem Neustart/Stromausfall des Proxmox-Hosts sollen die Cluster-VMs von selbst wiederkommen
		"onboot": "1",
	}
	if d := strings.TrimSpace(dns); d != "" {
		params["nameserver"] = d
		params["searchdomain"] = "local"
	}
	return params
}

// setSSHKey uploads a public SSH key to a VM via the Proxmox host SSH runner.
// nodeOr returns node, or def when node is empty.
func nodeOr(node, def string) string {
	if node == "" {
		return def
	}
	return node
}

// vmNode finds the Proxmox node of vmid (PROXMOX_NODE when not found).
func vmNode(ctx context.Context, cfg core.Config, pc proxmox.Client, vmid int) string {
	nodes := proxmox.SearchNodes(ctx, pc, cfg.ProxmoxNode, cfg.ProxmoxNodes, cfg.WorkerPveNodes, cfg.CPPveNodes)
	vms, _ := proxmox.ListAllVMs(ctx, pc, nodes)
	return proxmox.NodeOf(vms, vmid, cfg.ProxmoxNode)
}

// setSSHKeyOn sets the key on a VM of any cluster node (pvesh for remote nodes).
func setSSHKeyOn(pve sshpkg.PVERunner, cfg core.Config, node string, vmid int, pubKey string) error {
	if node == "" || node == cfg.ProxmoxNode {
		return setSSHKey(pve, vmid, pubKey)
	}
	cmd := fmt.Sprintf("pvesh set /nodes/%s/qemu/%d/config --sshkeys %s", shellQuote(node), vmid,
		shellQuote(strings.ReplaceAll(url.QueryEscape(strings.TrimSpace(pubKey)+"\n"), "+", "%20")))
	if out, err := pve.Run(cmd); err != nil {
		return fmt.Errorf("set ssh key on vm %d (node %s): %s: %w", vmid, node, strings.TrimSpace(out), err)
	}
	return nil
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'" }

func setSSHKey(pve sshpkg.PVERunner, vmid int, pubKey string) error {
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
	cmd := "bash -lc " + shellEscape(script)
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

// tailLines returns the last maxLines non-empty lines from s.
func tailLines(s string, maxLines int) []string {
	if maxLines <= 0 {
		return nil
	}
	raw := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	lines := make([]string, 0, len(raw))
	for _, l := range raw {
		l = strings.TrimSpace(l)
		if l != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return lines
}

// shellEscape wraps s in single quotes, escaping any contained single quotes.
func shellEscape(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// loadSSHKey reads and trims the SSH public key at the given path.
func loadSSHKey(path string) (string, error) {
	p := expandHome(strings.TrimSpace(path))
	if p == "" {
		return "", fmt.Errorf("TEMPLATE_SSH_KEY_FILE is empty")
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return "", fmt.Errorf("read TEMPLATE_SSH_KEY_FILE %s: %w", p, err)
	}
	return strings.TrimSpace(string(b)), nil
}

// expandHome resolves ~ and $HOME in a path.
func expandHome(path string) string {
	home := os.Getenv("HOME")
	if home == "" {
		return path
	}
	if strings.HasPrefix(path, "~/") || path == "~" {
		return home + path[1:]
	}
	return strings.ReplaceAll(path, "$HOME", home)
}
