// Package nautik implements the cluster-based Nautik pairing flow: an
// ephemeral nginx Pod + LoadBalancer Service are created in the cluster, the
// Tailscale Operator exposes the Service on the tailnet, and the QR code
// encodes the operator-assigned tailnet hostname/IP.
package nautik

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"html/template"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

// Constants shared across the nautik pairing flow.
const (
	ClusterNamespace        = "default"
	ResourcePrefix          = "proxkube-nautik-"
	ServicePort             = 80
	TailscaleOperatorNS     = "tailscale"
	TailscaleOperatorDeploy = "operator"
	TailnetReadyTimeout     = 90 * time.Second
	PodReadyTimeout         = 60 * time.Second
	APITailnetServiceName   = "proxkube-k8s-api"
	APITailnetNamespace     = "default"
	APITailnetPort          = 443
	PairingTTL              = 15 * time.Minute
)

// ErrNoTailscaleOperator is returned when the Tailscale operator Deployment is
// absent from the cluster.
var ErrNoTailscaleOperator = fmt.Errorf("tailscale operator not detected")

// TagNotPermittedError is returned when the operator's OAuth client is not
// authorized to assign the requested tag to the created proxy device. The
// caller should surface the offending tag so the user can update their ACL
// tagOwners (or change NAUTIK_TAILSCALE_TAG to a permitted tag).
type TagNotPermittedError struct {
	Tag    string
	Detail string
}

func (e *TagNotPermittedError) Error() string {
	if e.Tag != "" {
		return fmt.Sprintf("tailscale operator cannot use tag %q: %s", e.Tag, e.Detail)
	}
	return fmt.Sprintf("tailscale operator tag rejected: %s", e.Detail)
}

// ClusterPairing holds the live resources for a single pairing session.
type ClusterPairing struct {
	clientset *kubernetes.Clientset
	namespace string
	name      string
	token     string
	ShortURL  string
	deeplink  string
	stopped   atomic.Bool
	ctx       context.Context
	cancel    context.CancelFunc
}

// Stop tears down the pairing resources. Safe to call multiple times.
func (p *ClusterPairing) Stop() {
	if p == nil || !p.stopped.CompareAndSwap(false, true) {
		return
	}
	p.cancel()
	// Use fresh background context for deletion so cancellation doesn't block it.
	delCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	grace := int64(0)
	opts := metav1.DeleteOptions{GracePeriodSeconds: &grace}
	_ = p.clientset.CoreV1().Services(p.namespace).Delete(delCtx, p.name, opts)
	_ = p.clientset.CoreV1().Pods(p.namespace).Delete(delCtx, p.name, opts)
	_ = p.clientset.CoreV1().ConfigMaps(p.namespace).Delete(delCtx, p.name, opts)
	_ = p.clientset.NetworkingV1().NetworkPolicies(p.namespace).Delete(delCtx, p.name, opts)
}

