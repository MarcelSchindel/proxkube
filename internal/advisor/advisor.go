// Package advisor recognises common problems in the live state of the cluster
// and says what helps. proxkube Desktop has the same list in Core/Advisor.cs.
package advisor

import (
	"fmt"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
)

// Kinds of help.
const (
	Logs     = "logs"     // show the log
	LogsPrev = "logs-old" // the log before the last crash
	Describe = "describe"
	Restart  = "restart"
	Nodes    = "nodes" // resize or add one
	Addons   = "addons"
	Config   = "config"
	Unseal   = "unseal"
	Disks    = "disks"
)

// Issue is one problem with its cause and what to do about it.
type Issue struct {
	Bad       bool     `json:"bad"` // otherwise a warning
	Namespace string   `json:"namespace,omitempty"`
	Pod       string   `json:"pod,omitempty"`
	Title     string   `json:"title"`
	Cause     string   `json:"cause"`
	Advice    string   `json:"advice"`
	Help      []string `json:"help"`
}

// State is what the advice is based on.
type State struct {
	Nodes   []corev1.Node
	Pods    []corev1.Pod
	Stopped map[string]string // VM name → server, for VMs that are off
	MemPct  map[string]int    // node → memory in use; empty without metrics
	Now     time.Time
}

// Analyze returns the problems, the worst first.
func Analyze(s State) []Issue {
	out := nodeIssues(s)
	seen := map[string]bool{}
	for _, p := range s.Pods {
		i, ok := podIssue(s, p)
		if !ok || seen[p.Namespace+"/"+owner(p)+"/"+i.Title] {
			continue // one line for all copies of a program
		}
		seen[p.Namespace+"/"+owner(p)+"/"+i.Title] = true
		i.Namespace, i.Pod = p.Namespace, p.Name
		out = append(out, i)
	}
	slices.SortStableFunc(out, func(a, b Issue) int {
		if a.Bad != b.Bad {
			return map[bool]int{true: -1, false: 1}[a.Bad]
		}
		return strings.Compare(a.Namespace, b.Namespace)
	})
	return out
}

func nodeIssues(s State) []Issue {
	var out []Issue
	for _, n := range s.Nodes {
		for _, c := range n.Status.Conditions {
			switch {
			case c.Type == corev1.NodeReady && c.Status != corev1.ConditionTrue:
				i := Issue{Bad: true, Title: n.Name + " does not answer", Cause: "Its kubelet has stopped reporting: the VM hangs, has no network, or its disk or memory is full.",
					Advice: "Look at the VM in Proxmox and restart it. It joins the cluster again by itself.", Help: []string{Nodes}}
				if host, off := s.Stopped[n.Name]; off {
					i.Title, i.Cause, i.Advice = n.Name+" is switched off", "Its VM on "+host+" is not running.", "Start it in Proxmox. It joins the cluster again by itself."
				}
				out = append(out, i)
			case c.Type == corev1.NodeDiskPressure && c.Status == corev1.ConditionTrue:
				out = append(out, Issue{Bad: true, Title: "The disk of " + n.Name + " is full", Cause: "Kubernetes removes pods from there and starts no new ones.",
					Advice: "Make the disk of the VM larger in Proxmox, or delete old images on the node: sudo crictl rmi --prune", Help: []string{Disks}})
			case c.Type == corev1.NodeMemoryPressure && c.Status == corev1.ConditionTrue:
				out = append(out, Issue{Bad: true, Title: n.Name + " has no memory left", Cause: "Kubernetes removes pods from there.", Advice: "Give the VM more memory, or add a worker.", Help: []string{Nodes}})
			}
		}
	}
	return out
}

func owner(p corev1.Pod) string {
	for _, k := range []string{"app.kubernetes.io/name", "app"} {
		if v := p.Labels[k]; v != "" {
			return v
		}
	}
	if len(p.OwnerReferences) > 0 {
		n := p.OwnerReferences[0].Name
		if hash := p.Labels["pod-template-hash"]; hash != "" {
			n = strings.TrimSuffix(n, "-"+hash)
		}
		return n
	}
	return p.Name
}

