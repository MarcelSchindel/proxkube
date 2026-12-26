package main

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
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
