package postinstall

// traefik.go — Traefik-internal IngressClass + tailnet-facing LoadBalancer
// Service. Extracted from cmd/proxkube/addon_exposure_traefik.go.
//
// public  front door: Service `traefik`          (existing)
// tailnet front door: Service `traefik-internal` (new, type=LoadBalancer + loadBalancerClass=tailscale)
//
// Both Services select the same Traefik pods. Addons declare which door they
// prefer via their Ingress' `ingressClassName` (traefik vs. traefik-internal).
//
// The assigned MagicDNS hostname is cached in a ConfigMap so external-dns can
// point addon CNAMEs at it.

import (
	"context"
	"fmt"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/nautik"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

const (
	traefikNamespace             = "traefik"
	traefikServiceName           = "traefik"
	traefikInternalServiceName   = "traefik-internal"
	traefikIngressClassInternal  = "traefik-internal"
	traefikInternalHostnameCM    = "proxkube-traefik-internal"
	traefikInternalHostnameCMKey = "hostname"
	traefikIngressControllerName = "traefik.io/ingress-controller"
	traefikInternalWaitTime      = 120 * time.Second
)

// DeployTraefikInternal is the main entry point. It is idempotent and safe to
// call on every reconcile (e.g. from `proxkube addon expose ...`).
func DeployTraefikInternal(cfg core.Config) error {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return fmt.Errorf("traefik-internal: kube client: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), traefikInternalWaitTime+30*time.Second)
	defer cancel()

	if err := EnsureTraefikInternalIngressClass(ctx, client); err != nil {
		return err
	}
	if err := EnsureTraefikInternalService(ctx, client, cfg); err != nil {
		return err
	}
	if err := EnsureTailscaleProxyIngressPolicy(ctx, client); err != nil {
		fmt.Printf("  traefik: warn: tailscale-proxy NetworkPolicy: %v\n", err)
	}

	fmt.Println("  traefik: waiting for Tailscale operator to assign a MagicDNS hostname to traefik-internal…")
	waitCtx, waitCancel := context.WithTimeout(ctx, traefikInternalWaitTime)
	defer waitCancel()
	host, err := nautik.WaitForTailnetHostname(waitCtx, client, traefikNamespace, traefikInternalServiceName)
	if err != nil {
		fmt.Printf("  traefik: warn: could not determine tailnet hostname yet: %v\n", err)
		return nil
	}
	fmt.Printf("  traefik: traefik-internal is reachable at %s\n", host)
	if err := StoreTraefikInternalHostname(ctx, client, host); err != nil {
		fmt.Printf("  traefik: warn: could not cache tailnet hostname: %v\n", err)
	}
	return nil
}

// EnsureTraefikInternalIngressClass creates or updates the traefik-internal IngressClass.
func EnsureTraefikInternalIngressClass(ctx context.Context, client *kubernetes.Clientset) error {
	desired := &netv1.IngressClass{
		ObjectMeta: metav1.ObjectMeta{
			Name: traefikIngressClassInternal,
			Labels: map[string]string{
				"app.kubernetes.io/managed-by": "proxkube",
				"proxkube.io/exposure":         "tailnet",
			},
		},
		Spec: netv1.IngressClassSpec{
			Controller: traefikIngressControllerName,
		},
	}
	existing, err := client.NetworkingV1().IngressClasses().Get(ctx, traefikIngressClassInternal, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		if _, cerr := client.NetworkingV1().IngressClasses().Create(ctx, desired, metav1.CreateOptions{}); cerr != nil {
			return fmt.Errorf("create IngressClass %s: %w", traefikIngressClassInternal, cerr)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("get IngressClass %s: %w", traefikIngressClassInternal, err)
	}
	existing.Spec.Controller = desired.Spec.Controller
	if _, uerr := client.NetworkingV1().IngressClasses().Update(ctx, existing, metav1.UpdateOptions{}); uerr != nil {
		return fmt.Errorf("update IngressClass %s: %w", traefikIngressClassInternal, uerr)
	}
	return nil
}

// EnsureTraefikInternalService creates or updates the tailnet-facing Service.
func EnsureTraefikInternalService(ctx context.Context, client *kubernetes.Clientset, cfg core.Config) error {
	// Copy selector + ports from the live traefik Service so we always match
	// whatever Helm installed — no assumptions about chart-version label names.
	src, err := client.CoreV1().Services(traefikNamespace).Get(ctx, traefikServiceName, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("get source Service %s/%s: %w", traefikNamespace, traefikServiceName, err)
	}
	if len(src.Spec.Selector) == 0 {
		return fmt.Errorf("source Service %s/%s has empty selector", traefikNamespace, traefikServiceName)
	}

	hostnameHint := cfg.AddonsTailnetHostname
	if hostnameHint == "" {
		hostnameHint = cfg.ClusterName + "-gw"
	}

	ann := map[string]string{
		"tailscale.com/hostname": hostnameHint,
	}
	if tag := cfg.AddonsTailscaleTag; tag != "" {
		ann["tailscale.com/tags"] = tag
	}
	lbClass := "tailscale"

	ports := make([]corev1.ServicePort, 0, len(src.Spec.Ports))
	for _, p := range src.Spec.Ports {
		ports = append(ports, corev1.ServicePort{
			Name:        p.Name,
			Port:        p.Port,
			TargetPort:  p.TargetPort,
			Protocol:    p.Protocol,
			AppProtocol: p.AppProtocol,
		})
	}

	desired := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      traefikInternalServiceName,
			Namespace: traefikNamespace,
			Labels: map[string]string{
				"app.kubernetes.io/managed-by": "proxkube",
				"app.kubernetes.io/name":       "traefik-internal",
				"proxkube.io/exposure":         "tailnet",
			},
			Annotations: ann,
		},
		Spec: corev1.ServiceSpec{
			Type:              corev1.ServiceTypeLoadBalancer,
			LoadBalancerClass: &lbClass,
			Selector:          src.Spec.Selector,
			Ports:             ports,
		},
	}

	existing, err := client.CoreV1().Services(traefikNamespace).Get(ctx, traefikInternalServiceName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		if _, cerr := client.CoreV1().Services(traefikNamespace).Create(ctx, desired, metav1.CreateOptions{}); cerr != nil {
			return fmt.Errorf("create Service %s/%s: %w", traefikNamespace, traefikInternalServiceName, cerr)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("get Service %s/%s: %w", traefikNamespace, traefikInternalServiceName, err)
	}
	// Preserve immutable ClusterIP fields; update mutable ones.
	existing.Annotations = ann
	existing.Spec.Selector = desired.Spec.Selector
	existing.Spec.Ports = desired.Spec.Ports
	existing.Spec.LoadBalancerClass = &lbClass
	existing.Spec.Type = corev1.ServiceTypeLoadBalancer
	if _, uerr := client.CoreV1().Services(traefikNamespace).Update(ctx, existing, metav1.UpdateOptions{}); uerr != nil {
		return fmt.Errorf("update Service %s/%s: %w", traefikNamespace, traefikInternalServiceName, uerr)
	}
	return nil
}

// StoreTraefikInternalHostname persists the MagicDNS hostname in a ConfigMap.
func StoreTraefikInternalHostname(ctx context.Context, client *kubernetes.Clientset, hostname string) error {
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      traefikInternalHostnameCM,
			Namespace: traefikNamespace,
			Labels: map[string]string{
				"app.kubernetes.io/managed-by": "proxkube",
			},
		},
		Data: map[string]string{traefikInternalHostnameCMKey: hostname},
	}
	existing, err := client.CoreV1().ConfigMaps(traefikNamespace).Get(ctx, traefikInternalHostnameCM, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = client.CoreV1().ConfigMaps(traefikNamespace).Create(ctx, cm, metav1.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	existing.Data = cm.Data
	_, err = client.CoreV1().ConfigMaps(traefikNamespace).Update(ctx, existing, metav1.UpdateOptions{})
	return err
}

// EnsureTailscaleProxyIngressPolicy creates a NetworkPolicy in the traefik
// namespace that allows the Tailscale operator proxy pod (tailscale namespace)
// to reach Traefik. Without this the default-deny-ingress baseline blocks the
// LoadBalancer traffic coming from the tailscale namespace.
func EnsureTailscaleProxyIngressPolicy(ctx context.Context, client *kubernetes.Clientset) error {
	tsNS := "tailscale"
	policy := &netv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "allow-tailscale-proxy-ingress",
			Namespace: traefikNamespace,
			Labels:    map[string]string{"app.kubernetes.io/managed-by": "proxkube"},
		},
		Spec: netv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{},
			PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress},
			Ingress: []netv1.NetworkPolicyIngressRule{{
				From: []netv1.NetworkPolicyPeer{{
					NamespaceSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{"kubernetes.io/metadata.name": tsNS},
					},
				}},
			}},
		},
	}
	_, err := client.NetworkingV1().NetworkPolicies(traefikNamespace).Create(ctx, policy, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		return nil
	}
	return err
}

// FetchTraefikInternalHostname returns the cached tailnet MagicDNS hostname
// for traefik-internal, or "" if not yet provisioned.
func FetchTraefikInternalHostname(cfg core.Config) string {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cm, err := client.CoreV1().ConfigMaps(traefikNamespace).Get(ctx, traefikInternalHostnameCM, metav1.GetOptions{})
	if err != nil {
		return ""
	}
	return cm.Data[traefikInternalHostnameCMKey]
}