// StartClusterPairing creates the ephemeral nginx Pod, ConfigMap, and
// tailscale-annotated LoadBalancer Service; then waits for the operator to
// assign a tailnet hostname and returns a live ClusterPairing.
func StartClusterPairing(cfg core.Config, yamlBytes []byte, deeplink string) (*ClusterPairing, error) {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return nil, fmt.Errorf("kubernetes client: %w", err)
	}

	preflightCtx, cancelPreflight := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelPreflight()
	if err := DetectTailscaleOperator(preflightCtx, client); err != nil {
		return nil, err
	}

	tokenBytes := make([]byte, 12)
	if _, err := rand.Read(tokenBytes); err != nil {
		return nil, fmt.Errorf("generate token: %w", err)
	}
	token := hex.EncodeToString(tokenBytes)
	name := ResourcePrefix + token[:8]

	var html string
	if cfg.NautikDeeplinkTest {
		html, err = RenderVariantsHTML(BuildDeeplinkVariants(yamlBytes), yamlBytes)
	} else {
		html, err = RenderPairingHTML(deeplink, yamlBytes)
	}
	if err != nil {
		return nil, fmt.Errorf("render pairing html: %w", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	p := &ClusterPairing{
		clientset: client,
		namespace: ClusterNamespace,
		name:      name,
		token:     token,
		deeplink:  deeplink,
		ctx:       ctx,
		cancel:    cancel,
	}

	labels := map[string]string{
		"app.kubernetes.io/managed-by": "proxkube",
		"app.kubernetes.io/name":       "nautik-pairing",
		"app.kubernetes.io/instance":   name,
	}

	setupCtx, cancelSetup := context.WithTimeout(ctx, 10*time.Second)
	defer cancelSetup()

	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: p.namespace, Labels: labels},
		Data: map[string]string{
			"index.html":      html,
			"kubeconfig.yaml": string(yamlBytes),
		},
	}
	if _, err := client.CoreV1().ConfigMaps(p.namespace).Create(setupCtx, cm, metav1.CreateOptions{}); err != nil {
		p.Stop()
		return nil, fmt.Errorf("create configmap: %w", err)
	}

	pod := BuildPairingPod(name, p.namespace, token, labels)
	if _, err := client.CoreV1().Pods(p.namespace).Create(setupCtx, pod, metav1.CreateOptions{}); err != nil {
		p.Stop()
		return nil, fmt.Errorf("create pod: %w", err)
	}

	svc := BuildPairingService(name, p.namespace, labels, "")
	if _, err := client.CoreV1().Services(p.namespace).Create(setupCtx, svc, metav1.CreateOptions{}); err != nil {
		p.Stop()
		return nil, fmt.Errorf("create service: %w", err)
	}

	netpol := BuildPairingNetworkPolicy(name, p.namespace, labels)
	if _, err := client.NetworkingV1().NetworkPolicies(p.namespace).Create(setupCtx, netpol, metav1.CreateOptions{}); err != nil {
		p.Stop()
		return nil, fmt.Errorf("create network policy: %w", err)
	}

	waitCtx, cancelWait := context.WithTimeout(ctx, TailnetReadyTimeout)
	defer cancelWait()
	host, err := WaitForTailnetHostname(waitCtx, client, p.namespace, name)
	if err != nil {
		p.Stop()
		return nil, err
	}

	podCtx, cancelPod := context.WithTimeout(ctx, PodReadyTimeout)
	defer cancelPod()
	_ = WaitForPodReady(podCtx, client, p.namespace, name)

	p.ShortURL = fmt.Sprintf("http://%s/%s/", host, token)

	go func() {
		select {
		case <-ctx.Done():
		case <-time.After(PairingTTL):
			p.Stop()
		}
	}()

	return p, nil
}

// BuildPairingPod constructs the nginx Pod spec for the pairing session.
func BuildPairingPod(name, namespace, token string, labels map[string]string) *corev1.Pod {
	nonRoot := true
	readOnlyFS := false // nginx writes to /var/cache/nginx
	mountBase := fmt.Sprintf("/usr/share/nginx/html/%s", token)
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Labels: labels},
		Spec: corev1.PodSpec{
			RestartPolicy: corev1.RestartPolicyAlways,
			SecurityContext: &corev1.PodSecurityContext{
				RunAsNonRoot: &nonRoot,
			},
			Containers: []corev1.Container{{
				Name:  "nginx",
				Image: "nginxinc/nginx-unprivileged:1.27-alpine",
				Ports: []corev1.ContainerPort{{Name: "http", ContainerPort: 8080, Protocol: corev1.ProtocolTCP}},
				VolumeMounts: []corev1.VolumeMount{
					{Name: "pairing", MountPath: mountBase + "/index.html", SubPath: "index.html"},
					{Name: "pairing", MountPath: mountBase + "/kubeconfig.yaml", SubPath: "kubeconfig.yaml"},
				},
				ReadinessProbe: &corev1.Probe{
					ProbeHandler: corev1.ProbeHandler{
						HTTPGet: &corev1.HTTPGetAction{
							Path: "/" + token + "/",
							Port: intstr.FromInt32(8080),
						},
					},
					InitialDelaySeconds: 1,
					PeriodSeconds:       2,
					TimeoutSeconds:      2,
					FailureThreshold:    30,
				},
				SecurityContext: &corev1.SecurityContext{
					RunAsNonRoot:             &nonRoot,
					ReadOnlyRootFilesystem:   &readOnlyFS,
					AllowPrivilegeEscalation: &[]bool{false}[0],
				},
				Resources: corev1.ResourceRequirements{
					Requests: corev1.ResourceList{
						corev1.ResourceCPU:    resource.MustParse("10m"),
						corev1.ResourceMemory: resource.MustParse("32Mi"),
					},
					Limits: corev1.ResourceList{
						corev1.ResourceCPU:    resource.MustParse("100m"),
						corev1.ResourceMemory: resource.MustParse("64Mi"),
					},
				},
			}},
			Volumes: []corev1.Volume{{
				Name: "pairing",
				VolumeSource: corev1.VolumeSource{
					ConfigMap: &corev1.ConfigMapVolumeSource{
						LocalObjectReference: corev1.LocalObjectReference{Name: name},
					},
				},
			}},
		},
	}
}

