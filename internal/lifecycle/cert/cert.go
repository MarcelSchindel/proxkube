// Package cert manages kubeadm certificate rotation for cluster control planes.
package cert

import (
	"context"
	"fmt"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/MarcelSchindel/proxkube/internal/core"
	kctl "github.com/MarcelSchindel/proxkube/internal/kubectl"
	sshpkg "github.com/MarcelSchindel/proxkube/internal/ssh"
)

// ExpirySnapshot holds the parsed "kubeadm certs check-expiration" output for
// one control-plane node.
type ExpirySnapshot struct {
	CP     string   // control-plane IP
	Days   int      // minimum days-remaining across all certs (-1 if unknown)
	Raw    []string // raw output lines
	HasErr bool
	Err    string
}

// BounceTarget names a workload to restart after cert rotation.
type BounceTarget struct {
	NS   string
	Kind string // "deployment" or "daemonset"
	Name string
}

// BounceTargets lists workloads whose long-lived API-server watches tend to
// stall after the control plane is bounced for cert rotation.
var BounceTargets = []BounceTarget{
	{"longhorn-system", "deployment", "csi-attacher"},
	{"longhorn-system", "deployment", "csi-provisioner"},
	{"longhorn-system", "deployment", "csi-resizer"},
	{"longhorn-system", "deployment", "csi-snapshotter"},
	{"longhorn-system", "daemonset", "longhorn-manager"},
	{"longhorn-system", "daemonset", "longhorn-csi-plugin"},
	{"cert-manager", "deployment", "cert-manager"},
	{"cert-manager", "deployment", "cert-manager-webhook"},
	{"cert-manager", "deployment", "cert-manager-cainjector"},
	{"kyverno", "deployment", "kyverno-admission-controller"},
	{"kyverno", "deployment", "kyverno-background-controller"},
	{"kyverno", "deployment", "kyverno-cleanup-controller"},
	{"kyverno", "deployment", "kyverno-reports-controller"},
}

// GatherExpirySnapshot runs `kubeadm certs check-expiration` on every CP and
// returns one ExpirySnapshot per node.
func GatherExpirySnapshot(cfg core.Config) ([]ExpirySnapshot, error) {
	var out []ExpirySnapshot
	for i := 0; i < cfg.CPCount; i++ {
		ip := core.IncrementIPv4(cfg.CPIPStart, i)
		s := ExpirySnapshot{CP: ip, Days: -1}
		raw, err := sshpkg.VM(cfg, ip, "sudo kubeadm certs check-expiration 2>&1 || true")
		if err != nil {
			s.HasErr = true
			s.Err = err.Error()
			out = append(out, s)
			continue
		}
		s.Raw = strings.Split(strings.TrimRight(raw, "\n"), "\n")
		s.Days = MinDaysInCheckExpiration(s.Raw)
		out = append(out, s)
	}
	return out, nil
}

// MinDaysInCheckExpiration parses lines like:
//
//	apiserver    Nov 03, 2025 10:12 UTC   364d
//
// and returns the smallest days-remaining found. Returns -1 if nothing parsed.
func MinDaysInCheckExpiration(lines []string) int {
	minVal := -1
	for _, l := range lines {
		for _, f := range strings.Fields(l) {
			if !strings.HasSuffix(f, "d") || len(f) < 2 {
				continue
			}
			var n int
			if _, err := fmt.Sscanf(strings.TrimSuffix(f, "d"), "%d", &n); err != nil {
				continue
			}
			if minVal == -1 || n < minVal {
				minVal = n
			}
		}
	}
	return minVal
}

