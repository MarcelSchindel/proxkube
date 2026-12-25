package postinstall

// helpers.go — kubectl/manifest helpers, dispatcher, URL utils, CSR approval,
// namespace labelling, and network-policy baseline.

import (
	"context"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	addonpkg "github.com/MarcelSchindel/proxkube/internal/addon"
	"github.com/MarcelSchindel/proxkube/internal/core"
	kctl "github.com/MarcelSchindel/proxkube/internal/kubectl"
	"github.com/MarcelSchindel/proxkube/internal/manifest"
	health "github.com/MarcelSchindel/proxkube/internal/observability/health"
	certv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ── env helpers ───────────────────────────────────────────────────────────────

func envString(cfg core.Config, key string) string {
	return health.EnvString(cfg.RawEnv, key)
}

func envBool(cfg core.Config, key string, def bool) bool {
	return health.EnvBool(cfg.RawEnv, key, def)
}

// ── kubectl shims ─────────────────────────────────────────────────────────────

func kubectlApply(cfg core.Config, yaml string) error {
	return kctl.Apply(cfg, yaml)
}

func kubectlRun(cfg core.Config, args ...string) (string, error) {
	return kctl.Run(cfg, args...)
}

func kubectlRunTimeout(cfg core.Config, timeout time.Duration, args ...string) (string, error) {
	return kctl.RunTimeout(cfg, timeout, args...)
}

func kubectlArgs(cfg core.Config, args ...string) []string {
	return kctl.Args(cfg, args...)
}

func manifestApply(cfg core.Config, name string, vars any) error {
	return kctl.ApplyManifest(cfg, name, vars)
}

// ── kubernetes client helpers ─────────────────────────────────────────────────

func createOrUpdateSecret(cfg core.Config, namespace, name string, stringData map[string]string) error {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		StringData: stringData,
	}
	_, getErr := client.CoreV1().Secrets(namespace).Get(ctx, name, metav1.GetOptions{})
	switch {
	case k8serrors.IsNotFound(getErr):
		_, err = client.CoreV1().Secrets(namespace).Create(ctx, secret, metav1.CreateOptions{})
	case getErr == nil:
		_, err = client.CoreV1().Secrets(namespace).Update(ctx, secret, metav1.UpdateOptions{})
	default:
		err = getErr
	}
	return err
}

func ensureNamespace(cfg core.Config, ns string) {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := client.CoreV1().Namespaces().Get(ctx, ns, metav1.GetOptions{}); err == nil {
		return
	}
	_, _ = client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: ns},
	}, metav1.CreateOptions{})
}

func waitForDeploymentReady(cfg core.Config, namespace, name string, timeout time.Duration) error {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		dep, depErr := client.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
		cancel()
		if depErr == nil && dep.Status.ReadyReplicas > 0 {
			return nil
		}
		time.Sleep(5 * time.Second)
	}
	return fmt.Errorf("deployment %s/%s not ready after %s", namespace, name, timeout)
}

// ── htpasswd ──────────────────────────────────────────────────────────────────

// htpasswd generates a bcrypt htpasswd entry for user:password. Traefik's
// BasicAuth middleware accepts bcrypt ($2a$/$2b$/$2y$); bcrypt replaces the
// former MD5-based APR1 format.
func htpasswd(user, password string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("htpasswd: %w", err)
	}
	return user + ":" + string(h), nil
}

// ── addon status helpers ──────────────────────────────────────────────────────

// IsAddonInstalled is the exported form of isAddonInstalled.
func IsAddonInstalled(deps *Deps, cfg core.Config, name string) bool {
	return isAddonInstalled(deps, cfg, name)
}

func isAddonInstalled(deps *Deps, cfg core.Config, name string) bool {
	rows, err := deps.FetchAddonStatus(cfg)
	if err != nil {
		return false
	}
	for _, r := range rows {
		if r.Name == name && r.Status == "installed" {
			return true
		}
	}
	return false
}

