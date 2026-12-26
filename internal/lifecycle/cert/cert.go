// Package cert manages kubeadm certificate rotation for cluster control planes.
package cert

import (
	"context"
	_ "embed"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/MarcelSchindel/proxkube/internal/cluster/ready"
	"github.com/MarcelSchindel/proxkube/internal/core"
	kctl "github.com/MarcelSchindel/proxkube/internal/kubectl"
	sshpkg "github.com/MarcelSchindel/proxkube/internal/ssh"
)

// ReadyScript waits on a control plane until that one works again.
var ReadyScript = core.UnixLines(readyFile)

var restartScript = core.UnixLines(restartFile)

//go:embed scripts/ready.sh
var readyFile string

//go:embed scripts/restart.sh
var restartFile string

const restartScriptPath = "/usr/local/bin/proxkube-cert-restart.sh"

// replaced by tests
var (
	vm  = sshpkg.VM
	pve = sshpkg.Run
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

// Rotate renews every kubeadm-managed certificate on every CP then restarts
// the control plane there, so that the new ones are used. The next CP follows
// only when this one works again, else etcd would lose its majority.
func Rotate(cfg core.Config, onLine func(string)) error {
	if cfg.CPCount < 1 {
		return fmt.Errorf("CP_COUNT must be ≥ 1 (got %d)", cfg.CPCount)
	}
	onLine("→ Checking that every control plane works…")
	for i := range cfg.CPCount {
		if err := waitControlPlane(cfg, core.IncrementIPv4(cfg.CPIPStart, i), 5); err != nil {
			return fmt.Errorf("nothing was changed, cp-%d is not healthy: %w", i+1, err)
		}
	}
	for i := range cfg.CPCount {
		ip := core.IncrementIPv4(cfg.CPIPStart, i)
		onLine("")
		onLine(fmt.Sprintf("═══ cp-%d (%s) ═══", i+1, ip))
		if err := rotateOne(cfg, ip, onLine); err != nil {
			return fmt.Errorf("cp-%d (%s): %w", i+1, ip, err)
		}
	}

	onLine("")
	onLine("✓ Certificates renewed on all control planes.")
	if err := refreshKubeconfigs(cfg, onLine); err != nil {
		onLine("  ⚠ The kubeconfig keeps its old certificate, it is valid until its own expiry: " + err.Error())
	}

	bouncePostRotation(cfg, onLine)
	return nil
}

func rotateOne(cfg core.Config, ip string, onLine func(string)) error {
	onLine("→ kubeadm certs renew all")
	out, err := vm(cfg, ip, "sudo kubeadm certs renew all 2>&1")
	for _, l := range strings.Split(out, "\n") {
		// only the first control plane has a super-admin.conf
		if strings.TrimSpace(l) != "" && !strings.Contains(l, "MISSING! certificate embedded in the kubeconfig file for the super-admin") {
			onLine("  " + l)
		}
	}
	if err != nil {
		return fmt.Errorf("kubeadm certs renew: %w", err)
	}
	onLine("→ Restarting the control plane…")
	b64 := base64.StdEncoding.EncodeToString([]byte(restartScript))
	if out, err := vm(cfg, ip, fmt.Sprintf("echo '%s' | base64 -d | sudo tee %s >/dev/null && sudo bash %s 2>&1", b64, restartScriptPath, restartScriptPath)); err != nil {
		return fmt.Errorf("restart: %w: %s", err, strings.TrimSpace(out))
	}
	onLine("→ Waiting until this control plane works again…")
	if err := WaitControlPlane(cfg, ip); err != nil {
		return err
	}
	onLine("  ✓ API server and etcd healthy")
	return nil
}

// WaitControlPlane waits up to five minutes until the API server and the etcd
// of one control plane work again.
func WaitControlPlane(cfg core.Config, ip string) error { return waitControlPlane(cfg, ip, 150) }

func waitControlPlane(cfg core.Config, ip string, tries int) error {
	out, err := vm(cfg, ip, core.BashCommand(fmt.Sprintf("PROXKUBE_WAIT=%d\n%s", tries, ReadyScript)))
	if err != nil {
		return fmt.Errorf("%s: %w: %s", ip, err, strings.TrimSpace(out))
	}
	return nil
}

// refreshKubeconfigs puts the renewed admin certificate into the kubeconfigs
// on this computer and on the Proxmox host. The old one stays valid, but only
// until the date it had before.
func refreshKubeconfigs(cfg core.Config, onLine func(string)) error {
	cp1 := core.IncrementIPv4(cfg.CPIPStart, 0)
	fresh, err := vm(cfg, cp1, "sudo cat /etc/kubernetes/admin.conf")
	if err != nil {
		return err
	}
	local := filepath.FromSlash(core.ExpandHome(strings.TrimSpace(cfg.KubeconfigPath)))
	old, err := os.ReadFile(local)
	if err != nil {
		return err
	}
	updated, err := withClientCert(string(old), fresh)
	if err != nil {
		return fmt.Errorf("%s: %w", local, err)
	}
	if err := os.WriteFile(local, []byte(updated), 0o600); err != nil {
		return err
	}
	onLine("  ✓ kubeconfig updated: " + local)

	for _, f := range []string{"/root/.kube/config-" + cfg.ClusterName, "/root/.kube/config"} {
		old, err := pve(cfg, "cat "+shellEscape(f)+" 2>/dev/null")
		if err != nil {
			continue // not there
		}
		updated, err := withClientCert(old, fresh)
		if err != nil {
			continue // another cluster, or none of ours
		}
		b64 := base64.StdEncoding.EncodeToString([]byte(updated))
		if _, err := pve(cfg, fmt.Sprintf("echo '%s' | base64 -d > %s", b64, shellEscape(f))); err != nil {
			return fmt.Errorf("%s on the Proxmox host: %w", f, err)
		}
	}
	return nil
}

var (
	clientCert = regexp.MustCompile(`(?m)^(\s*client-certificate-data:\s*)(\S+)`)
	clientKey  = regexp.MustCompile(`(?m)^(\s*client-key-data:\s*)(\S+)`)
	clusterCA  = regexp.MustCompile(`(?m)^\s*certificate-authority-data:\s*(\S+)`)
)

// withClientCert replaces the client certificate in a kubeconfig of the same
// cluster (same CA) and leaves the rest, such as the server address.
func withClientCert(old, fresh string) (string, error) {
	oldCA, newCA := clusterCA.FindAllStringSubmatch(old, -1), clusterCA.FindStringSubmatch(fresh)
	if len(oldCA) != 1 || newCA == nil || oldCA[0][1] != newCA[1] {
		return "", fmt.Errorf("not a kubeconfig of this cluster alone")
	}
	for _, re := range []*regexp.Regexp{clientCert, clientKey} {
		f := re.FindStringSubmatch(fresh)
		if f == nil || len(re.FindAllString(old, -1)) != 1 {
			return "", fmt.Errorf("no single client certificate in it")
		}
		old = re.ReplaceAllString(old, "${1}"+f[2])
	}
	return old, nil
}

func shellEscape(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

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
	var restarted []BounceTarget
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
		restarted = append(restarted, t)
	}
	waitRestarted(cfg, restarted, onLine)
	checkVolumes(cfg, onLine)
}

