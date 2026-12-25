package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	pi "github.com/MarcelSchindel/proxkube/internal/addon/postinstall"
)

// addon_memory.go — refuse addon installs that would not fit into the free
// node memory. A monitoring stack on a 3 GiB single-node cluster drives the
// node into OOM, takes the API server with it and the install times out.

// addonMemoryMiB is the typical steady-state memory of an addon (all pods
// together, default chart values) — a rough estimate, not the requests.
var addonMemoryMiB = map[string]int64{
	"monitoring":       1500,
	"harbor":           1100,
	"authentik":        900,
	"longhorn":         700,
	"argocd":           700,
	"gitea":            600,
	"falco":            500,
	"kyverno":          500,
	"woodpecker":       300,
	"vault":            300,
	"velero":           250,
	"external-secrets": 200,
	"cert-manager":     200,
	"uptime-kuma":      200,
	"traefik":          150,
	"metallb":          150,
	"mobile":           60,
}

// addonMemoryNeedMiB returns the estimate for this config (the small
// monitoring profile needs far less), 0 when the addon is not estimated.
func addonMemoryNeedMiB(cfg runtimeConfig, addon string) int64 {
	if addon == "monitoring" && pi.MonitoringSmall(cfg) {
		return 650
	}
	return addonMemoryMiB[addon]
}

// memoryReserveMiB stays free for the API server, etcd and spikes.
const memoryReserveMiB = 300

type nodeMemory struct {
	Name        string
	Allocatable int64 // bytes
	Used        int64 // bytes (metrics working set, or sum of requests)
}

const mib = 1024 * 1024

func gib(b int64) string { return fmt.Sprintf("%.1f GiB", float64(b)/(1024*mib)) }

// memoryShortfall returns a user-facing error text when the addon does not fit
// into the free memory of the given nodes, or "" when it does (or is unknown).
func memoryShortfall(addon string, need int64, nodes []nodeMemory) string {
	if need <= 0 || len(nodes) == 0 {
		return ""
	}
	var free int64
	parts := make([]string, 0, len(nodes))
	for _, n := range nodes {
		if f := n.Allocatable - n.Used; f > 0 {
			free += f
		}
		parts = append(parts, fmt.Sprintf("%s: %s of %s used", n.Name, gib(n.Used), gib(n.Allocatable)))
	}
	if free >= (need+memoryReserveMiB)*mib {
		return ""
	}
	return fmt.Sprintf("addon '%s' needs about %s RAM, but the cluster has only %s free (%s).\n"+
		"  Installing it would push the node(s) into out-of-memory and can make the cluster unreachable.\n"+
		"  Give the VMs more memory (Proxmox: qm set <vmid> --memory <MiB>, then reboot the VM) or add a worker node.\n"+
		"  To install anyway set PKGO_SKIP_MEMORY_CHECK=1.",
		addon, gib(need*mib), gib(free), strings.Join(parts, "; "))
}

// checkAddonMemory fails fast when the addon would not fit. Reachability
// errors are ignored here; they surface in the install itself.
func checkAddonMemory(cfg runtimeConfig, addon string) error {
	need := addonMemoryNeedMiB(cfg, addon)
	if need == 0 || os.Getenv("PKGO_SKIP_MEMORY_CHECK") == "1" {
		return nil
	}
	client, err := newKubernetesClient(cfg)
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if addonAlreadyRunning(ctx, client, addon) {
		return nil // upgrade/reinstall — its memory is already in use
	}
	nodes, err := collectNodeMemory(ctx, client)
	if err != nil {
		return nil
	}
	if reason := memoryShortfall(addon, need, nodes); reason != "" {
		return fmt.Errorf("%s", reason)
	}
	return nil
}

func addonAlreadyRunning(ctx context.Context, client kubernetes.Interface, addon string) bool {
	ns := addonNamespace(addon)
	if ns == "" || ns == "kube-system" {
		return false
	}
	pods, err := client.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{Limit: 1})
	return err == nil && len(pods.Items) > 0
}

// collectNodeMemory returns allocatable and used memory of all schedulable
// nodes. "Used" is the metrics-server working set when available, otherwise
// the sum of the memory requests of the pods on the node.
func collectNodeMemory(ctx context.Context, client kubernetes.Interface) ([]nodeMemory, error) {
	nodeList, err := client.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	usage := nodeMetricsUsage(ctx, client)
	var requests map[string]int64
	if usage == nil {
		requests = podMemoryRequests(ctx, client)
	}
	out := make([]nodeMemory, 0, len(nodeList.Items))
	for _, n := range nodeList.Items {
		if !nodeSchedulable(n) {
			continue
		}
		used, ok := usage[n.Name]
		if !ok {
			used = requests[n.Name]
		}
		out = append(out, nodeMemory{Name: n.Name, Allocatable: n.Status.Allocatable.Memory().Value(), Used: used})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func nodeSchedulable(n corev1.Node) bool {
	if n.Spec.Unschedulable {
		return false
	}
	for _, t := range n.Spec.Taints {
		if t.Effect == corev1.TaintEffectNoSchedule || t.Effect == corev1.TaintEffectNoExecute {
			return false
		}
	}
	for _, c := range n.Status.Conditions {
		if c.Type == corev1.NodeReady {
			return c.Status == corev1.ConditionTrue
		}
	}
	return false
}

// nodeMetricsUsage reads metrics.k8s.io; nil when metrics-server is missing.
func nodeMetricsUsage(ctx context.Context, client kubernetes.Interface) map[string]int64 {
	raw, err := client.CoreV1().RESTClient().Get().AbsPath("/apis/metrics.k8s.io/v1beta1/nodes").DoRaw(ctx)
	if err != nil {
		return nil
	}
	var list struct {
		Items []struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
			Usage map[string]string `json:"usage"`
		} `json:"items"`
	}
	if json.Unmarshal(raw, &list) != nil || len(list.Items) == 0 {
		return nil
	}
	out := make(map[string]int64, len(list.Items))
	for _, it := range list.Items {
		if q, err := resource.ParseQuantity(it.Usage["memory"]); err == nil {
			out[it.Metadata.Name] = q.Value()
		}
	}
	return out
}

func podMemoryRequests(ctx context.Context, client kubernetes.Interface) map[string]int64 {
	out := map[string]int64{}
	pods, err := client.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return out
	}
	for _, p := range pods.Items {
		if p.Spec.NodeName == "" || p.Status.Phase == corev1.PodSucceeded || p.Status.Phase == corev1.PodFailed {
			continue
		}
		for _, c := range p.Spec.Containers {
			out[p.Spec.NodeName] += c.Resources.Requests.Memory().Value()
		}
	}
	return out
}