// ── pod-security label helpers ────────────────────────────────────────────────

// podSecurityLabelsForAddon returns pod-security.kubernetes.io labels for an addon's
// namespace. Derived from the registry PodSecurity field; falls back to the
// "baseline" defaults for addons not in the registry (e.g. cilium, flannel).
func podSecurityLabelsForAddon(addonName string) map[string]string {
	if d := addonpkg.ByName(addonName); d != nil {
		return addonpkg.PodSecurityLabels(d.PodSecurity)
	}
	// CNI / system addons not in the registry — treat as privileged.
	switch addonName {
	case "cilium", "flannel", "calico":
		return map[string]string{
			"pod-security.kubernetes.io/enforce": "privileged",
		}
	}
	return addonpkg.PodSecurityLabels("baseline")
}

// ApplyPodSecurityLabels patches a namespace with PSA labels for the given addon.
// Best-effort: a patch failure is logged but does not abort the install flow.
// Also labels any auxiliary namespaces the addon auto-creates (e.g. cilium-secrets).
//
// Sets every label in the addon's desired set AND removes the three PSA keys
// that aren't in that set — so changing an addon from "baseline" (which sets
// warn/audit=restricted) to "baseline-only" (which doesn't) actually clears
// the stale labels instead of leaving them behind.
func ApplyPodSecurityLabels(cfg core.Config, ns, addonName string) {
	labels := podSecurityLabelsForAddon(addonName)
	if len(labels) > 0 {
		args := make([]string, 0, 8)
		args = append(args, "label", "namespace", ns, "--overwrite")
		for k, v := range labels {
			args = append(args, k+"="+v)
		}
		// Remove any of the three standard PSA keys that the new label set
		// doesn't include. kubectl label foo- deletes the label.
		for _, key := range []string{
			"pod-security.kubernetes.io/enforce",
			"pod-security.kubernetes.io/audit",
			"pod-security.kubernetes.io/warn",
		} {
			if _, present := labels[key]; !present {
				args = append(args, key+"-")
			}
		}
		if _, err := kubectlRun(cfg, args...); err != nil {
			fmt.Printf("  warn: could not apply pod-security labels to %s: %v\n", ns, err)
		}
	}
	for auxNS, enforce := range auxiliaryNamespacesForAddon(addonName) {
		labelNamespaceIfExists(cfg, auxNS, enforce)
	}
}

// auxiliaryNamespacesForAddon returns namespaces that an addon creates itself
// (not the addon's primary install namespace), mapped to a sensible
// pod-security enforce level.
func auxiliaryNamespacesForAddon(addonName string) map[string]string {
	if addonName == "cilium" {
		return map[string]string{"cilium-secrets": "restricted"}
	}
	return nil
}

// labelNamespaceIfExists applies a PSA enforce label to ns if it exists. Retries
// briefly because some operators create their auxiliary namespace asynchronously.
func labelNamespaceIfExists(cfg core.Config, ns, enforce string) {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return
	}
	for i := 0; i < 5; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		nsObj, gerr := client.CoreV1().Namespaces().Get(ctx, ns, metav1.GetOptions{})
		if gerr == nil {
			if nsObj.Labels == nil {
				nsObj.Labels = map[string]string{}
			}
			nsObj.Labels["pod-security.kubernetes.io/enforce"] = enforce
			if _, uerr := client.CoreV1().Namespaces().Update(ctx, nsObj, metav1.UpdateOptions{}); uerr != nil {
				fmt.Printf("  warn: could not label %s with pod-security enforce=%s: %v\n", ns, enforce, uerr)
			}
			cancel()
			return
		}
		cancel()
		time.Sleep(2 * time.Second)
	}
}

// ── network policies ──────────────────────────────────────────────────────────

