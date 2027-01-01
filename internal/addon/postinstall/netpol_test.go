package postinstall

import (
	"slices"
	"strings"
	"testing"

	addonpkg "github.com/MarcelSchindel/proxkube/internal/addon"
	"github.com/MarcelSchindel/proxkube/internal/manifest"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"
)

func TestWaysIn(t *testing.T) {
	p := waysIn("gitea", []string{"10.10.10.200"})
	if p.Namespace != "gitea" || len(p.Spec.PolicyTypes) != 1 || p.Spec.PolicyTypes[0] != "Ingress" {
		t.Errorf("wrong place, or it also closes the way out: %+v", p)
	}
	from := p.Spec.Ingress[0].From
	ns := from[1].NamespaceSelector.MatchExpressions[0].Values
	for _, want := range []string{"traefik", "uptime-kuma", "homepage", "monitoring", "argocd"} {
		if !slices.Contains(ns, want) {
			t.Errorf("%s cannot reach it", want)
		}
	}
	if from[2].IPBlock.CIDR != "10.10.10.200/32" {
		t.Errorf("%+v", from[2])
	}
	if slices.Contains(waysIn("authentik", nil).Spec.Ingress[0].From[1].NamespaceSelector.MatchExpressions[0].Values, "argocd") {
		t.Error("the additional way in is open everywhere")
	}
}

// kubectl puts a manifest without a namespace into "default", where it locks up the wrong pods.
func TestStrictRulesHaveANamespace(t *testing.T) {
	for _, name := range []string{manifest.AllowDNSEgress, manifest.AllowKubeAPIEgress, manifest.AllowSameNamespace, manifest.DefaultDenyAll} {
		doc, err := manifest.Render(name, nil)
		if err != nil {
			t.Fatal(err)
		}
		var o struct{ Metadata metav1.ObjectMeta }
		if err := yaml.Unmarshal([]byte(inNamespace(doc, "shop")), &o); err != nil || o.Metadata.Namespace != "shop" {
			t.Errorf("%s: %q %v", name, o.Metadata.Namespace, err)
		}
	}
}

func TestAddressesOfNodes(t *testing.T) {
	got := addressesOf([]corev1.Node{{
		ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{"projectcalico.org/IPv4VXLANTunnelAddr": "10.244.1.1"}},
		Status:     corev1.NodeStatus{Addresses: []corev1.NodeAddress{{Type: "Hostname", Address: "cp-1"}, {Type: "InternalIP", Address: "10.10.10.200"}, {Type: "InternalIP", Address: "fd00::1"}}},
	}})
	if strings.Join(got, " ") != "10.10.10.200 10.244.1.1" {
		t.Error(got)
	}
}

func TestWhichAddonsAreIsolated(t *testing.T) {
	var got []string
	for _, d := range addonpkg.Registry {
		if Isolated(d.Namespace) && !slices.Contains(got, d.Namespace) {
			got = append(got, d.Namespace)
		}
	}
	slices.Sort(got)
	if want := "authentik gitea harbor headlamp homepage proxkube-mobile renovate traefik uptime-kuma vaultwarden velero woodpecker"; strings.Join(got, " ") != want {
		t.Errorf("got  %s\nwant %s", strings.Join(got, " "), want)
	}
}
