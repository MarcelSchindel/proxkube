// Package logs implements pod log streaming and capture for proxkube addons.
package logs

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

// Selector holds the namespace and label selector for an addon's pods.
type Selector struct {
	NS    string
	Label string
}

// Deps holds the callbacks from cmd/proxkube that internal/cluster/logs cannot
// import directly.
type Deps struct {
	// AddonNames is the ordered list of all known addon names (for usage output).
	AddonNames []string

	// NewK8sClient creates a Kubernetes clientset from the config.
	NewK8sClient func(cfg core.Config) (*kubernetes.Clientset, error)
}

// Run tails logs for the named addon, printing them to stdout until Ctrl+C.
// When hasAddon is false it prints usage and returns nil.
func Run(cfg core.Config, addon string, tail int, hasAddon bool, deps *Deps) error {
	tail = NormalizeTail(tail)
	if !hasAddon {
		PrintUsage(deps.AddonNames)
		return nil
	}

	sel, ok := AddonSelector(addon)
	if !ok {
		return fmt.Errorf("no log selector defined for addon '%s' (available: %s)", addon, strings.Join(deps.AddonNames, ", "))
	}

	fmt.Printf("Tailing logs: %s  (namespace: %s  selector: %s  tail: %d)\n", addon, sel.NS, sel.Label, tail)
	fmt.Println("  Press Ctrl+C to stop.")

	client, err := deps.NewK8sClient(cfg)
	if err != nil {
		return err
	}

	ctx := context.Background()
	pods, err := client.CoreV1().Pods(sel.NS).List(ctx, metav1.ListOptions{LabelSelector: sel.Label})
	if err != nil {
		return err
	}
	if len(pods.Items) == 0 {
		return fmt.Errorf("no pods found for selector '%s' in namespace '%s'", sel.Label, sel.NS)
	}
	sort.Slice(pods.Items, func(i, j int) bool { return pods.Items[i].Name < pods.Items[j].Name })

	var wg sync.WaitGroup
	var mu sync.Mutex
	for _, p := range pods.Items {
		pod := p
		for _, c := range pod.Spec.Containers {
			cn := c.Name
			wg.Add(1)
			go func() {
				defer wg.Done()
				tailLogStream(ctx, client, sel.NS, pod.Name, cn, tail, &mu)
			}()
		}
	}
	wg.Wait()
	return nil
}

// PrintUsage prints the logs sub-command usage and available addon names.
func PrintUsage(addonNames []string) {
	fmt.Println()
	fmt.Println("  Usage: proxkube --config <env> logs <addon> [tail-lines]")
	fmt.Println()
	fmt.Println("  Available addons:")
	const cols = 4
	for i, a := range addonNames {
		if i%cols == 0 {
			fmt.Print("  ")
		}
		fmt.Printf("  %-16s", a)
		if (i+1)%cols == 0 {
			fmt.Println()
		}
	}
	if len(addonNames)%cols != 0 {
		fmt.Println()
	}
	fmt.Println()
}

func tailLogStream(ctx context.Context, client *kubernetes.Clientset, ns, podName, containerName string, tail int, mu *sync.Mutex) {
	opts := &corev1.PodLogOptions{
		Container: containerName,
		Follow:    true,
		TailLines: int64Ptr(int64(tail)),
	}
	req := client.CoreV1().Pods(ns).GetLogs(podName, opts)
	stream, err := req.Stream(ctx)
	if err != nil {
		mu.Lock()
		fmt.Fprintf(os.Stderr, "[pod/%s/%s] error: %v\n", podName, containerName, err)
		mu.Unlock()
		return
	}
	defer stream.Close()

	scanner := bufio.NewScanner(stream)
	buf := make([]byte, 0, 64*1024)
	scanner.Buffer(buf, 2*1024*1024)
	prefix := fmt.Sprintf("[pod/%s/%s]", podName, containerName)
	for scanner.Scan() {
		mu.Lock()
		fmt.Printf("%s %s\n", prefix, scanner.Text())
		mu.Unlock()
	}
	mu.Lock()
	if err := scanner.Err(); err != nil {
		fmt.Fprintf(os.Stderr, "[pod/%s/%s] stream ended: %v\n", podName, containerName, err)
	}
	mu.Unlock()
}

func int64Ptr(v int64) *int64 { return &v }

