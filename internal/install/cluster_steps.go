package install

// cluster_steps.go — Kubernetes-level install steps: kubeadm init / CNI /
// worker + control-plane join / CSR approval / node readiness / node
// metadata / kubeconfig fetch / proxmox kubectl setup / helm / inventory.

import (
	"context"
	"encoding/base64"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/cluster"
	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/proxmox"
	sshpkg "github.com/MarcelSchindel/proxkube/internal/ssh"
)

// StepInitControlPlane runs kubeadm init on the first control-plane VM.
//
//nolint:gocognit // Linear sequence of kubeadm bootstrap steps; splitting hurts readability.
func StepInitControlPlane(deps Deps) func(context.Context, core.Config, proxmox.Client, Options, Reporter) error {
	return func(ctx context.Context, cfg core.Config, _ proxmox.Client, _ Options, r Reporter) error {
		cp1 := core.IncrementIPv4(cfg.CPIPStart, 0)
		api := cp1
		if lbs := LBPlans(cfg); len(lbs) > 0 {
			// HA endpoint: the keepalived VIP, else the (single) load balancer itself
			api = strings.TrimSpace(cfg.LBVIP)
			if api == "" {
				api = strings.TrimSpace(lbs[0].IP)
			}
		}
		k8sVerRaw, err := deps.VMSSSH(cfg, cp1, "kubeadm version -o short 2>/dev/null")
		if err != nil || strings.TrimSpace(k8sVerRaw) == "" {
			return fmt.Errorf("could not read kubeadm version from %s: %w", cp1, err)
		}
		k8sVersion := strings.TrimPrefix(strings.TrimSpace(k8sVerRaw), "v")
		r.StepEvent(fmt.Sprintf("  - kubeadm version: v%s", k8sVersion))

		// Build certSANs: start from explicit APISERVER_EXTRA_SANS, then
		// auto-detect the Proxmox host's public IP so external kubectl access
		// works without manual config.
		sanSet := map[string]struct{}{}
		for _, s := range strings.Split(cfg.APIServerExtraSANs, ",") {
			if s = strings.TrimSpace(s); s != "" {
				sanSet[s] = struct{}{}
			}
		}
		// Auto-detect public IP from Proxmox host (outbound IP toward 8.8.8.8)
		if pubIPRaw, pveErr := deps.PveSSH(cfg,
			"ip route get 8.8.8.8 2>/dev/null | awk '{for(i=1;i<=NF;i++) if($i==\"src\") print $(i+1); exit}'",
		); pveErr == nil {
			if pubIP := strings.TrimSpace(pubIPRaw); pubIP != "" && pubIP != api {
				sanSet[pubIP] = struct{}{}
				r.StepEvent(fmt.Sprintf("  - auto-detected public IP for certSAN: %s", pubIP))
			}
		}
		for _, ip := range cfg.PublicIPs() { // every server forwards port 6443
			if ip != api {
				sanSet[ip] = struct{}{}
			}
		}
		if Hardened(cfg) {
			r.StepEvent("  - hardened: encryption of Secrets, audit log and Pod Security for the API server")
		}
		if err := HardenControlPlane(deps, cfg, cp1); err != nil {
			return fmt.Errorf("harden cp1: %w", err)
		}
		kubeadmCfg := kubeadmConfig(cfg, k8sVersion, api, slices.Sorted(maps.Keys(sanSet)))
		r.StepEvent(fmt.Sprintf("  - writing kubeadm config on cp1 (%s)", cp1))
		if err := deps.WriteRemoteFile(cfg, cp1, "/tmp/kubeadm-config.yaml", kubeadmCfg, "600"); err != nil {
			return err
		}

		if diag, _ := deps.VMSSSH(cfg, cp1, "df -h / | tail -1 && sudo systemctl is-active containerd && sudo ctr version 2>&1 | head -4"); diag != "" {
			for _, line := range SplitNonEmptyLines(diag) {
				r.StepEvent(fmt.Sprintf("  [pre-init] %s", line))
			}
		}

		r.StepEvent("  - checking internet connectivity on cp1...")
		diagScript := `
ping_ok=0; dns_ok=0; sysdns_ok=0; http_code=000
ping -c 2 -W 3 8.8.8.8 >/dev/null 2>&1 && ping_ok=1
nslookup registry.k8s.io 8.8.8.8 >/dev/null 2>&1 && dns_ok=1
getent hosts registry.k8s.io >/dev/null 2>&1 && sysdns_ok=1
http_code=$(curl -4 -s --connect-timeout 15 -o /dev/null -w '%{http_code}' https://registry.k8s.io/v2/ 2>/dev/null)
echo "ping=$ping_ok dns=$dns_ok sysdns=$sysdns_ok http=$http_code"
`
		connOut, _ := deps.VMSSHCtx(ctx, cfg, cp1, "bash -c "+ShellEscape(diagScript))
		connOut = strings.TrimSpace(connOut)
		r.StepEvent(fmt.Sprintf("  - connectivity diag: %s", connOut))
		if !strings.Contains(connOut, "http=200") && !strings.Contains(connOut, "http=401") {
			if strings.Contains(connOut, "dns=1") && strings.Contains(connOut, "sysdns=0") {
				return fmt.Errorf("cp1 cannot resolve registry.k8s.io via its DNS server %s (%s) — set CP_DNS/WORKER_DNS/LB_DNS to a working resolver, e.g. 1.1.1.1", cfg.CPDNS, connOut)
			}
			return fmt.Errorf("cp1 cannot reach registry.k8s.io (%s) — check NAT/masquerade on Proxmox host", connOut)
		}
		r.StepEvent("  - ✓ internet reachable (registry.k8s.io)")

		r.StepEvent("  - pulling kubeadm images on cp1 (this may take a few minutes)...")
		if err := deps.VMSSHStream(ctx, cfg, cp1, "sudo kubeadm config images pull --config /tmp/kubeadm-config.yaml 2>&1", func(line string) {
			r.StepEvent(fmt.Sprintf("  [pull] %s", line))
		}); err != nil {
			return fmt.Errorf("kubeadm image pull failed: %w — check internet access on cp1", err)
		}
		r.StepEvent("  - ✓ images pulled")

		r.StepEvent(fmt.Sprintf("  - kubeadm init on cp1 (%s)", cp1))
		if err := deps.VMSSHStream(ctx, cfg, cp1, "sudo kubeadm init --config /tmp/kubeadm-config.yaml --upload-certs 2>&1", func(line string) {
			r.StepEvent(fmt.Sprintf("  [init] %s", RedactKubeadmSecrets(line)))
		}); err != nil {
			return fmt.Errorf("kubeadm init failed: %w", err)
		}
		r.StepEvent("  - ✓ kubeadm init complete")

		r.StepEvent("  - setting up kubeconfig on cp1")
		_, err = deps.VMSSSH(cfg, cp1, "mkdir -p $HOME/.kube && sudo cp /etc/kubernetes/admin.conf $HOME/.kube/config && sudo chown $(id -u):$(id -g) $HOME/.kube/config")
		return err
	}
}