// waitRestarted waits until the restarted controllers run again.
func waitRestarted(cfg core.Config, restarted []BounceTarget, onLine func(string)) {
	if len(restarted) == 0 {
		return
	}
	onLine("→ Waiting until they run again…")
	for _, t := range restarted {
		if out, err := kctl.RunTimeout(cfg, 5*time.Minute, "-n", t.NS, "rollout", "status", t.Kind+"/"+t.Name, "--timeout=4m"); err != nil {
			onLine("  ⚠ " + t.NS + "/" + t.Kind + "/" + t.Name + " is not ready yet: " + strings.TrimSpace(out))
			continue
		}
		onLine("  ✓ " + t.NS + "/" + t.Kind + "/" + t.Name)
	}
}

// checkVolumes waits until Longhorn has all copies again after its managers
// were restarted. Its instance managers are left alone: they do not talk to the
// API server, and restarting them would detach the volumes of running apps.
func checkVolumes(cfg core.Config, onLine func(string)) {
	run := func(args ...string) (string, error) { return kctl.Run(cfg, args...) }
	if vols, err := ready.Volumes(run); err == nil && len(vols) == 0 {
		return // no Longhorn, or nothing on it
	}
	onLine("")
	onLine("→ Checking the Longhorn volumes…")
	if bad := waitVolumesHealthy(run, 5*time.Minute, 20*time.Second, 5*time.Second, onLine); bad != "" {
		onLine("  ⚠ these volumes do not have all their copies yet: " + bad)
		return
	}
	onLine("  ✓ all volumes have all their copies")
}

// waitVolumesHealthy waits until all volumes in use have had all their copies
// for settle without a break: the state is old for a moment after the managers
// start. It returns the volumes that are still incomplete.
func waitVolumesHealthy(run ready.Kubectl, timeout, settle, tick time.Duration, onLine func(string)) string {
	said := ""
	var good time.Time
	for deadline := time.Now().Add(timeout); ; time.Sleep(tick) {
		vols, err := ready.Volumes(run)
		bad := strings.Join(ready.Incomplete(vols), ", ")
		if err != nil {
			bad = "unknown (" + err.Error() + ")"
		}
		switch {
		case bad != "":
			good = time.Time{}
		case good.IsZero():
			good = time.Now()
		}
		if bad == "" && time.Since(good) >= settle || time.Now().After(deadline) {
			return bad
		}
		if bad != "" && bad != said {
			onLine("  … waiting for all copies of: " + bad)
			said = bad
		}
	}
}
