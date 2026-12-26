// Package ready says what does not work yet in a running cluster: nodes that
// went silent, workloads without all their pods, and volumes without all copies.
package ready

import (
	"context"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// Leases returns when each node last reported. Nodes do that every ten seconds.
func Leases(ctx context.Context, client kubernetes.Interface) (map[string]time.Time, error) {
	leases, err := client.CoordinationV1().Leases(corev1.NamespaceNodeLease).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	seen := map[string]time.Time{}
	for _, x := range leases.Items {
		if x.Spec.RenewTime != nil {
			seen[x.Name] = x.Spec.RenewTime.Time
		}
	}
	return seen, nil
}

// Silent reports whether a node has not reported lately. Its Ready condition
// outlives it by almost a minute. The newest lease serves as the clock, the one
// of this computer may be wrong.
func Silent(node string, seen map[string]time.Time) bool {
	var now time.Time
	for _, t := range seen {
		if t.After(now) {
			now = t
		}
	}
	return now.Sub(seen[node]) >= 25*time.Second
}

// Workloads lists the deployments, stateful sets and daemon sets that have
// fewer ready pods than they want, as "namespace/name".
func Workloads(ctx context.Context, client kubernetes.Interface) ([]string, error) {
	var out []string
	add := func(o metav1.ObjectMeta, ready, want int32, observed int64) {
		if ready < want || observed < o.Generation {
			out = append(out, o.Namespace+"/"+o.Name)
		}
	}
	replicas := func(n *int32) int32 {
		if n == nil {
			return 1
		}
		return *n
	}
	deps, err := client.AppsV1().Deployments("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	for _, d := range deps.Items {
		add(d.ObjectMeta, d.Status.ReadyReplicas, replicas(d.Spec.Replicas), d.Status.ObservedGeneration)
	}
	sets, err := client.AppsV1().StatefulSets("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	for _, s := range sets.Items {
		add(s.ObjectMeta, s.Status.ReadyReplicas, replicas(s.Spec.Replicas), s.Status.ObservedGeneration)
	}
	daemons, err := client.AppsV1().DaemonSets("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	for _, s := range daemons.Items {
		add(s.ObjectMeta, s.Status.NumberReady, s.Status.DesiredNumberScheduled, s.Status.ObservedGeneration)
	}
	return out, nil
}

// Volume is one Longhorn volume that is in use.
type Volume struct {
	Name       string // namespace/claim if it is known
	Robustness string // healthy | degraded | faulted | unknown
}

// Kubectl runs kubectl and returns its output.
type Kubectl func(args ...string) (string, error)

// Volumes lists the Longhorn volumes that are in use, none without Longhorn.
func Volumes(kubectl Kubectl) ([]Volume, error) {
	out, err := kubectl("get", "crd", "volumes.longhorn.io", "--ignore-not-found", "-o", "name")
	if err != nil {
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(out))
	}
	if strings.TrimSpace(out) == "" {
		return nil, nil
	}
	out, err = kubectl("-n", "longhorn-system", "get", "volumes.longhorn.io", "--no-headers", "-o",
		"custom-columns=N:.metadata.name,S:.status.state,R:.status.robustness,NS:.status.kubernetesStatus.namespace,PVC:.status.kubernetesStatus.pvcName")
	if err != nil {
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(out))
	}
	return parseVolumes(out), nil
}

func parseVolumes(out string) []Volume {
	var vols []Volume
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) != 5 || (f[1] == "detached" && f[2] != "faulted") {
			continue // no volume, or one that nobody uses
		}
		v := Volume{Name: f[0], Robustness: f[2]}
		if f[4] != "<none>" {
			v.Name = f[3] + "/" + f[4]
		}
		if v.Robustness == "<none>" {
			v.Robustness = "unknown"
		}
		vols = append(vols, v)
	}
	return vols
}

// Incomplete returns the names of the volumes that do not have all their copies.
func Incomplete(vols []Volume) []string {
	var out []string
	for _, v := range vols {
		if v.Robustness != "healthy" {
			out = append(out, v.Name)
		}
	}
	return out
}
