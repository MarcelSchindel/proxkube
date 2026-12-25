// Package info implements the "cluster-info" display logic: node counts,
// CNI detection, addon detection, etcd backup summary and cert-expiry line.
package info

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

// KnownAddons is the ordered list of addon names checked during detection.
var KnownAddons = []string{
	"metrics-server",
	"metallb", "traefik", "cert-manager", "external-dns", "argocd", "longhorn",
	"vaultwarden", "headlamp", "monitoring", "falco", "authentik",
	"velero", "uptime-kuma", "tailscale", "kyverno", "harbor",
	"vault", "external-secrets", "gitea", "woodpecker", "renovate", "flux", "mobile",
}

// Deps holds the callbacks from cmd/proxkube that internal/cluster/info cannot
// import directly (they depend on unexported helpers in the main package).
type Deps struct {
	// AddonHelmInfo returns (release, namespace, true) for Helm-based addons.
	AddonHelmInfo func(name string) (release, ns string, ok bool)

	// NodeRole returns "control-plane" or "worker" for a node.
	NodeRole func(n corev1.Node) string

	// NodeReadyStatus returns "Ready" or a not-ready reason for a node.
	NodeReadyStatus func(n corev1.Node) string

	// ClusterServerVersion returns the Kubernetes server version string.
	ClusterServerVersion func(cfg core.Config, cp1IP string) string

	// K8sAPIServerCertExpiry returns days until the nearest cert expiry.
	K8sAPIServerCertExpiry func(cfg core.Config) (days int, subject string, ok bool)

	// NewK8sClient creates a Kubernetes clientset from the config.
	NewK8sClient func(cfg core.Config) (*kubernetes.Clientset, error)
}