func podIssue(s State, p corev1.Pod) (Issue, bool) {
	name := owner(p)
	waiting, restarts, notReady := "", int32(0), false
	for _, c := range slices.Concat(p.Status.InitContainerStatuses, p.Status.ContainerStatuses) {
		restarts += c.RestartCount
		if c.State.Waiting != nil && waiting == "" {
			waiting = c.State.Waiting.Reason
		}
		if last := c.LastTerminationState.Terminated; last != nil && last.Reason == "OOMKilled" && (!c.Ready || s.Now.Sub(last.FinishedAt.Time) < time.Hour) {
			return oom(s, name, p.Spec.NodeName), true
		}
	}
	for _, c := range p.Status.ContainerStatuses {
		notReady = notReady || !c.Ready
	}
	if i, ok := waits(name, waiting, restarts); ok {
		return i, true
	}
	if p.Status.Phase == corev1.PodPending {
		for _, c := range p.Status.Conditions {
			if c.Type == corev1.PodScheduled && c.Status == corev1.ConditionFalse && c.Message != "" {
				return unscheduled(name, c.Message), true
			}
		}
	}
	if p.Status.Phase == corev1.PodRunning && notReady {
		return unready(p, name, restarts)
	}
	return Issue{}, false
}

func waits(name, reason string, restarts int32) (Issue, bool) {
	switch reason {
	case "CrashLoopBackOff":
		return Issue{Bad: true, Title: name + " starts again and again", Cause: fmt.Sprintf("It ends right after the start (%d restarts).", restarts),
			Advice: "The last lines before the crash mostly name the reason, such as a missing setting or a database that cannot be reached.", Help: []string{LogsPrev, Restart}}, true
	case "ImagePullBackOff", "ErrImagePull", "InvalidImageName":
		return Issue{Bad: true, Title: "The image of " + name + " cannot be loaded", Cause: "Its name or version is wrong, the registry does not answer or limits downloads, or it needs a login.",
			Advice: "Check the internet connection of the nodes and try again. For an add-on, an update often helps.", Help: []string{Restart, Describe, Addons}}, true
	case "CreateContainerConfigError":
		return Issue{Bad: true, Title: "A setting of " + name + " is missing", Cause: "A Secret or a ConfigMap it needs does not exist, often after an installation that was interrupted.",
			Advice: "Install the add-on or app again. The details name what is missing.", Help: []string{Describe, Addons}}, true
	}
	return Issue{}, false
}

func unready(p corev1.Pod, name string, restarts int32) (Issue, bool) {
	if p.Namespace == "vault" && p.Name == "vault-0" {
		return Issue{Title: "Vault is sealed", Cause: "After every restart Vault locks its data until it is opened with its keys.",
			Advice: "Open it. With “always open by itself” this does not happen again.", Help: []string{Unseal}}, true
	}
	return Issue{Title: name + " runs, but is not ready", Cause: "It does not pass its own check: it hangs, or waits for another program.",
		Advice: "Look for connection errors in its log.", Help: []string{Logs, Restart}}, restarts > 3
}

func oom(s State, name, node string) Issue {
	i := Issue{Bad: true, Title: name + " was stopped: not enough memory", Cause: "It needed more than its own limit allows.",
		Advice: "Raise the limit in its values, or give it less to do.", Help: []string{LogsPrev, Addons}}
	if pct := s.MemPct[node]; pct >= 85 {
		i.Cause, i.Advice, i.Help = fmt.Sprintf("%d %% of the memory of %s is in use, there is simply none left.", pct, node), "Give the VM more memory, or remove another app.", []string{Nodes, LogsPrev}
	}
	return i
}

func unscheduled(name, msg string) Issue {
	switch {
	case strings.Contains(msg, "Insufficient memory"), strings.Contains(msg, "Insufficient cpu"):
		what := "memory"
		if !strings.Contains(msg, "Insufficient memory") {
			what = "CPU"
		}
		return Issue{Title: "There is no room for " + name, Cause: "No node has enough free " + what + ".", Advice: "Make a VM larger, add a worker, or remove another app.", Help: []string{Nodes}}
	case strings.Contains(msg, "PersistentVolumeClaim"):
		return Issue{Title: name + " waits for a volume", Cause: "There is no storage class for it, or none is the default.", Advice: "Install Local Path Storage (small clusters) or Longhorn.", Help: []string{Addons}}
	case strings.Contains(msg, "taint"):
		return Issue{Title: name + " may not run on any node", Cause: "The nodes only accept system programs, as control planes do.", Advice: "Add a worker, or allow apps on the control plane (CP_TAINTS in the configuration).", Help: []string{Nodes, Config}}
	}
	return Issue{Title: name + " does not start", Cause: msg, Advice: "The message names the reason.", Help: []string{Describe}}
}
