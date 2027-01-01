// Package pods gathers pod health data and maintenance node information
// for display in the proxkube TUI.
package pods

import (
	"context"
	"sort"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

// ── data types ────────────────────────────────────────────────────────────────

// HealthRow describes one pod that needs attention.
type HealthRow struct {
	Namespace string
	Name      string
	Phase     string
	Reason    string
	Restarts  int32
	Node      string
	Age       time.Time
	Message   string
}

// HealthData is the complete result of a pod-health gather.
type HealthData struct {
	Rows  []HealthRow
	Total int
}

// NodeMaintenanceInfo describes one cluster node for maintenance operations.
type NodeMaintenanceInfo struct {
	Name     string
	Role     string
	Status   string
	Cordoned bool
	Version  string
}

// ── deps ──────────────────────────────────────────────────────────────────────

// Deps bundles the injectable dependencies that require cmd-level resources.
type Deps struct {
	// NewK8sClient creates a Kubernetes clientset from the config.
	NewK8sClient func(cfg core.Config) (*kubernetes.Clientset, error)
	// KubectlRunTimeout runs kubectl with a timeout and returns stdout.
	KubectlRunTimeout func(cfg core.Config, timeout time.Duration, args ...string) (string, error)
}

// ── pod health ────────────────────────────────────────────────────────────────

// GatherPodHealth fetches all pods cluster-wide and returns those that need
// attention (non-Running/Succeeded, high restart counts, etc.).
func GatherPodHealth(cfg core.Config, deps *Deps) (HealthData, error) {
	client, err := deps.NewK8sClient(cfg)
	if err != nil {
		return HealthData{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	list, err := client.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return HealthData{}, err
	}

	data := HealthData{Total: len(list.Items)}
	for _, pod := range list.Items {
		row, ok := ToPodHealthRow(pod)
		if ok {
			data.Rows = append(data.Rows, row)
		}
	}
	sort.Slice(data.Rows, func(i, j int) bool {
		if data.Rows[i].Namespace != data.Rows[j].Namespace {
			return data.Rows[i].Namespace < data.Rows[j].Namespace
		}
		return data.Rows[i].Name < data.Rows[j].Name
	})
	return data, nil
}

// ToPodHealthRow converts a pod to a HealthRow. Returns (row, false) when the
// pod is healthy and should not appear in the health view.
func ToPodHealthRow(pod corev1.Pod) (HealthRow, bool) {
	row := HealthRow{
		Namespace: pod.Namespace,
		Name:      pod.Name,
		Phase:     string(pod.Status.Phase),
		Node:      pod.Spec.NodeName,
		Age:       pod.CreationTimestamp.Time,
		Message:   pod.Status.Message,
	}

	AccumulateContainerStatuses(&row, pod)

	if !PodNeedsDisplay(row, pod.Status.Phase) {
		return HealthRow{}, false
	}
	if row.Reason == "" {
		row.Reason = row.Phase
	}
	return row, true
}

// AccumulateContainerStatuses tallies restarts and captures the first reason/message
// from init-container and regular container statuses into row.
func AccumulateContainerStatuses(row *HealthRow, pod corev1.Pod) {
	for _, cs := range pod.Status.InitContainerStatuses {
		row.Restarts += cs.RestartCount
		if cs.State.Waiting != nil && row.Reason == "" {
			row.Reason = "Init:" + cs.State.Waiting.Reason
			if row.Message == "" {
				row.Message = cs.State.Waiting.Message
			}
		}
	}
	for _, cs := range pod.Status.ContainerStatuses {
		row.Restarts += cs.RestartCount
		if cs.State.Waiting != nil && row.Reason == "" {
			row.Reason = cs.State.Waiting.Reason
			if row.Message == "" {
				row.Message = cs.State.Waiting.Message
			}
		}
		if cs.State.Terminated != nil && cs.State.Terminated.Reason != "" && row.Reason == "" {
			row.Reason = cs.State.Terminated.Reason
		}
	}
}

// PodNeedsDisplay returns true when the pod should appear in the health view.
func PodNeedsDisplay(row HealthRow, phase corev1.PodPhase) bool {
	switch phase {
	case corev1.PodSucceeded:
		return false
	case corev1.PodRunning:
		return row.Restarts >= 5 || row.Reason != ""
	case corev1.PodPending, corev1.PodFailed:
		return true
	default:
		return row.Restarts >= 3 || row.Reason != ""
	}
}

// DescribePod runs `kubectl describe pod` and returns the output as lines.
func DescribePod(cfg core.Config, deps *Deps, namespace, name string) ([]string, error) {
	out, err := deps.KubectlRunTimeout(cfg, 15*time.Second, "describe", "pod", name, "-n", namespace)
	if err != nil {
		return []string{err.Error()}, err
	}
	return strings.Split(strings.TrimRight(out, "\n"), "\n"), nil
}

// RestartPod deletes the pod so that its controller creates a new one. The
// program gets its normal time to end: a database must be able to save.
func RestartPod(cfg core.Config, deps *Deps, namespace, name string) error {
	client, err := deps.NewK8sClient(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return client.CoreV1().Pods(namespace).Delete(ctx, name, metav1.DeleteOptions{})
}

// ── maintenance node info ─────────────────────────────────────────────────────

// AllNodeInfos returns maintenance info for every node in the cluster.
func AllNodeInfos(cfg core.Config, deps *Deps) ([]NodeMaintenanceInfo, error) {
	client, err := deps.NewK8sClient(cfg)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	nodeList, err := client.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}

	var out []NodeMaintenanceInfo
	for _, n := range nodeList.Items {
		role := "worker"
		for k := range n.Labels {
			if strings.Contains(k, "control-plane") || strings.Contains(k, "master") {
				role = "control-plane"
				break
			}
		}
		status := "NotReady"
		for _, c := range n.Status.Conditions {
			if string(c.Type) == "Ready" && string(c.Status) == "True" {
				status = "Ready"
				break
			}
		}
		out = append(out, NodeMaintenanceInfo{
			Name:     n.Name,
			Role:     role,
			Status:   status,
			Cordoned: n.Spec.Unschedulable,
			Version:  n.Status.NodeInfo.KubeletVersion,
		})
	}
	return out, nil
}