// BuildPairingNetworkPolicy allows ingress from the tailscale namespace so the
// Tailscale operator proxy pod can reach the nginx pairing pod. Without this,
// a default-deny-ingress NetworkPolicy blocks the cross-namespace traffic.
func BuildPairingNetworkPolicy(name, namespace string, labels map[string]string) *networkingv1.NetworkPolicy {
	port := intstr.FromInt32(8080)
	proto := corev1.ProtocolTCP
	return &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Labels: labels},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: labels},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
			Ingress: []networkingv1.NetworkPolicyIngressRule{{
				From: []networkingv1.NetworkPolicyPeer{{
					NamespaceSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{
							"kubernetes.io/metadata.name": TailscaleOperatorNS,
						},
					},
				}},
				Ports: []networkingv1.NetworkPolicyPort{{
					Protocol: &proto,
					Port:     &port,
				}},
			}},
		},
	}
}

// BuildPairingService constructs the tailscale-annotated LoadBalancer Service.
func BuildPairingService(name, namespace string, labels map[string]string, tag string) *corev1.Service {
	ann := map[string]string{
		"tailscale.com/hostname": name,
	}
	if tag != "" {
		ann["tailscale.com/tags"] = tag
	}
	lbClass := "tailscale"
	return &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:        name,
			Namespace:   namespace,
			Labels:      labels,
			Annotations: ann,
		},
		Spec: corev1.ServiceSpec{
			Type:              corev1.ServiceTypeLoadBalancer,
			LoadBalancerClass: &lbClass,
			Selector:          labels,
			Ports: []corev1.ServicePort{{
				Name:       "http",
				Port:       ServicePort,
				TargetPort: intstr.FromInt32(8080),
				Protocol:   corev1.ProtocolTCP,
			}},
		},
	}
}

