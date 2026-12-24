// Package cluster provides pure naming and configuration helpers for a
// proxkube-managed Kubernetes cluster: VM name derivation, role constants,
// and LB config generation.
package cluster

import (
	"fmt"
	"strings"
)

// NodeRole identifies the provisioning role of a VM in the cluster.
// Used in VM plans and for name/prefix derivation.
type NodeRole string

const (
	// RoleCP identifies a control-plane VM.
	RoleCP NodeRole = "cp"
	// RoleWorker identifies a worker VM.
	RoleWorker NodeRole = "worker"
	// RoleLB identifies a load-balancer VM.
	RoleLB NodeRole = "lb"
)

// VMNameCP returns the canonical control-plane VM name for a 1-based index.
func VMNameCP(clusterName string, oneBasedIdx int) string {
	return fmt.Sprintf("%s-cp-%d", clusterName, oneBasedIdx)
}

// VMNameWorker returns the canonical worker VM name for a 1-based index.
func VMNameWorker(clusterName string, oneBasedIdx int) string {
	return fmt.Sprintf("%s-worker-%d", clusterName, oneBasedIdx)
}

// IsLBName reports whether name is one of the cluster's load balancers
// (<cluster>-lb, or <cluster>-lb-2 of a keepalived pair).
func IsLBName(clusterName, name string) bool {
	lb := VMNameLB(clusterName)
	return name == lb || strings.HasPrefix(name, lb+"-")
}

// VMNameLB returns the canonical load-balancer VM name for a cluster.
func VMNameLB(clusterName string) string {
	return clusterName + "-lb"
}

// VMPrefixCP returns the cluster-specific CP name prefix (e.g. "mycluster-cp-").
func VMPrefixCP(clusterName string) string {
	return clusterName + "-cp-"
}

// VMPrefixWorker returns the cluster-specific worker name prefix (e.g. "mycluster-worker-").
func VMPrefixWorker(clusterName string) string {
	return clusterName + "-worker-"
}