// Capture fetches the last tail lines from all pods matching the addon's
// selector and returns them as a slice (non-following). Used by the TUI log viewer.
func Capture(cfg core.Config, addon string, tail int, deps *Deps) ([]string, error) {
	tail = NormalizeTail(tail)
	sel, ok := AddonSelector(addon)
	if !ok {
		return nil, fmt.Errorf("no log selector defined for addon '%s'", addon)
	}

	client, err := deps.NewK8sClient(cfg)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	pods, err := client.CoreV1().Pods(sel.NS).List(ctx, metav1.ListOptions{
		LabelSelector: sel.Label,
	})
	if err != nil {
		return nil, err
	}
	if len(pods.Items) == 0 {
		return nil, fmt.Errorf("no pods found for selector '%s' in namespace '%s'", sel.Label, sel.NS)
	}
	sort.Slice(pods.Items, func(i, j int) bool { return pods.Items[i].Name < pods.Items[j].Name })

	type podLines struct {
		prefix string
		lines  []string
	}
	results := make([]podLines, 0)
	var mu sync.Mutex
	var wg sync.WaitGroup

	for _, p := range pods.Items {
		pod := p
		for _, c := range pod.Spec.Containers {
			cn := c.Name
			wg.Add(1)
			go func() {
				defer wg.Done()
				prefix := fmt.Sprintf("[pod/%s/%s]", pod.Name, cn)
				opts := &corev1.PodLogOptions{
					Container: cn,
					Follow:    false,
					TailLines: int64Ptr(int64(tail)),
				}
				req := client.CoreV1().Pods(sel.NS).GetLogs(pod.Name, opts)
				stream, err := req.Stream(ctx)
				if err != nil {
					mu.Lock()
					results = append(results, podLines{prefix, []string{prefix + " error: " + err.Error()}})
					mu.Unlock()
					return
				}
				defer stream.Close()

				scanner := bufio.NewScanner(stream)
				buf := make([]byte, 0, 64*1024)
				scanner.Buffer(buf, 2*1024*1024)
				var pl []string
				for scanner.Scan() {
					pl = append(pl, prefix+" "+scanner.Text())
				}
				mu.Lock()
				results = append(results, podLines{prefix, pl})
				mu.Unlock()
			}()
		}
	}
	wg.Wait()

	// Sort by prefix for deterministic output across goroutines.
	sort.Slice(results, func(i, j int) bool { return results[i].prefix < results[j].prefix })
	var out []string
	for _, pl := range results {
		out = append(out, pl.lines...)
	}
	if len(out) == 0 {
		return []string{"(no logs)"}, nil
	}
	return out, nil
}

// AddonSelector returns the namespace and label selector for a named addon.
func AddonSelector(name string) (Selector, bool) {
	switch strings.TrimSpace(name) {
	case "metallb":
		return Selector{"metallb-system", "app=metallb,component=controller"}, true
	case "traefik":
		return Selector{"traefik", "app.kubernetes.io/name=traefik"}, true
	case "cert-manager":
		return Selector{"cert-manager", "app.kubernetes.io/name=cert-manager"}, true
	case "external-dns":
		return Selector{"kube-system", "app.kubernetes.io/name=external-dns"}, true
	case "argocd":
		return Selector{"argocd", "app.kubernetes.io/name=argocd-server"}, true
	case "longhorn":
		return Selector{"longhorn-system", "app=longhorn-manager"}, true
	case "vaultwarden":
		return Selector{"vaultwarden", "app=vaultwarden"}, true
	case "headlamp":
		return Selector{"headlamp", "app.kubernetes.io/name=headlamp"}, true
	case "monitoring":
		return Selector{"monitoring", "app.kubernetes.io/name=grafana"}, true
	case "loki":
		return Selector{"monitoring", "app=loki"}, true
	case "falco":
		return Selector{"falco", "app.kubernetes.io/name=falco"}, true
	case "authentik":
		return Selector{"authentik", "app.kubernetes.io/name=authentik"}, true
	case "velero":
		return Selector{"velero", "app.kubernetes.io/name=velero"}, true
	case "mobile":
		return Selector{"proxkube-mobile", "app=proxkube-mobile"}, true
	case "uptime-kuma":
		return Selector{"uptime-kuma", "app=uptime-kuma"}, true
	case "alertmanager":
		return Selector{"monitoring", "app.kubernetes.io/name=alertmanager"}, true
	case "tailscale":
		return Selector{"tailscale", "app.kubernetes.io/name=tailscale-operator"}, true
	case "kyverno":
		return Selector{"kyverno", "app.kubernetes.io/part-of=kyverno"}, true
	case "harbor":
		return Selector{"harbor", "app=harbor"}, true
	case "vault":
		return Selector{"vault", "app.kubernetes.io/name=vault"}, true
	case "external-secrets":
		return Selector{"external-secrets", "app.kubernetes.io/name=external-secrets"}, true
	case "gitea":
		return Selector{"gitea", "app.kubernetes.io/name=gitea"}, true
	case "woodpecker":
		return Selector{"woodpecker", "app.kubernetes.io/name=woodpecker"}, true
	case "renovate":
		return Selector{"renovate", "app.kubernetes.io/name=renovate"}, true
	case "flux":
		return Selector{"flux-system", "app.kubernetes.io/part-of=flux"}, true
	default:
		return Selector{}, false
	}
}

// NormalizeTail clamps tail to a minimum of 100 when zero or negative.
func NormalizeTail(tail int) int {
	if tail <= 0 {
		return 100
	}
	return tail
}