const (
	flannelDefaultVersion = "v0.26.2"
	calicoDefaultVersion  = "v3.29.1"
)

// installCNICalico installs Calico via the Tigera operator.
func installCNICalico(deps Deps, r Reporter, cfg core.Config, cp1 string) error {
	ver := strings.TrimSpace(cfg.EnvString("CALICO_VERSION"))
	if ver == "" {
		ver = calicoDefaultVersion
	}
	r.StepEvent(fmt.Sprintf("  - installing Calico %s", ver))
	if _, err := deps.VMSSSH(cfg, cp1, fmt.Sprintf(
		"kubectl create -f https://raw.githubusercontent.com/projectcalico/calico/%s/manifests/tigera-operator.yaml",
		ver,
	)); err != nil {
		return err
	}
	if _, err := deps.VMSSSH(cfg, cp1, fmt.Sprintf(
		"kubectl apply -f https://raw.githubusercontent.com/projectcalico/calico/%s/manifests/custom-resources.yaml",
		ver,
	)); err != nil {
		return err
	}
	if !deps.EnvBool(cfg, "CALICO_BPF", false) {
		return nil
	}
	r.StepEvent("  - enabling Calico eBPF dataplane + kube-proxy replacement")
	apiHost := core.IncrementIPv4(cfg.CPIPStart, 0)
	if cfg.LBEnabled {
		apiHost = cfg.LBVIP
	}
	patch := fmt.Sprintf(`{"data":{"KUBERNETES_SERVICE_HOST":"%s","KUBERNETES_SERVICE_PORT":"6443"}}`, apiHost)
	if _, err := deps.VMSSSH(cfg, cp1, fmt.Sprintf(
		"kubectl -n kube-system create configmap kubernetes-services-endpoint --from-literal=KUBERNETES_SERVICE_HOST=%s --from-literal=KUBERNETES_SERVICE_PORT=6443 --dry-run=client -o yaml | kubectl apply -f - && kubectl -n kube-system patch configmap kubernetes-services-endpoint --type merge -p %q",
		apiHost, patch,
	)); err != nil {
		return err
	}
	_, err := deps.VMSSSH(cfg, cp1,
		`kubectl patch installation.operator.tigera.io default --type=merge -p '{"spec":{"calicoNetwork":{"linuxDataplane":"BPF"}}}' && kubectl -n kube-system delete ds kube-proxy --ignore-not-found && kubectl -n kube-system delete cm kube-proxy --ignore-not-found`,
	)
	return err
}