// networkPolicySkipNamespaces lists namespaces that must NOT receive the
// default-deny + allow-same-namespace baseline.
var networkPolicySkipNamespaces = map[string]bool{
	"kube-system":      true,
	"kube-public":      true,
	"kube-node-lease":  true,
	"default":          true,
	"cilium":           true,
	"calico-system":    true,
	"calico-apiserver": true,
	"tigera-operator":  true,
	"kube-flannel":     true,
	"flannel-system":   true,
	"metallb-system":   true,
	"longhorn-system":  true,
	"monitoring":       true,
	"loki":             true,
	"falco":            true,
	"tailscale":        true,
	"hubble-ui":        true,
	"cert-manager":     true,
	"argocd":           true,
	"external-secrets": true,
	"vault":            true,
	"sealed-secrets":   true,
	"kyverno":          true,
}

// ApplyNetworkPolicies installs the proxkube default-deny-ingress baseline in
// an application namespace. Gated by NETWORK_POLICIES_ENABLED (default true).
// Best-effort: failures are logged but do not abort the install flow.
func ApplyNetworkPolicies(deps *Deps, cfg core.Config, ns, addonName string) {
	if !envBool(cfg, "NETWORK_POLICIES_ENABLED", true) {
		return
	}
	if networkPolicySkipNamespaces[ns] {
		return
	}
	_ = addonName // reserved for future per-addon opt-out hooks

	baseline := []string{
		manifest.AllowDNSEgress,
		manifest.AllowKubeAPIEgress,
		manifest.AllowSameNamespace,
	}
	if envBool(cfg, "NETWORK_POLICIES_STRICT_EGRESS", false) {
		baseline = append(baseline, manifest.DefaultDenyAll)
	} else {
		baseline = append(baseline, manifest.DefaultDenyIngress)
	}
	if isAddonInstalled(deps, cfg, "traefik") {
		baseline = append(baseline, manifest.AllowTraefikIngress)
	}
	if isAddonInstalled(deps, cfg, "monitoring") {
		baseline = append(baseline, manifest.AllowPrometheusScrape)
	}

	for _, name := range baseline {
		rendered, err := manifest.Render(name, nil)
		if err != nil {
			fmt.Printf("  warn: could not render NetworkPolicy %s: %v\n", name, err)
			continue
		}
		if err := kctl.Apply(cfg, rendered); err != nil {
			fmt.Printf("  warn: could not apply NetworkPolicy %s to %s: %v\n", name, ns, err)
		}
	}
}

// ── annotation / domain helpers ───────────────────────────────────────────────

func addonPublicTarget(cfg core.Config) string {
	// several servers: one DNS record with all addresses, clients try the next one if a server is down
	if ips := cfg.PublicIPs(); len(ips) > 0 {
		return strings.Join(ips, ",")
	}
	return strings.TrimSpace(envString(cfg, "PROXMOX_HOST"))
}

// wildcardTLSInUse reports whether cert-manager issues a single wildcard
// certificate (DNS-01 / Cloudflare mode).
func wildcardTLSInUse(cfg core.Config) bool {
	return strings.TrimSpace(envString(cfg, "CLOUDFLARE_API_TOKEN")) != "" &&
		strings.TrimSpace(envString(cfg, "CLOUDFLARE_DOMAIN")) != ""
}

func tlsSection(cfg core.Config, domain string) string {
	if domain == "" || wildcardTLSInUse(cfg) {
		return ""
	}
	return "  tls:\n  - hosts:\n    - " + domain + "\n    secretName: wildcard-tls\n"
}

func issuerAnnotation(cfg core.Config) string {
	if clusterDomain(cfg) == "" || wildcardTLSInUse(cfg) {
		return ""
	}
	return "    cert-manager.io/cluster-issuer: letsencrypt-prod\n"
}

func externalDNSAnnotation(cfg core.Config, fqdn string) string {
	if !envBool(cfg, "ADDON_EXTERNAL_DNS", false) || fqdn == "" {
		return ""
	}
	ann := "    external-dns.alpha.kubernetes.io/hostname: " + fqdn + "\n"
	if target := addonPublicTarget(cfg); target != "" {
		ann += "    external-dns.alpha.kubernetes.io/target: " + target + "\n"
	}
	return ann
}

