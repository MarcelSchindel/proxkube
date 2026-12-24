package k8s

import (
	"fmt"

	corev1 "k8s.io/api/core/v1"
)

// NodeReadyStatus returns "Ready", "NotReady", or "Unknown" for a node.
func NodeReadyStatus(n corev1.Node) string {
	for _, cond := range n.Status.Conditions {
		if cond.Type == corev1.NodeReady {
			if cond.Status == corev1.ConditionTrue {
				return "Ready"
			}
			return "NotReady"
		}
	}
	return "Unknown"
}

// NodeRole returns "control-plane", "master", or "worker" based on node labels.
func NodeRole(n corev1.Node) string {
	if _, ok := n.Labels["node-role.kubernetes.io/control-plane"]; ok {
		return "control-plane"
	}
	if _, ok := n.Labels["node-role.kubernetes.io/master"]; ok {
		return "master"
	}
	return "worker"
}

// NodeInternalIP returns the InternalIP address of a node, or "?" if absent.
func NodeInternalIP(n corev1.Node) string {
	for _, a := range n.Status.Addresses {
		if a.Type == corev1.NodeInternalIP {
			return a.Address
		}
	}
	return "?"
}

// PodReady returns a "ready/total" string for a pod's container statuses.
func PodReady(p corev1.Pod) string {
	total := len(p.Status.ContainerStatuses)
	ready := 0
	for _, cs := range p.Status.ContainerStatuses {
		if cs.Ready {
			ready++
		}
	}
	return formatFraction(ready, total)
}

// PodRestarts returns the total restart count across all containers in a pod.
func PodRestarts(p corev1.Pod) int32 {
	var total int32
	for _, cs := range p.Status.ContainerStatuses {
		total += cs.RestartCount
	}
	return total
}

func formatFraction(a, b int) string {
	return fmt.Sprintf("%d/%d", a, b)
}