// installCNICilium installs Cilium via the cilium-cli.
func installCNICilium(deps Deps, r Reporter, cfg core.Config, cp1 string) error {
	extraFlags := ""
	if deps.EnvBool(cfg, "CILIUM_KUBE_PROXY_REPLACEMENT", false) {
		apiHost := core.IncrementIPv4(cfg.CPIPStart, 0)
		if cfg.LBEnabled {
			apiHost = cfg.LBVIP
		}
		extraFlags += fmt.Sprintf(" --set kubeProxyReplacement=true --set k8sServiceHost=%s --set k8sServicePort=6443", apiHost)
	}
	if deps.EnvBool(cfg, "CILIUM_HUBBLE", false) {
		extraFlags += " --set hubble.enabled=true --set hubble.relay.enabled=true --set hubble.ui.enabled=true"
	}
	if deps.EnvBool(cfg, "CILIUM_ENCRYPTION", false) {
		extraFlags += " --set encryption.enabled=true --set encryption.type=wireguard"
	}
	flagLabel := ""
	if extraFlags != "" {
		flagLabel = " with" + extraFlags
	}
	r.StepEvent(fmt.Sprintf("  - installing Cilium (latest stable)%s", flagLabel))
	sshCmd := fmt.Sprintf(`bash -lc 'CILIUM_CLI_VERSION=$(curl -s https://raw.githubusercontent.com/cilium/cilium-cli/main/stable.txt) && curl -L -s --remote-name-all https://github.com/cilium/cilium-cli/releases/download/${CILIUM_CLI_VERSION}/cilium-linux-amd64.tar.gz && sudo tar -C /usr/local/bin -xzf cilium-linux-amd64.tar.gz && cilium install%s'`, extraFlags)
	if deps.EnvBool(cfg, "CILIUM_KUBE_PROXY_REPLACEMENT", false) {
		sshCmd = "kubectl -n kube-system delete ds kube-proxy --ignore-not-found && kubectl -n kube-system delete cm kube-proxy --ignore-not-found && " + sshCmd
	}
	if _, err := deps.VMSSSH(cfg, cp1, sshCmd); err != nil {
		return err
	}
	return nil
}

// StepInstallCNI installs the configured CNI plugin.
func StepInstallCNI(deps Deps) func(context.Context, core.Config, proxmox.Client, Options, Reporter) error {
	return func(_ context.Context, cfg core.Config, _ proxmox.Client, _ Options, r Reporter) error {
		cp1 := core.IncrementIPv4(cfg.CPIPStart, 0)
		switch strings.ToLower(strings.TrimSpace(cfg.CNIPlugin)) {
		case "flannel", "":
			ver := strings.TrimSpace(cfg.EnvString("FLANNEL_VERSION"))
			if ver == "" {
				ver = flannelDefaultVersion
			}
			r.StepEvent(fmt.Sprintf("  - installing Flannel %s", ver))
			_, err := deps.VMSSSH(cfg, cp1, fmt.Sprintf(
				"kubectl apply -f https://raw.githubusercontent.com/flannel-io/flannel/%s/Documentation/kube-flannel.yml",
				ver,
			))
			return err
		case "calico":
			return installCNICalico(deps, r, cfg, cp1)
		case "cilium":
			return installCNICilium(deps, r, cfg, cp1)
		default:
			return fmt.Errorf("unsupported CNI plugin: %s", cfg.CNIPlugin)
		}
	}
}

type workerJoinResult struct {
	name string
	err  error
}

// StepJoinWorkers joins all worker nodes to the cluster in parallel.
func StepJoinWorkers(deps Deps) func(context.Context, core.Config, proxmox.Client, Options, Reporter) error {
	return func(_ context.Context, cfg core.Config, _ proxmox.Client, _ Options, r Reporter) error {
		if cfg.WorkerCount <= 0 {
			r.StepEvent("  - no workers configured, skipping")
			return nil
		}
		cp1 := core.IncrementIPv4(cfg.CPIPStart, 0)
		r.StepEvent(fmt.Sprintf("  - fetching join command from cp1 (%s)", cp1))
		out, err := deps.VMSSSH(cfg, cp1, "sudo kubeadm token create --print-join-command")
		if err != nil {
			return err
		}
		joinCmd := strings.TrimSpace(out)
		if joinCmd == "" {
			return fmt.Errorf("empty kubeadm join command")
		}
		results := make(chan workerJoinResult, cfg.WorkerCount)
		for i := 0; i < cfg.WorkerCount; i++ {
			i := i
			ip := core.IncrementIPv4(cfg.WorkerIPStart, i)
			name := cluster.VMNameWorker(cfg.ClusterName, i+1)
			go func() { results <- joinWorker(deps, cfg, r, name, ip, joinCmd) }()
		}
		var firstErr error
		for i := 0; i < cfg.WorkerCount; i++ {
			if res := <-results; res.err != nil && firstErr == nil {
				firstErr = res.err
			}
		}
		return firstErr
	}
}

func joinWorker(deps Deps, cfg core.Config, r Reporter, name, ip, joinCmd string) workerJoinResult {
	r.StepEvent(fmt.Sprintf("  - joining %s (%s)...", name, ip))
	out, err := deps.VMSSSH(cfg, ip, "sudo "+joinCmd)
	if err != nil {
		for _, line := range TailNonEmptyLines(out, 6) {
			r.StepEvent(fmt.Sprintf("    [%s] %s", name, line))
		}
		return workerJoinResult{name, fmt.Errorf("worker %s join failed: %w", name, err)}
	}
	r.StepEvent(fmt.Sprintf("  - ✓ %s joined", name))
	return workerJoinResult{name, nil}
}

// joinOneControlPlane runs kubeadm join for a single additional control-plane.
func joinOneControlPlane(deps Deps, r Reporter, cfg core.Config, name, ip, fullJoin string) error {
	r.StepEvent(fmt.Sprintf("  - joining %s (%s)...", name, ip))
	joinDone := make(chan struct{})
	go func() {
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		elapsed := 20
		for {
			select {
			case <-joinDone:
				return
			case <-ticker.C:
				r.StepEvent(fmt.Sprintf("  - %s join still running (%ds)...", name, elapsed))
				elapsed += 20
			}
		}
	}()
	out, err := deps.VMSSSH(cfg, ip, "sudo "+fullJoin)
	close(joinDone)
	if err != nil {
		for _, line := range TailNonEmptyLines(out, 6) {
			r.StepEvent(fmt.Sprintf("    [%s] %s", name, line))
		}
		return fmt.Errorf("control-plane %s join failed: %w", name, err)
	}
	r.StepEvent(fmt.Sprintf("  - ✓ %s joined", name))
	return nil
}

