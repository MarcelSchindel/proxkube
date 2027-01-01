package postinstall

// netpol.go – who may reach the add-ons. Like the apps of the catalog they let
// in what belongs to them and the known ways in, nothing else.

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/core"
	kctl "github.com/MarcelSchindel/proxkube/internal/kubectl"
	"github.com/MarcelSchindel/proxkube/internal/manifest"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"
)

// WaysInPolicy is the name of the rule in the namespace of every add-on and app.
const WaysInPolicy = "only-known-ways-in"

// notIsolated are namespaces of the system, or ones whose webhooks and agents
// are called from everywhere.
var notIsolated = []string{
	"kube-system", "kube-public", "kube-node-lease", "default", "cilium", "calico-system", "calico-apiserver",
	"tigera-operator", "kube-flannel", "flannel-system", "metallb-system", "longhorn-system", "local-path-storage",
	"monitoring", "loki", "falco", "tailscale", "cert-manager", "argocd", "flux-system", "external-secrets",
	"vault", "sealed-secrets", "kyverno",
}

// Isolated reports whether an add-on in this namespace gets a rule of its own.
func Isolated(ns string) bool { return ns != "" && !slices.Contains(notIsolated, ns) }

// addonWaysIn are the proxies, and what looks whether the add-ons answer.
var addonWaysIn = []string{"traefik", "tailscale", "uptime-kuma", "homepage", "monitoring"}

// moreWaysIn: add-ons that are used by others inside of the cluster.
var moreWaysIn = map[string][]string{
	"gitea":      {"argocd", "flux-system", "woodpecker", "renovate"},
	"woodpecker": {"gitea"},
}

// reachOthers have to get out to the rest of the cluster, that is their job.
var reachOthers = []string{"traefik", "uptime-kuma", "homepage"}

// ApplyNetworkPolicies isolates the namespace of an add-on. Gated by
// NETWORK_POLICIES_ENABLED (default true). Problems only warn.
func ApplyNetworkPolicies(_ *Deps, cfg core.Config, ns, _ string) {
	if !envBool(cfg, "NETWORK_POLICIES_ENABLED", true) || !Isolated(ns) {
		return
	}
	warn := func(what string, err error) {
		if err != nil {
			fmt.Printf("  warn: %s in %s: %v\n", what, ns, err)
		}
	}
	// Versions before 1.6.65 put the rules of all add-ons into "default".
	_, err := kctl.Run(cfg, "delete", "networkpolicy", "-n", "default", "--ignore-not-found",
		"allow-dns-egress", "allow-kube-api-egress", "allow-same-namespace", "default-deny-ingress", "default-deny-all", "allow-traefik-ingress", "allow-prometheus-scrape")
	warn("old network rules", err)
	warn("network rule for the nodes", AllowNodes(cfg))
	b, err := yaml.Marshal(waysIn(ns, nodeAddresses(cfg)))
	if err == nil {
		err = kctl.Apply(cfg, string(b))
	}
	warn("network rule", err)
	if !envBool(cfg, "NETWORK_POLICIES_STRICT_EGRESS", false) || slices.Contains(reachOthers, ns) {
		return
	}
	for _, name := range []string{manifest.AllowDNSEgress, manifest.AllowKubeAPIEgress, manifest.AllowSameNamespace, manifest.DefaultDenyAll} {
		rendered, err := manifest.Render(name, nil)
		if err == nil {
			err = kctl.Apply(cfg, inNamespace(rendered, ns))
		}
		warn(name, err)
	}
}

// inNamespace gives a manifest without a namespace one. kubectl would put it
// into "default" otherwise.
func inNamespace(doc, ns string) string {
	return strings.Replace(doc, "metadata:\n", "metadata:\n  namespace: "+ns+"\n", 1)
}

func waysIn(ns string, nodes []string) *netv1.NetworkPolicy {
	from := make([]netv1.NetworkPolicyPeer, 0, 2+len(nodes))
	from = append(from,
		netv1.NetworkPolicyPeer{PodSelector: &metav1.LabelSelector{}},
		netv1.NetworkPolicyPeer{NamespaceSelector: &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{
			Key: corev1.LabelMetadataName, Operator: metav1.LabelSelectorOpIn, Values: append(slices.Clone(addonWaysIn), moreWaysIn[ns]...),
		}}}},
	)
	for _, ip := range nodes {
		from = append(from, netv1.NetworkPolicyPeer{IPBlock: &netv1.IPBlock{CIDR: ip + "/32"}})
	}
	return &netv1.NetworkPolicy{
		TypeMeta:   metav1.TypeMeta{APIVersion: "networking.k8s.io/v1", Kind: "NetworkPolicy"},
		ObjectMeta: metav1.ObjectMeta{Name: WaysInPolicy, Namespace: ns, Labels: map[string]string{"app.kubernetes.io/managed-by": "proxkube"}},
		Spec: netv1.NetworkPolicySpec{PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress},
			Ingress: []netv1.NetworkPolicyIngressRule{{From: from}}},
	}
}

// nodeAddresses are the addresses from which the API server asks an add-on
// whether it answers. Calico uses the one of its tunnel between the nodes.
func nodeAddresses(cfg core.Config) []string {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	nodes, err := client.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil
	}
	return addressesOf(nodes.Items)
}

func addressesOf(nodes []corev1.Node) []string {
	var out []string
	add := func(ip string) {
		if ip != "" && !strings.Contains(ip, ":") && !slices.Contains(out, ip) {
			out = append(out, ip)
		}
	}
	for _, n := range nodes {
		for _, a := range n.Status.Addresses {
			if a.Type == corev1.NodeInternalIP {
				add(a.Address)
			}
		}
		for _, k := range []string{"IPv4IPIPTunnelAddr", "IPv4VXLANTunnelAddr", "IPv4WireguardInterfaceAddr"} {
			add(n.Annotations["projectcalico.org/"+k])
		}
	}
	slices.Sort(out)
	return out
}

// AllowNodes lets the nodes themselves in. Cilium does not see them as
// addresses, so that the API server could not ask an isolated app on another
// node whether it answers. The rule opens this way only, it closes nothing.
func AllowNodes(cfg core.Config) error {
	out, err := kctl.Run(cfg, "get", "crd", "ciliumclusterwidenetworkpolicies.cilium.io", "--ignore-not-found", "-o", "name")
	if err != nil {
		return err
	}
	if strings.TrimSpace(out) == "" {
		return nil // another network: the addresses are in every rule
	}
	return kctl.Apply(cfg, ciliumNodes)
}

const ciliumNodes = `apiVersion: cilium.io/v2
kind: CiliumClusterwideNetworkPolicy
metadata:
  name: proxkube-nodes
  labels:
    app.kubernetes.io/managed-by: proxkube
spec:
  description: The nodes reach every pod, for health checks through the API server
  endpointSelector: {}
  enableDefaultDeny:
    ingress: false
    egress: false
  ingress:
  - fromEntities: [host, remote-node, kube-apiserver]
`
