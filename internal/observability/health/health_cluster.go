package health

// health_cluster.go — cluster-level health checks (nodes, pods, etcd, certs, disk).
// These were extracted from cmd/proxkube/health.go so that the cmd layer becomes
// a thin shim.

import (
	"context"
	"fmt"
	"sort"
	"strings"

	clusterinfo "github.com/MarcelSchindel/proxkube/internal/cluster/info"
	"github.com/MarcelSchindel/proxkube/internal/core"
	k8shelpers "github.com/MarcelSchindel/proxkube/internal/k8s"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// RunHealthNodes lists all nodes, prints their status and returns the node list
// plus any listing error. ok is set to false if any node is not Ready.
func RunHealthNodes(ctx context.Context, client *kubernetes.Clientset, ok *bool) (*corev1.NodeList, error) {
	fmt.Println("\nNodes")
	nodes, nodesErr := client.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if nodesErr != nil || len(nodes.Items) == 0 {
		fmt.Println("  ✗ Nodes not reachable")
		*ok = false
		return nodes, nodesErr
	}
	sort.Slice(nodes.Items, func(i, j int) bool { return nodes.Items[i].Name < nodes.Items[j].Name })
	for _, n := range nodes.Items {
		status := k8shelpers.NodeReadyStatus(n)
		icon := "✓"
		if status != "Ready" {
			icon = "✗"
			*ok = false
		}
		fmt.Printf("  %s  %-20s %s\n", icon, n.Name, status)
	}
	return nodes, nodesErr
}

// RunHealthPods lists all pods across all namespaces and prints any that are not
// in Running or Succeeded phase. ok is set to false if issues are found.
func RunHealthPods(ctx context.Context, client *kubernetes.Clientset, ok *bool) {
	fmt.Println("\nPods")
	pods, err := client.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
	if err != nil {
		fmt.Println("  ✗ Pods not reachable")
		*ok = false
		return
	}
	var bad []string
	for _, p := range pods.Items {
		phase := string(p.Status.Phase)
		if phase != "Running" && phase != "Succeeded" {
			bad = append(bad, fmt.Sprintf("%s %s %s", p.Namespace, p.Name, phase))
		}
	}
	if len(bad) == 0 {
		fmt.Println("  ✓ All pods Running / Completed")
		return
	}
	fmt.Println("  ✗ Pods with issues:")
	for _, ln := range bad {
		fmt.Printf("      %s\n", ln)
	}
	*ok = false
}

// RunHealthEtcd lists etcd pods in kube-system and prints their status.
// ok is set to false if etcd is unreachable or any pod is not Running+ready.
func RunHealthEtcd(ctx context.Context, cfg core.Config, client *kubernetes.Clientset, ok *bool) {
	fmt.Println("\netcd")
	etcdPods, etcdErr := client.CoreV1().Pods("kube-system").List(ctx, metav1.ListOptions{
		LabelSelector: "component=etcd",
	})
	switch {
	case etcdErr != nil:
		*ok = false
		fmt.Println("  ✗ etcd pods not reachable")
	case len(etcdPods.Items) == 0:
		*ok = false
		fmt.Println("  ✗ No etcd pods found")
	default:
		sort.Slice(etcdPods.Items, func(i, j int) bool {
			return etcdPods.Items[i].Name < etcdPods.Items[j].Name
		})
		prefix := fmt.Sprintf("etcd-%s-cp-", cfg.ClusterName)
		marks := make([]string, 0, len(etcdPods.Items))
		for _, p := range etcdPods.Items {
			state := "✗"
			if p.Status.Phase == corev1.PodRunning && k8shelpers.PodReady(p) == "1/1" {
				state = "✓"
			} else {
				*ok = false
			}
			label := p.Name
			if strings.HasPrefix(p.Name, prefix) {
				label = "CP-" + strings.TrimPrefix(p.Name, prefix)
			}
			marks = append(marks, fmt.Sprintf("%s %s", state, label))
		}
		fmt.Printf("  %s\n", strings.Join(marks, "  "))
	}
}

// RunHealthCerts checks the apiserver TLS certificate expiry and prints a
// summary. ok is set to false if the certificate expires within 7 days.
func RunHealthCerts(cfg core.Config, ok *bool) {
	fmt.Println("\nCertificates")
	if days, _, certOK := k8shelpers.APIServerCertExpiry(cfg); certOK {
		switch {
		case days < 7:
			fmt.Printf("  ✗  apiserver cert  %dd — CRITICAL\n", days)
			*ok = false
		case days < 30:
			fmt.Printf("  ⚠  apiserver cert  %dd — expiring soon\n", days)
		default:
			fmt.Printf("  ✓  All valid  (min %dd remaining)\n", days)
		}
	} else {
		fmt.Println("  ⚠  Could not determine certificate expiry")
	}
}

// RunHealthDisk prints ephemeral-disk usage for every node.
func RunHealthDisk(nodes *corev1.NodeList, nodesErr error) {
	fmt.Println("\nDisk Usage")
	if nodesErr != nil || nodes == nil {
		fmt.Println("  Not reachable")
		return
	}
	for _, n := range nodes.Items {
		capQ := n.Status.Capacity.StorageEphemeral()
		allocQ := n.Status.Allocatable.StorageEphemeral()
		if capQ == nil || allocQ == nil || capQ.Value() == 0 {
			fmt.Printf("  %-10s  %-15s  %-10s  %s%%\n", n.Name, k8shelpers.NodeInternalIP(n), "?/?", "?")
			continue
		}
		used := capQ.Value() - allocQ.Value()
		pct := int((float64(used) / float64(capQ.Value())) * 100)
		fmt.Printf("  %-10s  %-15s  %-10s  %d%%\n",
			n.Name, k8shelpers.NodeInternalIP(n),
			clusterinfo.HumanSize(used)+"/"+clusterinfo.HumanSize(capQ.Value()), pct)
	}
}