// StepJoinControlPlanes joins additional control-plane nodes.
func StepJoinControlPlanes(deps Deps) func(context.Context, core.Config, proxmox.Client, Options, Reporter) error {
	return func(_ context.Context, cfg core.Config, _ proxmox.Client, _ Options, r Reporter) error {
		if cfg.CPCount <= 1 {
			r.StepEvent("  - single control-plane, skipping")
			return nil
		}
		cp1 := core.IncrementIPv4(cfg.CPIPStart, 0)
		r.StepEvent(fmt.Sprintf("  - fetching join command + cert key from cp1 (%s) in parallel", cp1))
		type strResult struct {
			val string
			err error
		}
		joinCh := make(chan strResult, 1)
		keyCh := make(chan strResult, 1)
		go func() {
			out, err := deps.VMSSSH(cfg, cp1, "sudo kubeadm token create --print-join-command")
			joinCh <- strResult{strings.TrimSpace(out), err}
		}()
		go func() {
			out, err := deps.VMSSSH(cfg, cp1, "sudo kubeadm init phase upload-certs --upload-certs | tail -n 1")
			keyCh <- strResult{strings.TrimSpace(out), err}
		}()
		joinRes := <-joinCh
		if joinRes.err != nil {
			return joinRes.err
		}
		joinCmd := joinRes.val
		if joinCmd == "" {
			return fmt.Errorf("empty kubeadm join command for control-planes")
		}
		keyRes := <-keyCh
		if keyRes.err != nil {
			return keyRes.err
		}
		certKey := keyRes.val
		if certKey == "" {
			return fmt.Errorf("empty certificate key from kubeadm upload-certs")
		}
		fullJoin := fmt.Sprintf("%s --control-plane --certificate-key %s", joinCmd, certKey)
		// Sequential CP joins — kubeadm docs explicitly warn against
		// parallel control-plane joins. etcd member additions aren't
		// concurrency-safe; the second peer often hits "Unauthorized" on
		// kubelet-start because the bootstrap token / RBAC propagation
		// races with the first join's etcd reconfiguration. The cost is
		// ~20s extra wall-clock per additional CP — fine compared to
		// rolling back the whole install on a flaky race.
		r.StepEvent(fmt.Sprintf("  - joining %d additional control-planes sequentially", cfg.CPCount-1))
		for i := 1; i < cfg.CPCount; i++ {
			ip := core.IncrementIPv4(cfg.CPIPStart, i)
			name := cluster.VMNameCP(cfg.ClusterName, i+1)
			if err := HardenControlPlane(deps, cfg, ip); err != nil {
				return fmt.Errorf("harden %s: %w", name, err)
			}
			if err := joinOneControlPlane(deps, r, cfg, name, ip, fullJoin); err != nil {
				return err
			}
		}
		return nil
	}
}

// approveCSRsFromOutput parses pending CSR names and approves each unseen one.
func approveCSRsFromOutput(deps Deps, cfg core.Config, cp1, out string, seen map[string]bool, approved, expected int, r Reporter) (newApproved int, pending bool) {
	newApproved = approved
	pending = strings.TrimSpace(out) != ""
	for _, name := range strings.Fields(out) {
		if seen[name] {
			continue
		}
		seen[name] = true
		if _, err := deps.VMSSSH(cfg, cp1,
			"sudo kubectl --kubeconfig /etc/kubernetes/admin.conf certificate approve "+name); err == nil {
			newApproved++
			r.StepEvent(fmt.Sprintf("  - approved CSR: %s (%d so far, %d nodes expected)", name, newApproved, expected))
		}
	}
	return newApproved, pending
}

// kubeletServingIssued counts kubelet-serving CSRs that are approved and
// issued in `kubectl get csr --no-headers` output.
// Counted per node (requestor system:node:<name>): a node that filed two CSRs still counts once.
func kubeletServingIssued(out string) int {
	nodes := map[string]bool{}
	for _, l := range SplitNonEmptyLines(out) {
		if !strings.Contains(l, "kubernetes.io/kubelet-serving") || !strings.Contains(l, "Approved") || !strings.Contains(l, "Issued") {
			continue
		}
		key := l
		for _, f := range strings.Fields(l) {
			if strings.HasPrefix(f, "system:node:") {
				key = f
				break
			}
		}
		nodes[key] = true
	}
	return len(nodes)
}