// externalDNSAnnotationFor is the exposure-aware variant used by addons that
// can be switched between public and tailnet exposure.
func externalDNSAnnotationFor(deps *Deps, cfg core.Config, fqdn, addonName string) string {
	if !envBool(cfg, "ADDON_EXTERNAL_DNS", false) || fqdn == "" {
		return ""
	}
	ann := "    external-dns.alpha.kubernetes.io/hostname: " + fqdn + "\n"
	if addonName != "" && deps.ResolveAddonExposure(cfg, addonName) == addonpkg.ExposureTailnet {
		if target := deps.FetchTraefikInternalHostname(cfg); target != "" {
			ann += "    external-dns.alpha.kubernetes.io/target: " + target + "\n"
			ann += "    external-dns.alpha.kubernetes.io/cloudflare-proxied: \"false\"\n"
			return ann
		}
		return ann
	}
	if target := addonPublicTarget(cfg); target != "" {
		ann += "    external-dns.alpha.kubernetes.io/target: " + target + "\n"
	}
	return ann
}

// ── dispatcher + URL helpers ──────────────────────────────────────────────────

// AddonPostInstall dispatches to the addon's registered PostInstall hook (if any)
// then prints the URL.
func AddonPostInstall(deps *Deps, cfg core.Config, addonName string) error {
	if d := addonpkg.ByName(addonName); d != nil && d.PostInstall != nil {
		if err := d.PostInstall(cfg); err != nil {
			return err
		}
	}
	printAddonURL(deps, cfg, addonName)
	return nil
}

func printAddonURL(deps *Deps, cfg core.Config, addonName string) {
	if !isAddonInstalled(deps, cfg, "external-dns") {
		return
	}
	domain := clusterDomain(cfg)
	if domain == "" {
		return
	}
	url := addonURL(cfg, addonName, domain)
	if url == "" {
		return
	}
	fmt.Printf("\n  🌐  %s → https://%s\n", addonName, url)
	fmt.Println("      DNS record will appear in Cloudflare within ~60s")
}

func addonURL(cfg core.Config, addonName, domain string) string {
	d := addonpkg.ByName(addonName)
	if d == nil || d.DomainPrefix == "" {
		return ""
	}
	if addonName == "traefik" && !envBool(cfg, "ADDON_TRAEFIK_DASHBOARD", false) {
		return ""
	}
	if d.DomainEnvOverride != "" {
		if ov := strings.TrimSpace(envString(cfg, d.DomainEnvOverride)); ov != "" {
			return ov
		}
	}
	return d.DomainPrefix + "." + domain
}

// ── kubelet CSR approval ──────────────────────────────────────────────────────

// ApproveKubeletCSRs approves pending kubelet-serving CSRs using the local
// kubeconfig (other signers are left alone). Returns the number approved and
// their names.
func ApproveKubeletCSRs(cfg core.Config) (int, []string) {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	list, err := client.CertificatesV1().CertificateSigningRequests().List(ctx, metav1.ListOptions{})
	if err != nil {
		return 0, nil
	}
	approved := 0
	var names []string
	for _, csr := range list.Items {
		if csr.Spec.SignerName != certv1.KubeletServingSignerName || isCSRApprovedOrDenied(csr) {
			continue
		}
		csr.Status.Conditions = append(csr.Status.Conditions, certv1.CertificateSigningRequestCondition{
			Type:           certv1.CertificateApproved,
			Status:         corev1.ConditionTrue,
			Reason:         "ProxkubeAutoApprove",
			Message:        "Approved by proxkube addon installer",
			LastUpdateTime: metav1.Now(),
		})
		if _, uerr := client.CertificatesV1().CertificateSigningRequests().
			UpdateApproval(ctx, csr.Name, &csr, metav1.UpdateOptions{}); uerr == nil {
			names = append(names, csr.Name)
			approved++
		}
	}
	return approved, names
}