// EnsureAPITailnetService creates (or updates) a persistent LoadBalancer
// Service + manual EndpointSlice that the Tailscale Operator exposes on the
// tailnet, forwarding to the cluster's external API server IP. Returns the
// MagicDNS hostname assigned by the operator so Nautik clients connecting
// over the tailnet can reach the Kubernetes API.
func EnsureAPITailnetService(ctx context.Context, client *kubernetes.Clientset, cfg core.Config, backendIP string, backendPort int32) (string, error) {
	lbClass := "tailscale"
	labels := map[string]string{
		"app.kubernetes.io/managed-by": "proxkube",
		"app.kubernetes.io/name":       "k8s-api-tailnet",
	}
	ann := map[string]string{
		"tailscale.com/hostname": APITailnetServiceName,
	}
	if cfg.NautikTailscaleTag != "" {
		ann["tailscale.com/tags"] = cfg.NautikTailscaleTag
	}

	desired := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:        APITailnetServiceName,
			Namespace:   APITailnetNamespace,
			Labels:      labels,
			Annotations: ann,
		},
		Spec: corev1.ServiceSpec{
			Type:              corev1.ServiceTypeLoadBalancer,
			LoadBalancerClass: &lbClass,
			Ports: []corev1.ServicePort{{
				Name:       "https",
				Port:       APITailnetPort,
				TargetPort: intstr.FromInt32(backendPort),
				Protocol:   corev1.ProtocolTCP,
			}},
		},
	}

	if _, err := client.CoreV1().Services(APITailnetNamespace).Get(ctx, APITailnetServiceName, metav1.GetOptions{}); err != nil {
		if !apierrors.IsNotFound(err) {
			return "", fmt.Errorf("get api tailnet service: %w", err)
		}
		if _, err := client.CoreV1().Services(APITailnetNamespace).Create(ctx, desired, metav1.CreateOptions{}); err != nil {
			return "", fmt.Errorf("create api tailnet service: %w", err)
		}
	}

	// Use EndpointSlice (discovery.k8s.io/v1); the legacy core/v1 Endpoints
	// API is deprecated as of k8s 1.33 and emits client-go warnings on every
	// call. The kubernetes.io/service-name label binds the slice to the Service.
	sliceLabels := map[string]string{}
	for k, v := range labels {
		sliceLabels[k] = v
	}
	sliceLabels[discoveryv1.LabelServiceName] = APITailnetServiceName
	sliceLabels[discoveryv1.LabelManagedBy] = "proxkube"

	addressType := discoveryv1.AddressTypeIPv4
	if strings.Contains(backendIP, ":") {
		addressType = discoveryv1.AddressTypeIPv6
	}
	ready := true
	portName := "https"
	portProto := corev1.ProtocolTCP
	portNum := backendPort
	slice := &discoveryv1.EndpointSlice{
		ObjectMeta: metav1.ObjectMeta{
			Name:      APITailnetServiceName,
			Namespace: APITailnetNamespace,
			Labels:    sliceLabels,
		},
		AddressType: addressType,
		Endpoints: []discoveryv1.Endpoint{{
			Addresses:  []string{backendIP},
			Conditions: discoveryv1.EndpointConditions{Ready: &ready},
		}},
		Ports: []discoveryv1.EndpointPort{{
			Name:     &portName,
			Port:     &portNum,
			Protocol: &portProto,
		}},
	}
	existing, err := client.DiscoveryV1().EndpointSlices(APITailnetNamespace).Get(ctx, APITailnetServiceName, metav1.GetOptions{})
	if err != nil {
		if !apierrors.IsNotFound(err) {
			return "", fmt.Errorf("get api tailnet endpointslice: %w", err)
		}
		if _, err := client.DiscoveryV1().EndpointSlices(APITailnetNamespace).Create(ctx, slice, metav1.CreateOptions{}); err != nil {
			return "", fmt.Errorf("create api tailnet endpointslice: %w", err)
		}
	} else {
		slice.ResourceVersion = existing.ResourceVersion
		if _, err := client.DiscoveryV1().EndpointSlices(APITailnetNamespace).Update(ctx, slice, metav1.UpdateOptions{}); err != nil {
			return "", fmt.Errorf("update api tailnet endpointslice: %w", err)
		}
	}

	waitCtx, cancel := context.WithTimeout(ctx, TailnetReadyTimeout)
	defer cancel()
	return WaitForTailnetHostname(waitCtx, client, APITailnetNamespace, APITailnetServiceName)
}

// WaitForPodReady polls until the named pod has the Ready condition true.
// Returns nil as soon as the pod is ready; returns an error on timeout.
// A non-fatal error here is acceptable — the caller ignores it and shows the QR anyway.
func WaitForPodReady(ctx context.Context, client *kubernetes.Clientset, ns, name string) error {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		pod, err := client.CoreV1().Pods(ns).Get(ctx, name, metav1.GetOptions{})
		if err == nil {
			for _, c := range pod.Status.Conditions {
				if c.Type == corev1.PodReady && c.Status == corev1.ConditionTrue {
					return nil
				}
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("pod %s/%s not ready within timeout", ns, name)
		case <-ticker.C:
		}
	}
}