// StepApproveKubeletCSRs approves pending kubelet-serving CertificateSigningRequests.
// kubeadm runs with serverTLSBootstrap, so every node files one; without it
// `kubectl logs/exec/port-forward` and metrics-server fail with
// "remote error: tls: internal error". The kubelet often files it only after
// a minute or more, so keep polling until every node's certificate is issued
// (or the deadline passes) instead of giving up after a few empty polls.
func StepApproveKubeletCSRs(deps Deps) func(context.Context, core.Config, proxmox.Client, Options, Reporter) error {
	return func(_ context.Context, cfg core.Config, _ proxmox.Client, _ Options, r Reporter) error {
		cp1 := core.IncrementIPv4(cfg.CPIPStart, 0)
		expected := cfg.CPCount + cfg.WorkerCount
		start := time.Now()
		deadline := start.Add(150 * time.Second) // step timeout is 3m
		approved, issued, poll := 0, 0, 0
		seen := map[string]bool{}
		r.StepEvent(fmt.Sprintf("  - waiting for kubelet serving CSRs (expecting %d nodes)", expected))
		for time.Now().Before(deadline) {
			poll++
			out, err := deps.VMSSSH(cfg, cp1,
				"sudo kubectl --kubeconfig /etc/kubernetes/admin.conf get csr --no-headers 2>/dev/null | awk '/Pending/{print $1}'")
			if err == nil {
				approved, _ = approveCSRsFromOutput(deps, cfg, cp1, out, seen, approved, expected, r)
			}
			if all, err := deps.VMSSSH(cfg, cp1, "sudo kubectl --kubeconfig /etc/kubernetes/admin.conf get csr --no-headers 2>/dev/null"); err == nil {
				issued = kubeletServingIssued(all)
			}
			if issued >= expected {
				break
			}
			r.StepEvent(fmt.Sprintf("  - poll %d: %d/%d serving certificates issued, waiting… (%s elapsed)", poll, issued, expected, time.Since(start).Round(time.Second)))
			time.Sleep(8 * time.Second)
		}
		if issued >= expected {
			r.StepEvent(fmt.Sprintf("  - ✓ %d/%d kubelet serving certificate(s) issued (%d approved now)", issued, expected, approved))
		} else {
			r.StepEvent(fmt.Sprintf("  - WARN: only %d/%d kubelet serving certificates issued — they are approved again before each addon install", issued, expected))
		}
		return nil
	}
}

// countReadyNodes parses kubectl get nodes output and returns ready count and not-ready list.
func countReadyNodes(out string) (ready int, notReady []string) {
	for _, l := range SplitNonEmptyLines(out) {
		fields := strings.Fields(l)
		if len(fields) < 2 {
			continue
		}
		if strings.HasPrefix(fields[1], "Ready") {
			ready++
		} else {
			notReady = append(notReady, fmt.Sprintf("%s (%s)", fields[0], fields[1]))
		}
	}
	return ready, notReady
}

// StepWaitForAllNodesReady polls until all nodes are Ready.
func StepWaitForAllNodesReady(deps Deps) func(context.Context, core.Config, proxmox.Client, Options, Reporter) error {
	return func(ctx context.Context, cfg core.Config, _ proxmox.Client, _ Options, r Reporter) error {
		cp1 := core.IncrementIPv4(cfg.CPIPStart, 0)
		expected := cfg.CPCount + cfg.WorkerCount
		deadline := time.Now().Add(20 * time.Minute)
		for {
			if checkAllNodesReady(deps, cfg, r, cp1, expected) {
				spreadDNS(deps, cfg, r, cp1, expected)
				labelCiliumSecrets(deps, cfg, r, cp1)
				return nil
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("timeout waiting for nodes ready (expected %d)", expected)
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(4 * time.Second):
			}
		}
	}
}

// spreadDNS restarts CoreDNS once all nodes are there. Its pods were scheduled
// when the first control plane was alone, so without this they all stay there
// and the cluster has no DNS while that one node is down.
func spreadDNS(deps Deps, cfg core.Config, r Reporter, cp1 string, nodes int) {
	if nodes < 2 {
		return
	}
	if _, err := deps.VMSSSH(cfg, cp1, "kubectl -n kube-system rollout restart deployment/coredns"); err != nil {
		r.StepEvent(fmt.Sprintf("  warn: CoreDNS was not spread over the nodes: %v", err))
		return
	}
	r.StepEvent("  - spreading CoreDNS over the nodes")
}

// labelCiliumSecrets sets Pod Security for the namespace Cilium creates for
// itself, which exists only once its operator runs.
func labelCiliumSecrets(deps Deps, cfg core.Config, r Reporter, cp1 string) {
	const cmd = "if kubectl get namespace cilium-secrets >/dev/null 2>&1; then kubectl label namespace cilium-secrets pod-security.kubernetes.io/enforce=restricted --overwrite; fi"
	if _, err := deps.VMSSSH(cfg, cp1, cmd); err != nil {
		r.StepEvent(fmt.Sprintf("  warn: no Pod Security for cilium-secrets: %v", err))
	}
}

func checkAllNodesReady(deps Deps, cfg core.Config, r Reporter, cp1 string, expected int) bool {
	out, err := deps.VMSSSH(cfg, cp1, "kubectl get nodes --no-headers")
	if err != nil {
		return false
	}
	if len(SplitNonEmptyLines(out)) < expected {
		return false
	}
	ready, notReady := countReadyNodes(out)
	r.StepEvent(fmt.Sprintf("  - node readiness: %d/%d", ready, expected))
	if len(notReady) > 0 {
		r.StepEvent(fmt.Sprintf("  - not ready: %s", strings.Join(notReady, ", ")))
	}
	return ready >= expected
}

