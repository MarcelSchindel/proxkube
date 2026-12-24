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

// NodeRow is a minimal node descriptor used for text/Mermaid diagram rendering.
type NodeRow struct {
	Name string
	IP   string
}

// K8sVersion queries the server Kubernetes version from the first control-plane.
func K8sVersion(cfg core.Config, cp1IP string, vmSSH func(core.Config, string, string) (string, error)) string {
	v, _ := vmSSH(cfg, cp1IP, "kubectl version -o jsonpath='{.serverVersion.gitVersion}' 2>/dev/null")
	v = strings.TrimSpace(v)
	if v == "" {
		return "?"
	}
	return v
}

// InstalledAddons detects installed addons via helm and kubectl on the first CP.
func InstalledAddons(cfg core.Config, cp1IP string, vmSSH func(core.Config, string, string) (string, error), detectFn func(string, string) []string) []string {
	helmOut, _ := vmSSH(cfg, cp1IP, "helm list -A --no-headers 2>/dev/null | awk '{print $1}'")
	nsOut, _ := vmSSH(cfg, cp1IP, "kubectl get ns --no-headers 2>/dev/null | awk '{print $1}'")
	return detectFn(helmOut, nsOut)
}

// DiscoverNodes returns control-plane and worker NodeRow slices by querying the
// k8s API, falling back to cfg-derived IPs when the cluster is unreachable.
func DiscoverNodes(cfg core.Config, newK8sClient func(core.Config) (*kubernetes.Clientset, error), incrementIP func(string, int) string) (cps, workers []NodeRow) {
	if cs, err := newK8sClient(cfg); err == nil {
		if cps, workers, ok := discoverFromAPI(cs); ok {
			return cps, workers
		}
	}
	return discoverFromCfg(cfg, incrementIP)
}

func discoverFromAPI(cs *kubernetes.Clientset) (cps, workers []NodeRow, ok bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	nodes, err := cs.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, nil, false
	}
	sort.Slice(nodes.Items, func(i, j int) bool { return nodes.Items[i].Name < nodes.Items[j].Name })
	for _, n := range nodes.Items {
		row := NodeRow{Name: n.Name, IP: nodeInternalIP(n)}
		if isControlPlane(n) {
			cps = append(cps, row)
		} else {
			workers = append(workers, row)
		}
	}
	return cps, workers, true
}

func nodeInternalIP(n corev1.Node) string {
	for _, addr := range n.Status.Addresses {
		if addr.Type == "InternalIP" {
			return addr.Address
		}
	}
	return ""
}

func isControlPlane(n corev1.Node) bool {
	for k := range n.Labels {
		if strings.Contains(k, "control-plane") || strings.Contains(k, "master") {
			return true
		}
	}
	return false
}

func discoverFromCfg(cfg core.Config, incrementIP func(string, int) string) (cps, workers []NodeRow) {
	for i := 0; i < cfg.CPCount; i++ {
		cps = append(cps, NodeRow{Name: fmt.Sprintf("%s-cp-%d", cfg.ClusterName, i+1), IP: incrementIP(cfg.CPIPStart, i)})
	}
	for i := 0; i < cfg.WorkerCount; i++ {
		workers = append(workers, NodeRow{Name: fmt.Sprintf("%s-worker-%d", cfg.ClusterName, i+1), IP: incrementIP(cfg.WorkerIPStart, i)})
	}
	return cps, workers
}