// DetectTailscaleOperator checks that the Tailscale operator Deployment is
// present and has ready replicas. Without it, the expose annotation is a no-op.
func DetectTailscaleOperator(ctx context.Context, client *kubernetes.Clientset) error {
	dep, err := client.AppsV1().Deployments(TailscaleOperatorNS).Get(ctx, TailscaleOperatorDeploy, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return ErrNoTailscaleOperator
		}
		return fmt.Errorf("query tailscale operator: %w", err)
	}
	if dep.Status.ReadyReplicas < 1 {
		return fmt.Errorf("tailscale operator deployment has no ready replicas")
	}
	return nil
}

// WaitForTailnetHostname polls the Service status until the operator populates
// either a MagicDNS hostname or a tailnet IP in the LoadBalancer ingress list.
// It also scans recent operator events for tag-permission failures so the
// caller can surface a helpful message instead of waiting for the full timeout.
func WaitForTailnetHostname(ctx context.Context, client *kubernetes.Clientset, ns, name string) (string, error) {
	ticker := time.NewTicker(1500 * time.Millisecond)
	defer ticker.Stop()
	for {
		svc, err := client.CoreV1().Services(ns).Get(ctx, name, metav1.GetOptions{})
		if err == nil {
			for _, ing := range svc.Status.LoadBalancer.Ingress {
				if ing.Hostname != "" {
					return ing.Hostname, nil
				}
				if ing.IP != "" {
					return ing.IP, nil
				}
			}
		}
		if tagErr := checkTailscaleTagEvent(ctx, client, ns, name); tagErr != nil {
			return "", tagErr
		}
		select {
		case <-ctx.Done():
			return "", fmt.Errorf("timed out after %s — operator did not assign a tailnet endpoint", TailnetReadyTimeout)
		case <-ticker.C:
		}
	}
}

// checkTailscaleTagEvent looks at events targeting the pairing Service and
// returns a structured TagNotPermittedError if the operator has already
// reported a tag-permission failure. Returns nil otherwise.
func checkTailscaleTagEvent(ctx context.Context, client *kubernetes.Clientset, ns, name string) error {
	evs, err := client.CoreV1().Events(ns).List(ctx, metav1.ListOptions{
		FieldSelector: "involvedObject.name=" + name + ",involvedObject.kind=Service",
	})
	if err != nil {
		return nil //nolint:nilerr
	}
	for _, ev := range evs.Items {
		msg := ev.Message
		if !strings.Contains(msg, "invalid or not permitted") {
			continue
		}
		return &TagNotPermittedError{
			Tag:    ExtractRejectedTag(msg),
			Detail: msg,
		}
	}
	return nil
}

// ExtractRejectedTag pulls the first `tag:...` token out of an operator
// error message like `requested tags [tag:k8s] are invalid or not permitted`.
func ExtractRejectedTag(msg string) string {
	i := strings.Index(msg, "tag:")
	if i < 0 {
		return ""
	}
	rest := msg[i:]
	end := len(rest)
	for j, r := range rest {
		if r == ']' || r == ' ' || r == ',' || r == '"' {
			end = j
			break
		}
	}
	return rest[:end]
}

