package advisor

import (
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func pod(ns, app string, st corev1.PodStatus) corev1.Pod {
	return corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: app + "-0", Labels: map[string]string{"app": app}}, Spec: corev1.PodSpec{NodeName: "w1"}, Status: st}
}

func waiting(reason string, restarts int32) corev1.PodStatus {
	return corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{{RestartCount: restarts, State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: reason}}}}}
}

func unplaced(msg string) corev1.PodStatus {
	return corev1.PodStatus{Phase: corev1.PodPending, Conditions: []corev1.PodCondition{{Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Message: msg}}}
}

func TestAnalyze(t *testing.T) {
	now := time.Now()
	killed := corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{{Ready: true, RestartCount: 1,
		LastTerminationState: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Reason: "OOMKilled", FinishedAt: metav1.NewTime(now.Add(-time.Minute))}}}}}
	fine := corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{{Ready: true, RestartCount: 9}}}
	for want, p := range map[string]corev1.Pod{
		"crash starts again and again":       pod("a", "crash", waiting("CrashLoopBackOff", 7)),
		"The image of img cannot be loaded":  pod("a", "img", waiting("ImagePullBackOff", 0)),
		"A setting of cfg is missing":        pod("a", "cfg", waiting("CreateContainerConfigError", 0)),
		"big was stopped: not enough memory": pod("a", "big", killed),
		"There is no room for mem":           pod("a", "mem", unplaced("0/3 nodes are available: 3 Insufficient memory.")),
		"vol waits for a volume":             pod("a", "vol", unplaced("pod has unbound immediate PersistentVolumeClaims")),
		"tainted may not run on any node":    pod("a", "tainted", unplaced("3 node(s) had untolerated taint")),
		"Vault is sealed":                    pod("vault", "vault", corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{{}}}),
		"slow runs, but is not ready":        pod("a", "slow", corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{{RestartCount: 4}}}),
		"odd does not start":                 pod("a", "odd", unplaced("something new")),
		"":                                   pod("a", "ok", fine),
	} {
		got := Analyze(State{Pods: []corev1.Pod{p, p}, Now: now})
		if want == "" {
			if len(got) != 0 {
				t.Errorf("a healthy pod is a problem: %+v", got)
			}
			continue
		}
		if len(got) != 1 || got[0].Title != want || got[0].Cause == "" || got[0].Advice == "" || len(got[0].Help) == 0 {
			t.Errorf("want %q once, got %+v", want, got)
		}
	}

	down := corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "w1"}, Status: corev1.NodeStatus{Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionUnknown}}}}
	got := Analyze(State{Nodes: []corev1.Node{down}, Stopped: map[string]string{"w1": "pve2"}, Pods: []corev1.Pod{pod("a", "mem", unplaced("Insufficient memory"))}})
	if len(got) != 2 || !got[0].Bad || !strings.Contains(got[0].Title, "switched off") {
		t.Errorf("%+v", got)
	}
	got = Analyze(State{Pods: []corev1.Pod{pod("a", "big", killed)}, MemPct: map[string]int{"w1": 93}, Now: now})
	if !strings.Contains(got[0].Cause, "93 %") || got[0].Help[0] != Nodes {
		t.Errorf("%+v", got)
	}
}