func isCSRApprovedOrDenied(csr certv1.CertificateSigningRequest) bool {
	for _, c := range csr.Status.Conditions {
		if c.Type == certv1.CertificateApproved || c.Type == certv1.CertificateDenied {
			return true
		}
	}
	return false
}

// ── exported annotation helpers (used by gitops_deps.go and others) ──────────

// IssuerAnnotation returns the cert-manager cluster-issuer annotation, or "".
func IssuerAnnotation(cfg core.Config) string { return issuerAnnotation(cfg) }

// TLSSection returns the YAML tls: block for an Ingress, or "".
func TLSSection(cfg core.Config, domain string) string { return tlsSection(cfg, domain) }

// ExternalDNSAnnotationFor is the exported exposure-aware annotation helper.
func ExternalDNSAnnotationFor(deps *Deps, cfg core.Config, fqdn, addonName string) string {
	return externalDNSAnnotationFor(deps, cfg, fqdn, addonName)
}

// ClusterDomain returns the primary cluster domain (exported for callers).
func ClusterDomain(cfg core.Config) string { return clusterDomain(cfg) }

// StorageClassForAddon is exported for callers that build Helm values outside this package.
func StorageClassForAddon(deps *Deps, cfg core.Config, envKey string) string {
	return storageClassForAddon(deps, cfg, envKey)
}

// AddonIngressClass is an exported wrapper that delegates to deps.
func AddonIngressClassFor(deps *Deps, cfg core.Config, addonName string) string {
	return deps.AddonIngressClass(cfg, addonName)
}

// Exported kubectl shims used by cmd/proxkube shim files.

// KubectlApply is the exported shim for kctl.Apply.
func KubectlApply(cfg core.Config, yaml string) error { return kubectlApply(cfg, yaml) }

// KubectlRun is the exported shim for kctl.Run.
func KubectlRun(cfg core.Config, args ...string) (string, error) { return kubectlRun(cfg, args...) }

// KubectlRunTimeout is the exported shim for kctl.RunTimeout.
func KubectlRunTimeout(cfg core.Config, timeout time.Duration, args ...string) (string, error) {
	return kubectlRunTimeout(cfg, timeout, args...)
}

// KubectlArgs is the exported shim for kctl.Args.
func KubectlArgs(cfg core.Config, args ...string) []string { return kubectlArgs(cfg, args...) }

// ManifestApply is the exported shim for kctl.ApplyManifest.
func ManifestApply(cfg core.Config, name string, vars any) error {
	return manifestApply(cfg, name, vars)
}

// CreateOrUpdateSecret is exported for vault_unseal.go and other direct callers.
func CreateOrUpdateSecret(cfg core.Config, namespace, name string, stringData map[string]string) error {
	return createOrUpdateSecret(cfg, namespace, name, stringData)
}

// EnsureNamespace is exported for external callers.
func EnsureNamespace(cfg core.Config, ns string) { ensureNamespace(cfg, ns) }

// LabelNamespaceIfExists exports the unexported helper for install_native.go wiring.
func LabelNamespaceIfExists(cfg core.Config, ns, enforce string) {
	labelNamespaceIfExists(cfg, ns, enforce)
}

// PodSecurityLabelsForAddon is the exported form of the unexported helper.
func PodSecurityLabelsForAddon(addonName string) map[string]string {
	return podSecurityLabelsForAddon(addonName)
}

// WaitForDeploymentReady is exported for cmd shim.
func WaitForDeploymentReady(cfg core.Config, ns, name string, timeout time.Duration) error {
	return waitForDeploymentReady(cfg, ns, name, timeout)
}

// PrintAddonURL prints the addon URL after install.
func PrintAddonURL(deps *Deps, cfg core.Config, addonName string) {
	printAddonURL(deps, cfg, addonName)
}

// AddonURL returns the URL for an addon given a base domain.
func AddonURL(cfg core.Config, addonName, domain string) string {
	return addonURL(cfg, addonName, domain)
}