// StepApplyNodeMetadata applies labels and taints to all cluster nodes.
func StepApplyNodeMetadata(deps Deps) func(context.Context, core.Config, proxmox.Client, Options, Reporter) error {
	return func(_ context.Context, cfg core.Config, _ proxmox.Client, _ Options, r Reporter) error {
		cpLabels := ParseKeyValueCSV(cfg.CPLabels)
		cpTaints := ParseCSV(cfg.CPTaints)
		workerLabels := ParseKeyValueCSV(cfg.WorkerLabels)
		workerTaints := ParseCSV(cfg.WorkerTaints)
		if len(cpLabels) == 0 && len(cpTaints) == 0 && len(workerLabels) == 0 && len(workerTaints) == 0 {
			r.StepEvent("  - no labels or taints configured, skipping")
			return nil
		}
		allNodes := make([]struct {
			name   string
			labels map[string]string
			taints []string
		}, 0, cfg.CPCount+cfg.WorkerCount)
		for i := 0; i < cfg.CPCount; i++ {
			allNodes = append(allNodes, struct {
				name   string
				labels map[string]string
				taints []string
			}{cluster.VMNameCP(cfg.ClusterName, i+1), cpLabels, cpTaints})
		}
		for i := 0; i < cfg.WorkerCount; i++ {
			allNodes = append(allNodes, struct {
				name   string
				labels map[string]string
				taints []string
			}{cluster.VMNameWorker(cfg.ClusterName, i+1), workerLabels, workerTaints})
		}
		type metaResult struct {
			name string
			err  error
		}
		metaCh := make(chan metaResult, len(allNodes))
		for _, node := range allNodes {
			node := node
			go func() {
				r.StepEvent(fmt.Sprintf("  - applying labels/taints to %s (labels: %d, taints: %d)", node.name, len(node.labels), len(node.taints)))
				if err := ApplyNodeLabelsAndTaints(deps, cfg, node.name, node.labels, node.taints); err != nil {
					metaCh <- metaResult{node.name, err}
					return
				}
				r.StepEvent(fmt.Sprintf("  - ✓ %s metadata applied", node.name))
				metaCh <- metaResult{node.name, nil}
			}()
		}
		var firstErr error
		for range allNodes {
			if res := <-metaCh; res.err != nil && firstErr == nil {
				firstErr = res.err
			}
		}
		return firstErr
	}
}

var kubeconfigServerLine = regexp.MustCompile(`(server:\s*https://)[^:\s]+(:6443)`)

// kubeconfigServer points a kubeconfig at another address of the API server.
func kubeconfigServer(raw []byte, host string) []byte {
	return kubeconfigServerLine.ReplaceAll(raw, []byte("${1}"+host+"${2}"))
}

// kubeconfigForHost is the copy for the Proxmox host itself: the port forward
// does not apply there, but it reaches the VMs directly.
func kubeconfigForHost(cfg core.Config, raw []byte) []byte {
	if !sshpkg.ViaHost(cfg) {
		return raw
	}
	return kubeconfigServer(raw, hetznerAPIIP(cfg))
}

// StepFetchKubeconfig fetches the kubeconfig from cp1 and writes it locally.
func StepFetchKubeconfig(deps Deps) func(context.Context, core.Config, proxmox.Client, Options, Reporter) error {
	return func(_ context.Context, cfg core.Config, _ proxmox.Client, _ Options, r Reporter) error {
		cp1 := core.IncrementIPv4(cfg.CPIPStart, 0)
		r.StepEvent(fmt.Sprintf("  - fetching kubeconfig from cp1 (%s)", cp1))
		out, err := deps.VMSSSH(cfg, cp1, "sudo base64 /etc/kubernetes/admin.conf | tr -d '\\n'")
		if err != nil {
			return err
		}
		r.StepEvent("  - decoding and writing kubeconfig")
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(out))
		if err != nil {
			r.StepEvent(fmt.Sprintf("  - raw output (first 120 chars): %.120s", out))
			return fmt.Errorf("decode kubeconfig: %w", err)
		}
		if sshpkg.ViaHost(cfg) {
			// From outside, the API server answers on the host's public address (port forward).
			raw = kubeconfigServer(raw, strings.TrimSpace(cfg.EnvString("HETZNER_PUBLIC_IP")))
		}
		target := core.ExpandHome(strings.TrimSpace(cfg.KubeconfigPath))
		if target == "" {
			return fmt.Errorf("empty kubeconfig path")
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(target, raw, 0o600); err != nil {
			return err
		}
		r.StepEvent(fmt.Sprintf("  - ✓ kubeconfig written to %s", target))
		return nil
	}
}