// Run prints the cluster-info summary to stdout.
func Run(cfg core.Config, deps *Deps) error {
	fmt.Printf("Cluster info: %s\n", cfg.ClusterName)

	client, err := deps.NewK8sClient(cfg)
	if err != nil {
		return fmt.Errorf("kubernetes client: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	k8sVer := strings.TrimPrefix(deps.ClusterServerVersion(cfg, ""), "v")
	fmt.Printf("  Kubernetes:        %s\n", ValueOr(strings.TrimSpace(k8sVer), "?"))
	fmt.Printf("  CNI:               %s\n", DetectCNIFromPods(ctx, client))

	printNodes(cfg, ctx, client, deps)

	installed := DetectInstalledAddonsNative(ctx, client, deps)
	PrintInstalledAddons(installed)

	printEtcdBackupLine(cfg)
	printCertExpiryLine(cfg, deps)
	fmt.Println()
	return nil
}

// DetectCNIFromPods probes all pods to identify the active CNI plugin.
func DetectCNIFromPods(ctx context.Context, client *kubernetes.Clientset) string {
	cni := "unknown"
	allPods, _ := client.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
	for _, p := range allPods.Items {
		nsn := p.Namespace + "/" + p.Name
		switch {
		case p.Namespace == "kube-system" && strings.Contains(p.Name, "cilium"):
			cni = "cilium"
		case strings.Contains(nsn, "calico"):
			cni = "calico"
		case strings.Contains(nsn, "flannel"):
			cni = "flannel"
		}
		if cni != "unknown" {
			break
		}
	}
	return cni
}

func printNodes(cfg core.Config, ctx context.Context, client *kubernetes.Clientset, deps *Deps) {
	nodes, err := client.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		fmt.Printf("  Control planes:    %d (from .env)\n", cfg.CPCount)
		fmt.Printf("  Worker nodes:      %d (from .env)\n", cfg.WorkerCount)
		fmt.Printf("  Nodes:             unknown (%v)\n", err)
		fmt.Println()
		return
	}
	cpLive, workerLive := countNodeRoles(nodes, deps)
	fmt.Printf("  Control planes:    %d\n", cpLive)
	fmt.Printf("  Worker nodes:      %d\n", workerLive)
	notReady := countNotReady(nodes, deps)
	if notReady == 0 {
		fmt.Printf("  Nodes:             all Ready\n")
	} else {
		fmt.Printf("  Nodes:             %d node(s) not Ready\n", notReady)
	}
	fmt.Println()
}

// PrintInstalledAddons prints the addon grid to stdout.
func PrintInstalledAddons(installed []string) {
	fmt.Println("  Installed addons:")
	if len(installed) == 0 {
		fmt.Println("    (none)")
		fmt.Println()
		return
	}
	const cols = 4
	for i, a := range installed {
		if i%cols == 0 {
			fmt.Print("    ")
		}
		fmt.Printf("%-18s", a)
		if (i+1)%cols == 0 {
			fmt.Println()
		}
	}
	if len(installed)%cols != 0 {
		fmt.Println()
	}
	fmt.Println()
}

func printEtcdBackupLine(cfg core.Config) {
	latest, size, mtime, ok := LatestBackupInfo(cfg.ETCDBackupDir, cfg.ClusterName)
	if !ok {
		fmt.Printf("  Latest etcd backup: none found in %s\n", cfg.ETCDBackupDir)
	} else {
		fmt.Printf("  Latest etcd backup: %s  (%s, %s)\n",
			ValueOr(mtime, "?"),
			filepath.Base(latest),
			ValueOr(size, "?"),
		)
	}
}

func printCertExpiryLine(cfg core.Config, deps *Deps) {
	if days, subject, ok := deps.K8sAPIServerCertExpiry(cfg); ok {
		fmt.Printf("  Soonest cert expiry: %dd (%s)\n", days, ValueOr(subject, "apiserver cert"))
	} else {
		fmt.Printf("  Soonest cert expiry: unavailable (could not read apiserver certificate)\n")
	}
}

// DetectInstalledAddonsNative probes the cluster via the Kubernetes API to
// identify installed addons by examining Helm release secrets and namespaces.
func DetectInstalledAddonsNative(ctx context.Context, client *kubernetes.Clientset, deps *Deps) []string {
	releases := map[string]bool{}
	ns := map[string]bool{}
	nsList, err := client.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
	if err == nil {
		for _, n := range nsList.Items {
			ns[n.Name] = true
			secrets, _ := client.CoreV1().Secrets(n.Name).List(ctx, metav1.ListOptions{
				LabelSelector: "owner=helm",
			})
			for _, s := range secrets.Items {
				if rel := ParseHelmReleaseNameFromSecret(s.Name); rel != "" {
					releases[rel] = true
				}
			}
		}
	}

	out := make([]string, 0, len(KnownAddons))
	for _, a := range KnownAddons {
		if releaseSeenForAddon(a, releases, deps) {
			out = append(out, a)
			continue
		}
		if namespaceSeenForAddon(a, ns) {
			out = append(out, a)
		}
	}
	sort.Strings(out)
	uniq := make([]string, 0, len(out))
	seen := map[string]bool{}
	for _, v := range out {
		if !seen[v] {
			seen[v] = true
			uniq = append(uniq, v)
		}
	}
	return uniq
}

// ValueOr returns v if non-empty, otherwise def.
func ValueOr(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func countNotReady(nodes *corev1.NodeList, deps *Deps) int {
	n := 0
	for _, item := range nodes.Items {
		if deps.NodeReadyStatus(item) != "Ready" {
			n++
		}
	}
	return n
}

func countNodeRoles(nodes *corev1.NodeList, deps *Deps) (cps, workers int) {
	for _, n := range nodes.Items {
		if deps.NodeRole(n) == "control-plane" {
			cps++
		} else {
			workers++
		}
	}
	return
}

func releaseSeenForAddon(addon string, releases map[string]bool, deps *Deps) bool {
	if rel, _, ok := deps.AddonHelmInfo(addon); ok {
		return releases[rel]
	}
	return false
}

func namespaceSeenForAddon(addon string, namespaces map[string]bool) bool {
	switch addon {
	case "vaultwarden":
		return namespaces["vaultwarden"]
	case "uptime-kuma":
		return namespaces["uptime-kuma"]
	case "mobile":
		return namespaces["proxkube-mobile"]
	case "alertmanager":
		return namespaces["monitoring"]
	case "argocd":
		return namespaces["argocd"]
	default:
		return false
	}
}

// ParseHelmReleaseNameFromSecret extracts the Helm release name from a
// Helm v3 secret name of the form "sh.helm.release.v1.<release>.v<N>".
func ParseHelmReleaseNameFromSecret(secretName string) string {
	const prefix = "sh.helm.release.v1."
	if !strings.HasPrefix(secretName, prefix) {
		return ""
	}
	rest := strings.TrimPrefix(secretName, prefix)
	last := strings.LastIndex(rest, ".v")
	if last <= 0 {
		return ""
	}
	return rest[:last]
}

// DetectInstalledAddons detects addons from pre-fetched text lists (backward
// compat for callers that use text sources instead of the native API).
func DetectInstalledAddons(helmReleaseList, namespaceList string, deps *Deps) []string {
	releases := map[string]bool{}
	for _, line := range strings.Split(helmReleaseList, "\n") {
		r := strings.TrimSpace(line)
		if r != "" {
			releases[r] = true
		}
	}
	ns := map[string]bool{}
	for _, line := range strings.Split(namespaceList, "\n") {
		n := strings.TrimSpace(line)
		if n != "" {
			ns[n] = true
		}
	}

	out := make([]string, 0, len(KnownAddons))
	for _, a := range KnownAddons {
		if releaseSeenForAddon(a, releases, deps) || namespaceSeenForAddon(a, ns) {
			out = append(out, a)
		}
	}
	sort.Strings(out)
	uniq := make([]string, 0, len(out))
	seen := map[string]bool{}
	for _, v := range out {
		if !seen[v] {
			seen[v] = true
			uniq = append(uniq, v)
		}
	}
	return uniq
}

// LatestBackupInfo finds the newest etcd backup file matching the cluster pattern.
func LatestBackupInfo(backupDir, clusterName string) (pathOut, sizeOut, mtimeOut string, ok bool) {
	pattern := filepath.Join(backupDir, clusterName+"-etcd-*.db")
	matches, err := filepath.Glob(pattern)
	if err != nil || len(matches) == 0 {
		return "", "", "", false
	}
	type fileInfo struct {
		path string
		info os.FileInfo
	}
	files := make([]fileInfo, 0, len(matches))
	for _, m := range matches {
		st, err := os.Stat(m)
		if err != nil {
			continue
		}
		files = append(files, fileInfo{path: m, info: st})
	}
	if len(files) == 0 {
		return "", "", "", false
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].info.ModTime().After(files[j].info.ModTime())
	})
	latest := files[0]
	return latest.path, HumanSize(latest.info.Size()), latest.info.ModTime().Format("2006-01-02 15:04:05"), true
}

// HumanSize formats a byte count as a human-readable IEC size string.
func HumanSize(bytes int64) string {
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%dB", bytes)
	}
	div, exp := int64(unit), 0
	for n := bytes / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f%ciB", float64(bytes)/float64(div), "KMGTPE"[exp])
}