// Rotate renews every kubeadm-managed certificate on every CP then bounces the
// control-plane static pods so the new material is picked up. Calls onLine for
// live progress output.
func Rotate(cfg core.Config, onLine func(string)) error {
	if cfg.CPCount < 1 {
		return fmt.Errorf("CP_COUNT must be ≥ 1 (got %d)", cfg.CPCount)
	}

	for i := 0; i < cfg.CPCount; i++ {
		ip := core.IncrementIPv4(cfg.CPIPStart, i)
		onLine("")
		onLine(fmt.Sprintf("═══ cp-%d (%s) ═══", i+1, ip))

		onLine("→ kubeadm certs renew all")
		out, err := sshpkg.VM(cfg, ip, "sudo kubeadm certs renew all 2>&1")
		for _, l := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
			if l != "" {
				onLine("  " + l)
			}
		}
		if err != nil {
			return fmt.Errorf("cp-%d (%s): kubeadm certs renew: %w", i+1, ip, err)
		}

		onLine("→ Restarting control-plane static pods…")
		restart := "" +
			"set -e; " +
			"cd /etc/kubernetes/manifests; " +
			"ts=$(date -u +%Y%m%d-%H%M%S); " +
			"tmp=/tmp/proxkube-cert-rotate-${ts}; " +
			"sudo mkdir -p ${tmp}; " +
			"sudo mv *.yaml ${tmp}/; " +
			"sleep 10; " +
			"sudo mv ${tmp}/*.yaml /etc/kubernetes/manifests/; " +
			"sudo rmdir ${tmp} 2>/dev/null || true; " +
			"echo pods-bounced"
		if out, err := sshpkg.VM(cfg, ip, restart); err != nil {
			return fmt.Errorf("cp-%d (%s): static pod restart: %w\n%s", i+1, ip, err, out)
		}

		onLine("→ Restarting kubelet…")
		if _, err := sshpkg.VM(cfg, ip, "sudo systemctl restart kubelet"); err != nil {
			return fmt.Errorf("cp-%d (%s): restart kubelet: %w", i+1, ip, err)
		}

		onLine("→ Waiting for API server /healthz…")
		if err := WaitAPIServerHealthy(cfg, 120*time.Second); err != nil {
			return fmt.Errorf("cp-%d (%s): API server did not return to healthy: %w", i+1, ip, err)
		}
		onLine("  ✓ API server healthy")
	}

	onLine("")
	onLine("✓ Certificates renewed on all control planes.")
	onLine("  Note: any kubeconfig copied off the CP (admin.conf on your workstation)")
	onLine("  is now stale if the client cert was embedded — re-copy /etc/kubernetes/admin.conf.")

	bouncePostRotation(cfg, onLine)
	return nil
}

// RunCLI is the non-TUI entry point: prints check-expiration, asks for
// confirmation unless confirmed=true, then runs rotation with line-by-line output.
func RunCLI(cfg core.Config, confirmed bool) error {
	snaps, _ := GatherExpirySnapshot(cfg)
	for _, s := range snaps {
		fmt.Printf("── %s ──\n", s.CP)
		if s.HasErr {
			fmt.Printf("  error: %s\n", s.Err)
			continue
		}
		if s.Days >= 0 {
			fmt.Printf("  soonest expiry: %dd\n", s.Days)
		}
	}
	if !confirmed {
		fmt.Println()
		fmt.Println("⚠  About to RENEW all kubeadm-managed certificates.")
		fmt.Println("   Control plane will be briefly unavailable (~10-20s per CP).")
		fmt.Print("   Type 'yes' to continue: ")
		var answer string
		_, _ = fmt.Scanln(&answer)
		if strings.TrimSpace(strings.ToLower(answer)) != "yes" {
			fmt.Println("Aborted.")
			return nil
		}
	}
	return Rotate(cfg, func(l string) { fmt.Println(l) })
}