// StepSetupKubectlOnProxmox installs kubectl on the Proxmox host and uploads
// the kubeconfig.
func StepSetupKubectlOnProxmox(deps Deps) func(context.Context, core.Config, proxmox.Client, Options, Reporter) error {
	return func(_ context.Context, cfg core.Config, _ proxmox.Client, _ Options, r Reporter) error {
		r.StepEvent("  - checking kubectl on Proxmox host")
		out, _ := deps.PveSSH(cfg, "command -v kubectl 2>/dev/null && kubectl version --client --short 2>/dev/null | head -1 || echo __MISSING__")
		if strings.Contains(out, "__MISSING__") {
			r.StepEvent("  - kubectl not found — installing latest stable on Proxmox host")
			installCmd := `set -e
LATEST=$(curl -fsSL https://dl.k8s.io/release/stable.txt)
ARCH=$(dpkg --print-architecture 2>/dev/null || echo amd64)
curl -fsSLo /usr/local/bin/kubectl "https://dl.k8s.io/release/${LATEST}/bin/linux/${ARCH}/kubectl"
chmod +x /usr/local/bin/kubectl
kubectl version --client --short 2>/dev/null || kubectl version --client`
			if installOut, err := deps.PveSSH(cfg, installCmd); err != nil {
				r.StepEvent(fmt.Sprintf("  warn: kubectl install failed: %v\n%s", err, strings.TrimSpace(installOut)))
			} else {
				r.StepEvent(fmt.Sprintf("  - ✓ kubectl installed: %s", strings.TrimSpace(installOut)))
			}
		} else {
			r.StepEvent(fmt.Sprintf("  - ✓ kubectl already present: %s", strings.TrimSpace(strings.Split(out, "\n")[0])))
		}

		kubeconfigPath := core.ExpandHome(strings.TrimSpace(cfg.KubeconfigPath))
		r.StepEvent("  - uploading kubeconfig to Proxmox host")
		raw, err := os.ReadFile(kubeconfigPath)
		if err != nil {
			return fmt.Errorf("read local kubeconfig %s: %w", kubeconfigPath, err)
		}
		raw = kubeconfigForHost(cfg, raw)
		target := fmt.Sprintf("/root/.kube/config-%s", cfg.ClusterName)
		b64 := base64.StdEncoding.EncodeToString(raw)
		cmd := fmt.Sprintf(
			"mkdir -p /root/.kube && echo '%s' | base64 -d > %s && chmod 600 %s",
			b64, ShellEscape(target), ShellEscape(target),
		)
		if _, err := deps.PveSSH(cfg, cmd); err != nil {
			return err
		}
		r.StepEvent(fmt.Sprintf("  - ✓ kubeconfig uploaded to Proxmox: %s", target))

		defaultKubecfg := "/root/.kube/config"
		defaultCmd := fmt.Sprintf(
			`cp %s %s && chmod 600 %s`,
			ShellEscape(target), ShellEscape(defaultKubecfg), ShellEscape(defaultKubecfg),
		)
		if _, err := deps.PveSSH(cfg, defaultCmd); err != nil {
			r.StepEvent(fmt.Sprintf("  warn: could not write default kubeconfig: %v", err))
		} else {
			r.StepEvent(fmt.Sprintf("  - ✓ kubeconfig written to %s", defaultKubecfg))
		}

		sentinel := fmt.Sprintf("# pkgo-kubeconfig-%s", cfg.ClusterName)
		bashrcLine := fmt.Sprintf(`export KUBECONFIG="${KUBECONFIG:+$KUBECONFIG:}%s"`, target)
		bashrcCmd := fmt.Sprintf(
			`grep -qF %s /root/.bashrc || printf '\n%s\n%s\n' >> /root/.bashrc`,
			ShellEscape(sentinel), sentinel, bashrcLine,
		)
		if _, err := deps.PveSSH(cfg, bashrcCmd); err != nil {
			r.StepEvent(fmt.Sprintf("  warn: could not update /root/.bashrc on Proxmox: %v", err))
		} else {
			r.StepEvent("  - ✓ KUBECONFIG added to /root/.bashrc on Proxmox")
			r.StepEvent("  - run 'source ~/.bashrc' or open a new shell to activate")
		}

		return nil
	}
}

// StepInstallHelmOnProxmox installs Helm on the Proxmox host if missing.
func StepInstallHelmOnProxmox(deps Deps) func(context.Context, core.Config, proxmox.Client, Options, Reporter) error {
	return func(_ context.Context, cfg core.Config, _ proxmox.Client, _ Options, r Reporter) error {
		out, _ := deps.PveSSH(cfg, "command -v helm 2>/dev/null && helm version --short 2>/dev/null || echo __MISSING__")
		if !strings.Contains(out, "__MISSING__") {
			r.StepEvent(fmt.Sprintf("  - ✓ Helm already present: %s", strings.TrimSpace(strings.Split(out, "\n")[0])))
			return nil
		}

		r.StepEvent("  - Helm not found — installing on Proxmox host")
		installCmd := `set -e
curl -fsSL https://raw.githubusercontent.com/helm/helm/main/scripts/get-helm-3 | bash
helm version --short`
		installOut, err := deps.PveSSH(cfg, installCmd)
		if err != nil {
			return fmt.Errorf("helm install on Proxmox failed: %w\n%s", err, strings.TrimSpace(installOut))
		}
		r.StepEvent(fmt.Sprintf("  - ✓ Helm installed: %s", strings.TrimSpace(installOut)))
		return nil
	}
}