// RenderPairingHTML renders the HTML page served by the pairing Pod.
func RenderPairingHTML(deeplink string, yamlBytes []byte) (string, error) {
	tmpl, err := template.New("pairing").Parse(PairingHTMLTemplate)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	data := struct {
		Deeplink template.URL
		YAML     string
		YAMLSize int
	}{
		Deeplink: template.URL(deeplink), //nolint:gosec
		YAML:     string(yamlBytes),
		YAMLSize: len(yamlBytes),
	}
	if err := tmpl.Execute(&buf, data); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// DeeplinkVariant is one candidate encoding of the Nautik import URL. The
// test page lists all variants as tap buttons so the user can identify which
// encoding actually triggers a successful cluster import.
type DeeplinkVariant struct {
	ID          string
	Description string
	URL         template.URL
	Size        int
}

// TinyKubeconfigYAML is a minimal valid kubeconfig used for size-sanity
// variant K in the deeplink test page.
const TinyKubeconfigYAML = `apiVersion: v1
kind: Config
current-context: test
clusters:
- name: test
  cluster:
    server: https://example.com:6443
    insecure-skip-tls-verify: true
contexts:
- name: test
  context:
    cluster: test
    user: test
users:
- name: test
  user:
    token: abc123
`

// BuildDeeplinkVariants generates all candidate deeplink encodings for the
// NautikDeeplinkTest page.
func BuildDeeplinkVariants(yamlBytes []byte) []DeeplinkVariant {
	b64Std := base64.StdEncoding.EncodeToString(yamlBytes)
	b64URL := base64.URLEncoding.EncodeToString(yamlBytes)
	b64URLNoPad := base64.RawURLEncoding.EncodeToString(yamlBytes)
	b64StdNoPad := base64.RawStdEncoding.EncodeToString(yamlBytes)
	b64Tiny := base64.StdEncoding.EncodeToString([]byte(TinyKubeconfigYAML))

	variants := []DeeplinkVariant{
		{ID: "A", Description: "nautik://import?kubeconfig=<base64-std, url-escaped> — current proxkube default",
			URL: template.URL("nautik://import?kubeconfig=" + url.QueryEscape(b64Std))}, //nolint:gosec
		{ID: "B", Description: "nautik://import?kubeconfig=<base64-std raw> — no url escape",
			URL: template.URL("nautik://import?kubeconfig=" + b64Std)}, //nolint:gosec
		{ID: "C", Description: "nautik://import?kubeconfig=<base64-urlsafe, padded>",
			URL: template.URL("nautik://import?kubeconfig=" + b64URL)}, //nolint:gosec
		{ID: "D", Description: "nautik://import?kubeconfig=<base64-urlsafe, no padding>",
			URL: template.URL("nautik://import?kubeconfig=" + b64URLNoPad)}, //nolint:gosec
		{ID: "E", Description: "nautik://import?kubeconfig=<base64-std, no padding>",
			URL: template.URL("nautik://import?kubeconfig=" + b64StdNoPad)}, //nolint:gosec
		{ID: "F", Description: "nautik://import?config=<base64-urlsafe> — alternate param name",
			URL: template.URL("nautik://import?config=" + b64URL)}, //nolint:gosec
		{ID: "G", Description: "nautik://import?yaml=<url-escaped raw YAML> — no base64",
			URL: template.URL("nautik://import?yaml=" + url.QueryEscape(string(yamlBytes)))}, //nolint:gosec
		{ID: "H", Description: "nautik://import/<base64-urlsafe, no padding> — path segment",
			URL: template.URL("nautik://import/" + b64URLNoPad)}, //nolint:gosec
		{ID: "I", Description: "nautik://kubeconfig?data=<base64-urlsafe>",
			URL: template.URL("nautik://kubeconfig?data=" + b64URL)}, //nolint:gosec
		{ID: "J", Description: "nautik://add-cluster?kubeconfig=<base64-urlsafe>",
			URL: template.URL("nautik://add-cluster?kubeconfig=" + b64URL)}, //nolint:gosec
		{ID: "K", Description: "SIZE SANITY: tiny fake kubeconfig (~200B) — same shape as A. If K imports and A does not, iOS URL length is the issue.",
			URL: template.URL("nautik://import?kubeconfig=" + url.QueryEscape(b64Tiny))}, //nolint:gosec
	}
	for i := range variants {
		variants[i].Size = len(string(variants[i].URL))
	}
	return variants
}

// RenderVariantsHTML renders the HTML test page listing all deeplink variants.
func RenderVariantsHTML(variants []DeeplinkVariant, yamlBytes []byte) (string, error) {
	tmpl, err := template.New("variants").Parse(VariantsHTMLTemplate)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	data := struct {
		Variants []DeeplinkVariant
		YAML     string
		YAMLSize int
	}{
		Variants: variants,
		YAML:     string(yamlBytes),
		YAMLSize: len(yamlBytes),
	}
	if err := tmpl.Execute(&buf, data); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// VariantsHTMLTemplate is the HTML template for the deeplink test page.
const VariantsHTMLTemplate = `<!DOCTYPE html>
<html>
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Nautik Deeplink Variants</title>
<style>
body { font-family: -apple-system, BlinkMacSystemFont, system-ui, sans-serif; max-width: 560px; margin: 20px auto; padding: 16px; color: #1b1b1f; background: #f7f7f9; }
h2 { font-size: 20px; margin: 0 0 8px; }
p.intro { color: #444; font-size: 14px; line-height: 1.4; }
a.variant { display: block; background: #fff; border: 1px solid #d5d5dc; border-radius: 12px; padding: 14px 16px; margin: 10px 0; text-decoration: none; color: inherit; }
a.variant:active { background: #eef3ff; }
.vid { display: inline-block; background: #007aff; color: #fff; border-radius: 999px; padding: 2px 12px; font-weight: 700; font-size: 14px; margin-right: 8px; }
.vdesc { display: inline; font-size: 14px; color: #222; word-break: break-word; }
.vsize { margin-top: 6px; font-size: 12px; color: #888; }
.vurl { margin-top: 6px; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 11px; color: #555; background: #f1f1f4; padding: 6px 8px; border-radius: 6px; word-break: break-all; max-height: 120px; overflow: auto; }
details { margin-top: 20px; background: #fff; border: 1px solid #d5d5dc; border-radius: 12px; padding: 10px 14px; }
summary { font-weight: 600; font-size: 14px; cursor: pointer; }
details pre { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px; white-space: pre-wrap; word-break: break-all; background: #f1f1f4; padding: 10px; border-radius: 8px; max-height: 320px; overflow: auto; }
</style>
</head>
<body>
<h2>🧪 Nautik Deeplink Test</h2>
<p class="intro">Tap each variant below. Tell proxkube which one (letter) actually imported the cluster into Nautik. Safari will auto-prompt to open Nautik.</p>
{{range .Variants}}
<a class="variant" href="{{.URL}}">
  <span class="vid">{{.ID}}</span><span class="vdesc">{{.Description}}</span>
  <div class="vsize">{{.Size}} bytes</div>
  <div class="vurl">{{.URL}}</div>
</a>
{{end}}
<details>
<summary>Raw minified kubeconfig YAML ({{.YAMLSize}} bytes)</summary>
<pre>{{.YAML}}</pre>
</details>
</body>
</html>`

// PairingHTMLTemplate is the HTML template for the pairing page served by the
// ephemeral nginx Pod. Triggers Nautik's auto-import deeplink on load — the
// app decodes the base64 kubeconfig and opens its Add Cluster flow pre-filled.
const PairingHTMLTemplate = `<!DOCTYPE html>
<html>
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Opening Nautik…</title>
<style>
body { font-family: -apple-system, BlinkMacSystemFont, system-ui, sans-serif; max-width: 520px; margin: 20px auto; padding: 18px; color: #1b1b1f; background: #f7f7f9; }
h2 { margin-top: 0; font-size: 22px; }
.btn { display: block; width: 100%; box-sizing: border-box; background: #007aff; color: #fff; padding: 16px 24px; border-radius: 12px; text-decoration: none; text-align: center; font-weight: 600; font-size: 17px; margin: 12px 0; border: 0; cursor: pointer; }
.btn:active { opacity: 0.85; }
.btn.primary { background: #007aff; padding: 22px 24px; font-size: 19px; box-shadow: 0 6px 20px rgba(0,122,255,0.35); }
.muted { color: #666; font-size: 13px; line-height: 1.5; }
details { margin-top: 18px; background: #fff; border: 1px solid #e0e0e6; border-radius: 10px; padding: 10px 14px; }
summary { font-weight: 600; cursor: pointer; }
#yaml { width: 100%; height: 220px; box-sizing: border-box; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px; padding: 10px; border: 1px solid #d0d0d6; border-radius: 8px; background: #fafafc; margin-top: 10px; -webkit-appearance: none; }
#deeplink { width: 100%; height: 110px; box-sizing: border-box; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 11px; padding: 10px; border: 1px solid #d0d0d6; border-radius: 8px; background: #fafafc; margin-top: 10px; word-break: break-all; -webkit-appearance: none; resize: vertical; }
#status { margin: 6px 0 10px; font-size: 14px; text-align: center; color: #111; min-height: 22px; font-weight: 600; }
#status.ok { color: #1d8a3a; }
#status.warn { color: #b25000; }
</style>
</head>
<body>
<h2>📱 Import to Nautik</h2>
<p class="muted">Tap the button below — iOS will ask to open Nautik, and the Add Cluster sheet will be pre-filled with this cluster's kubeconfig.</p>
<a class="btn primary" href="{{.Deeplink}}">Open Nautik</a>
<p class="muted">Auto-trigger isn't reliable on iOS Safari (custom-scheme URLs without a user gesture get silently dropped or stripped of query params), so the import has to start from a real tap. Served through the Tailscale Operator — reachable only from your tailnet. ({{.YAMLSize}} bytes)</p>
<details>
  <summary>Generated deeplink (debug)</summary>
  <p class="muted">The exact URL passed to Nautik. Tap to copy and inspect.</p>
  <button id="copyDeepBtn" class="btn" type="button">Copy Deeplink</button>
  <p id="deepStatus"></p>
  <textarea id="deeplink" readonly>{{.Deeplink}}</textarea>
</details>
<details>
  <summary>Manual import (fallback)</summary>
  <p class="muted">If auto-import doesn't trigger, copy the kubeconfig and paste it in Nautik via <b>Add Cluster → Paste Kubeconfig</b>.</p>
  <button id="copyBtn" class="btn" type="button">Copy Kubeconfig</button>
  <p id="status"></p>
  <textarea id="yaml" readonly>{{.YAML}}</textarea>
</details>
<script>
(function(){
  // No JS auto-trigger: iOS Safari either drops the query string when
  // an iframe.src loads a custom scheme (Nautik opens but receives no
  // kubeconfig), or navigates the top window when window.location /
  // <a>.click() is used (resulting in a 404 after the OS returns).
  // Both fail. A real user tap on the visible <a> below is reliable —
  // user-gesture context preserves params and avoids the navigation
  // because Safari knows it's an external scheme.

  function wireCopy(textareaID, buttonID, statusID){
    var ta = document.getElementById(textareaID);
    var btn = document.getElementById(buttonID);
    var st = document.getElementById(statusID);
    if (!ta || !btn || !st) return;
    btn.addEventListener('click', function(){
      if (navigator.clipboard && window.isSecureContext) {
        navigator.clipboard.writeText(ta.value).then(
          function(){ setSt('✓ Copied', 'ok'); },
          function(){ manualSelect(); }
        );
      } else {
        manualSelect();
      }
    });
    function manualSelect(){
      ta.readOnly = false;
      ta.focus();
      ta.setSelectionRange(0, ta.value.length);
      var ok = false;
      try { ok = document.execCommand('copy'); } catch(e) {}
      ta.readOnly = true;
      setSt(ok ? '✓ Copied' : '↑ Text selected — tap Copy in the popup', ok ? 'ok' : 'warn');
    }
    function setSt(text, cls){ st.textContent = text; st.className = cls || ''; }
  }
  wireCopy('yaml', 'copyBtn', 'status');
  wireCopy('deeplink', 'copyDeepBtn', 'deepStatus');
})();
</script>
</body>
</html>
`
