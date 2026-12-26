package main

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	readypkg "github.com/MarcelSchindel/proxkube/internal/cluster/ready"
)

func TestDNSOnOneNode(t *testing.T) {
	pod := func(app, node string) corev1.Pod {
		return corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "kube-system", Labels: map[string]string{"k8s-app": app}}, Spec: corev1.PodSpec{NodeName: node}, Status: corev1.PodStatus{Phase: corev1.PodRunning}}
	}
	for _, c := range []struct {
		pods []corev1.Pod
		want string
	}{
		{[]corev1.Pod{pod("kube-dns", "cp-1"), pod("kube-dns", "cp-1"), pod("web", "worker-1")}, "cp-1"},
		{[]corev1.Pod{pod("kube-dns", "cp-1"), pod("kube-dns", "worker-1")}, ""},
		{[]corev1.Pod{pod("kube-dns", "cp-1"), pod("kube-dns", "cp-1"), pod("web", "cp-1")}, ""}, // a single node
		{[]corev1.Pod{pod("kube-dns", "cp-1"), pod("web", "worker-1")}, ""},                      // one replica on purpose
	} {
		if got := dnsOnOneNode(c.pods); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

func TestVolumesSection(t *testing.T) {
	d := healthData{allOK: true}
	if _, ok := volumesSection(nil, nil, &d); ok || !d.allOK {
		t.Error("a cluster without Longhorn has a volume section")
	}
	sec, _ := volumesSection([]readypkg.Volume{{Name: "a/b", Robustness: "healthy"}}, nil, &d)
	if !d.allOK || sec.items[0].status != hOK {
		t.Errorf("healthy volume: %+v", sec)
	}
	sec, _ = volumesSection([]readypkg.Volume{{Name: "a/b", Robustness: "healthy"}, {Name: "c/d", Robustness: "degraded"}}, nil, &d)
	if d.allOK || len(sec.items) != 1 || sec.items[0].label != "c/d" || sec.summary != "1/2 complete" {
		t.Errorf("degraded volume is not shown: %+v", sec)
	}
}
