// Package diagram gathers cluster topology data for the proxkube TUI
// cluster-diagram view.
package diagram

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

// ── data types ────────────────────────────────────────────────────────────────

// NodeInfo describes one cluster node for the diagram view.
type NodeInfo struct {
	Name     string
	IP       string
	Role     string // "control-plane" | "worker"
	Version  string
	Status   string // "Ready" | "NotReady"
	Cordoned bool
	CPUCores string // from kubectl top, "" if unavailable
	MemUsage string
}

// Namespace holds the pod count for one namespace.
type Namespace struct {
	Name     string
	PodCount int
}

// Data is the complete cluster diagram state.
type Data struct {
	ClusterName     string
	K8sVersion      string
	Nodes           []NodeInfo
	Namespaces      []Namespace
	TotalPods       int
	IngressCount    int
	TLSIngressCount int
	PVCCount        int
	PVCTotalGiB     float64
	MetricsAvail    bool
}

// ── deps ──────────────────────────────────────────────────────────────────────

// Deps bundles the injectable dependencies that require cmd-level resources.
type Deps struct {
	// NewK8sClient creates a Kubernetes clientset from the config.
	NewK8sClient func(cfg core.Config) (*kubernetes.Clientset, error)
	// KubectlRun runs kubectl and returns stdout.
	KubectlRun func(cfg core.Config, args ...string) (string, error)
}

// ── data gathering ────────────────────────────────────────────────────────────

// GatherData queries the Kubernetes API and kubectl to build a complete Data.
func GatherData(cfg core.Config, deps *Deps) (Data, error) {
	cs, err := deps.NewK8sClient(cfg)
	if err != nil {
		return Data{}, fmt.Errorf("k8s client: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	data := Data{ClusterName: cfg.ClusterName}

	if err := gatherNodes(ctx, cs, &data); err != nil {
		return data, err
	}
	gatherPods(ctx, cs, &data)
	gatherIngresses(ctx, cs, &data)
	gatherPVCs(ctx, cs, &data)
	applyMetrics(cfg, deps, &data)

	return data, nil
}

func gatherNodes(ctx context.Context, cs *kubernetes.Clientset, data *Data) error {
	nodeList, err := cs.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("list nodes: %w", err)
	}
	for _, n := range nodeList.Items {
		if data.K8sVersion == "" {
			data.K8sVersion = n.Status.NodeInfo.KubeletVersion
		}
		data.Nodes = append(data.Nodes, NodeInfoFromNode(n))
	}
	return nil
}

// NodeInfoFromNode converts a corev1.Node into a NodeInfo.
func NodeInfoFromNode(n corev1.Node) NodeInfo {
	role := "worker"
	for k := range n.Labels {
		if strings.Contains(k, "control-plane") || strings.Contains(k, "master") {
			role = "control-plane"
			break
		}
	}
	ip := ""
	for _, addr := range n.Status.Addresses {
		if addr.Type == "InternalIP" {
			ip = addr.Address
			break
		}
	}
	status := "NotReady"
	for _, cond := range n.Status.Conditions {
		if cond.Type == corev1.NodeReady && cond.Status == corev1.ConditionTrue {
			status = "Ready"
			break
		}
	}
	return NodeInfo{
		Name:     n.Name,
		IP:       ip,
		Role:     role,
		Version:  n.Status.NodeInfo.KubeletVersion,
		Status:   status,
		Cordoned: n.Spec.Unschedulable,
	}
}

func gatherPods(ctx context.Context, cs *kubernetes.Clientset, data *Data) {
	podList, err := cs.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return
	}
	nsCounts := map[string]int{}
	for _, p := range podList.Items {
		if p.Status.Phase != corev1.PodSucceeded && p.Status.Phase != corev1.PodFailed {
			nsCounts[p.Namespace]++
			data.TotalPods++
		}
	}
	// order: by pod count desc, then name asc
	type nsEntry struct {
		name  string
		count int
	}
	entries := make([]nsEntry, 0, len(nsCounts))
	for ns, c := range nsCounts {
		entries = append(entries, nsEntry{ns, c})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].count != entries[j].count {
			return entries[i].count > entries[j].count
		}
		return entries[i].name < entries[j].name
	})
	for _, e := range entries {
		data.Namespaces = append(data.Namespaces, Namespace{Name: e.name, PodCount: e.count})
	}
}

func gatherIngresses(ctx context.Context, cs *kubernetes.Clientset, data *Data) {
	ingList, err := cs.NetworkingV1().Ingresses("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return
	}
	data.IngressCount = len(ingList.Items)
	for _, ing := range ingList.Items {
		if len(ing.Spec.TLS) > 0 {
			data.TLSIngressCount++
		}
	}
}

func gatherPVCs(ctx context.Context, cs *kubernetes.Clientset, data *Data) {
	pvcList, err := cs.CoreV1().PersistentVolumeClaims("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return
	}
	data.PVCCount = len(pvcList.Items)
	for _, pvc := range pvcList.Items {
		if capVal, ok := pvc.Status.Capacity[corev1.ResourceStorage]; ok {
			data.PVCTotalGiB += float64(capVal.Value()) / (1024 * 1024 * 1024)
		}
	}
}

func applyMetrics(cfg core.Config, deps *Deps, data *Data) {
	topOut, topErr := deps.KubectlRun(cfg, "top", "nodes", "--no-headers")
	if topErr != nil {
		return
	}
	metrics := map[string][2]string{} // name → [cpu, mem]
	for _, line := range strings.Split(strings.TrimSpace(topOut), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 4 {
			metrics[fields[0]] = [2]string{fields[1], fields[3]}
		}
	}
	if len(metrics) == 0 {
		return
	}
	data.MetricsAvail = true
	for i, n := range data.Nodes {
		if m, ok := metrics[n.Name]; ok {
			data.Nodes[i].CPUCores = m[0]
			data.Nodes[i].MemUsage = m[1]
		}
	}
}

// FmtGiB formats a GiB value as a human-readable string.
func FmtGiB(gib float64) string {
	if gib >= 1024 {
		return fmt.Sprintf("%.1f TiB", gib/1024)
	}
	return fmt.Sprintf("%.0f GiB", gib)
}
