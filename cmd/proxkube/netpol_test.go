package main

import (
	"context"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/MarcelSchindel/proxkube/internal/addon"
)

func TestFlannelDoesNotEnforcePolicies(t *testing.T) {
	set := func(image string) *appsv1.DaemonSet {
		return &appsv1.DaemonSet{ObjectMeta: metav1.ObjectMeta{Name: "x", Namespace: "kube-flannel"},
			Spec: appsv1.DaemonSetSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Image: image}}}}}}
	}
	plain := fake.NewClientset(set("ghcr.io/flannel-io/flannel:v0.26.2"))
	if enforcesNetworkPolicies(context.Background(), plain, "Flannel") {
		t.Error("Flannel alone was shown as protection")
	}
	if !enforcesNetworkPolicies(context.Background(), plain, "Cilium") {
		t.Error("Cilium enforces policies")
	}
	if !enforcesNetworkPolicies(context.Background(), fake.NewClientset(set("registry.k8s.io/networking/kube-network-policies:v1.0.0")), "Flannel") {
		t.Error("the controller next to Flannel was not noticed")
	}
}

func TestAddonsWithoutChartAreNamed(t *testing.T) {
	got := withoutChart([]addon.Row{{Name: "traefik", Status: "installed"}, {Name: "vaultwarden", Status: "installed"}, {Name: "vault", Status: "not installed"}}, []outdatedEntry{{Addon: "traefik"}})
	if len(got) != 1 || got[0].Addon != "vaultwarden" || got[0].Note == "" {
		t.Errorf("got %+v", got)
	}
}
