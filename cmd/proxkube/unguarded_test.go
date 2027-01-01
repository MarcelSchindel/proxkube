package main

import (
	"context"
	"strings"
	"testing"

	pi "github.com/MarcelSchindel/proxkube/internal/addon/postinstall"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
)

func TestUnguardedAddons(t *testing.T) {
	var objs []runtime.Object
	for _, n := range []string{"authentik", "harbor", "traefik", "monitoring", "my-own", "default"} {
		objs = append(objs, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: n}})
	}
	objs = append(objs,
		&netv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: pi.WaysInPolicy, Namespace: "authentik"}},
		&netv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: "allow-external-to-traefik", Namespace: "traefik"}})
	if got := strings.Join(unguardedAddons(context.Background(), fake.NewSimpleClientset(objs...)), " "); got != "harbor traefik" {
		t.Errorf("got %q", got)
	}
}