func bouncePostRotation(cfg core.Config, onLine func(string)) {
	onLine("")
	onLine("→ Restarting CSI controllers and admission webhooks…")
	onLine("  (their API-server watches can stall after the apiserver bounce)")
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		onLine("  ✗ k8s client: " + err.Error())
		return
	}
	for _, t := range BounceTargets {
		ref := t.Kind + "/" + t.Name
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		var exists bool
		switch t.Kind {
		case "deployment":
			_, gerr := client.AppsV1().Deployments(t.NS).Get(ctx, t.Name, metav1.GetOptions{})
			exists = gerr == nil
		case "daemonset":
			_, gerr := client.AppsV1().DaemonSets(t.NS).Get(ctx, t.Name, metav1.GetOptions{})
			exists = gerr == nil
		}
		cancel()
		if !exists {
			continue
		}
		if out, err := kctl.Run(cfg, "-n", t.NS, "rollout", "restart", ref); err != nil {
			onLine("  ✗ " + t.NS + "/" + ref + ": " + strings.TrimSpace(out))
			continue
		}
		onLine("  ✓ " + t.NS + "/" + ref)
	}
	bounceLonghornInstanceManagers(cfg, onLine)
}

func bounceLonghornInstanceManagers(cfg core.Config, onLine func(string)) {
	onLine("")
	onLine("→ Bouncing longhorn instance-manager pods (node-by-node)…")
	onLine("  (their engine/replica gRPC state gets stale after rotation —")
	onLine("   brief I/O pause per node while the IM restarts)")

	client, err := core.NewK8sClient(cfg)
	if err != nil {
		onLine("  ○ skipped (k8s client: " + err.Error() + ")")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	pods, err := client.CoreV1().Pods("longhorn-system").List(ctx, metav1.ListOptions{
		LabelSelector: "longhorn.io/component=instance-manager",
	})
	cancel()
	if err != nil {
		onLine("  ○ skipped (no longhorn-system / failed to list IM pods)")
		return
	}
	if len(pods.Items) == 0 {
		onLine("  ○ no instance-manager pods present — skipping")
		return
	}

	for _, p := range pods.Items {
		pod, node := p.Name, p.Spec.NodeName
		if pod == "" || node == "" {
			continue
		}
		onLine(fmt.Sprintf("  → %s (on %s)", pod, node))

		delCtx, delCancel := context.WithTimeout(context.Background(), 15*time.Second)
		derr := client.CoreV1().Pods("longhorn-system").Delete(delCtx, pod, metav1.DeleteOptions{})
		delCancel()
		if derr != nil {
			onLine("    ✗ delete failed: " + derr.Error())
			continue
		}

		if waitLonghornIMReady(cfg, node, pod, 120*time.Second) {
			onLine("    ✓ replacement IM ready on " + node)
		} else {
			onLine("    ⚠ timed out waiting for replacement IM on " + node)
		}
	}
}

func waitLonghornIMReady(cfg core.Config, node, oldName string, timeout time.Duration) bool {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return false
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		pods, err := client.CoreV1().Pods("longhorn-system").List(ctx, metav1.ListOptions{
			LabelSelector: "longhorn.io/component=instance-manager",
			FieldSelector: "spec.nodeName=" + node,
		})
		cancel()
		if err == nil {
			for _, p := range pods.Items {
				if p.Name == oldName || p.Status.Phase != "Running" {
					continue
				}
				if len(p.Status.ContainerStatuses) > 0 && p.Status.ContainerStatuses[0].Ready {
					return true
				}
			}
		}
		time.Sleep(3 * time.Second)
	}
	return false
}

// WaitAPIServerHealthy polls kubectl get --raw /healthz until it returns OK or
// the deadline expires.
func WaitAPIServerHealthy(cfg core.Config, timeout time.Duration) error {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(timeout)
	var lastErr error
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		raw, perr := client.Discovery().RESTClient().Get().AbsPath("/healthz").DoRaw(ctx)
		cancel()
		if perr == nil && strings.TrimSpace(string(raw)) == "ok" {
			return nil
		}
		lastErr = perr
		time.Sleep(3 * time.Second)
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("last probe did not return 'ok'")
	}
	return lastErr
}