// StepWriteInventory writes the cluster inventory YAML file.
func StepWriteInventory(deps Deps) func(context.Context, core.Config, proxmox.Client, Options, Reporter) error {
	return func(_ context.Context, cfg core.Config, _ proxmox.Client, _ Options, r Reporter) error {
		r.StepEvent("  - writing cluster inventory")
		if err := os.MkdirAll(cfg.LogDir, 0o700); err != nil {
			return err
		}
		path := filepath.Join(cfg.LogDir, fmt.Sprintf("%s-inventory.yaml", cfg.ClusterName))
		created := time.Now().Format(time.RFC3339)
		apiHost := core.IncrementIPv4(cfg.CPIPStart, 0)
		if cfg.LBEnabled && cfg.CPCount > 1 && strings.TrimSpace(cfg.LBVIP) != "" {
			apiHost = strings.TrimSpace(cfg.LBVIP)
		}
		addonKeys := []string{
			"ADDON_METRICS_SERVER", "ADDON_TRAEFIK", "ADDON_CERT_MANAGER",
			"ADDON_ARGOCD", "ADDON_LONGHORN", "ADDON_METALLB",
			"ADDON_EXTERNAL_DNS", "ADDON_VELERO", "ADDON_HEADLAMP", "ADDON_VAULTWARDEN",
			"ADDON_MONITORING", "ADDON_AUTHENTIK", "ADDON_FALCO",
			"ADDON_UPTIME_KUMA", "ADDON_TAILSCALE", "ADDON_KYVERNO",
			"ADDON_HARBOR", "ADDON_VAULT", "ADDON_EXTERNAL_SECRETS", "ADDON_GITEA",
			"ADDON_WOODPECKER", "ADDON_RENOVATE", "ADDON_FLUX", "ADDON_MOBILE",
		}
		var b strings.Builder
		fmt.Fprintf(&b, "# Kubernetes Cluster Inventory: %s\n", cfg.ClusterName)
		fmt.Fprintf(&b, "# Created: %s\n", created)
		fmt.Fprintln(&b, "cluster:")
		fmt.Fprintf(&b, "  name: %s\n", cfg.ClusterName)
		fmt.Fprintf(&b, "  kubernetes_version: latest stable (auto-detected at template build)\n")
		fmt.Fprintf(&b, "  cni: %s\n", cfg.CNIPlugin)
		fmt.Fprintf(&b, "  kubeconfig: %s\n", core.ExpandHome(cfg.KubeconfigPath))
		fmt.Fprintf(&b, "  api_endpoint: %s:6443\n", apiHost)
		fmt.Fprintf(&b, "  cp_ips: [%s]\n", CollectIPsCSV(cfg.CPIPStart, cfg.CPCount))
		fmt.Fprintf(&b, "  worker_ips: [%s]\n", CollectIPsCSV(cfg.WorkerIPStart, cfg.WorkerCount))
		fmt.Fprintln(&b)
		fmt.Fprintln(&b, "control_planes:")
		for i := 0; i < cfg.CPCount; i++ {
			fmt.Fprintf(&b, "  - name: %s-cp-%d\n", cfg.ClusterName, i+1)
			fmt.Fprintf(&b, "    ip: %s\n", core.IncrementIPv4(cfg.CPIPStart, i))
			fmt.Fprintf(&b, "    vmid: %d\n", cfg.CPVMIDStart+i)
			fmt.Fprintf(&b, "    cores: %d\n", cfg.CPCores)
			fmt.Fprintf(&b, "    memory_mb: %d\n", cfg.CPMemory)
			fmt.Fprintf(&b, "    disk: %s\n", cfg.CPDisk)
		}
		fmt.Fprintln(&b)
		fmt.Fprintln(&b, "workers:")
		for i := 0; i < cfg.WorkerCount; i++ {
			fmt.Fprintf(&b, "  - name: %s-worker-%d\n", cfg.ClusterName, i+1)
			fmt.Fprintf(&b, "    ip: %s\n", core.IncrementIPv4(cfg.WorkerIPStart, i))
			fmt.Fprintf(&b, "    vmid: %d\n", cfg.WorkerVMIDStart+i)
			fmt.Fprintf(&b, "    cores: %d\n", cfg.WorkerCores)
			fmt.Fprintf(&b, "    memory_mb: %d\n", cfg.WorkerMemory)
			fmt.Fprintf(&b, "    disk: %s\n", cfg.WorkerDisk)
		}
		if cfg.LBEnabled && cfg.CPCount > 1 {
			fmt.Fprintln(&b)
			fmt.Fprintln(&b, "load_balancer:")
			fmt.Fprintf(&b, "  name: %s-lb\n", cfg.ClusterName)
			fmt.Fprintf(&b, "  ip: %s\n", cfg.LBIP)
			fmt.Fprintf(&b, "  vip: %s\n", cfg.LBVIP)
			fmt.Fprintf(&b, "  vmid: %d\n", cfg.LBVMID)
		}
		fmt.Fprintln(&b)
		fmt.Fprintln(&b, "proxmox:")
		fmt.Fprintf(&b, "  host: %s\n", cfg.ProxmoxHost)
		fmt.Fprintf(&b, "  node: %s\n", cfg.ProxmoxNode)
		fmt.Fprintf(&b, "  storage: %s\n", cfg.ProxmoxStorage)
		fmt.Fprintf(&b, "  bridge: %s\n", strings.TrimSpace(cfg.EnvString("PROXMOX_BRIDGE")))
		fmt.Fprintf(&b, "  template_vmid: %d\n", cfg.TemplateVMID)
		fmt.Fprintln(&b)
		fmt.Fprintln(&b, "addons:")
		for _, k := range addonKeys {
			name := strings.ToLower(strings.TrimPrefix(k, "ADDON_"))
			name = strings.ReplaceAll(name, "_", "-")
			fmt.Fprintf(&b, "  %s: %s\n", name, AddonEnabled(cfg, k))
		}
		if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
			return err
		}
		r.StepEvent(fmt.Sprintf("  - ✓ inventory written: %s", path))
		return nil
	}
}
