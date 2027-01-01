package postinstall

// infra.go — post-install hooks for infrastructure addons:
// metallb, traefik, cert-manager, kyverno, external-dns, external-secrets,
// longhorn, velero, hubble-ui, tailscale.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/kubectl"
	"github.com/MarcelSchindel/proxkube/internal/manifest"
	secretspkg "github.com/MarcelSchindel/proxkube/internal/observability/secrets"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/clientcmd"
)

// ── traefik ───────────────────────────────────────────────────────────────────

// TraefikPostInstall applies all Traefik post-install resources.
func TraefikPostInstall(deps *Deps, cfg core.Config) error {
	if err := traefikApplyBasicAuth(deps, cfg); err != nil {
		return err
	}

	if err := manifestApply(cfg, manifest.TraefikAdminAuth, nil); err != nil {
		return fmt.Errorf("traefik: apply admin-auth middleware: %w", err)
	}

	if err := traefikApplyDashboard(deps, cfg); err != nil {
		return err
	}

	applyTLSStore(cfg)

	if err := manifestApply(cfg, manifest.AllowTraefikBackendEgress, nil); err != nil {
		fmt.Printf("  traefik: warn: backend-egress NetworkPolicy: %v\n", err)
	}

	if err := manifestApply(cfg, manifest.AllowExternalToTraefik, nil); err != nil {
		fmt.Printf("  traefik: warn: allow-external NetworkPolicy: %v\n", err)
	}

	if deps.AnyAddonUsesTailnet(cfg) {
		fmt.Println("  traefik: deploying traefik-internal IngressClass + tailnet LoadBalancer")
		if err := deps.DeployTraefikInternal(cfg); err != nil {
			fmt.Printf("  traefik: warn: traefik-internal: %v\n", err)
		}
	}

	return traefikApplyGatewayAPI(cfg)
}

// applyTLSStore makes the wildcard certificate Traefik's default. Without one
// the store would point at a secret that never exists, and Traefik would
// complain about it forever, so then there is none.
func applyTLSStore(cfg core.Config) {
	if out, err := kubectlRun(cfg, "get", "crd", "tlsstores.traefik.io", "--ignore-not-found", "-o", "name"); err != nil || strings.TrimSpace(out) == "" {
		return // Traefik comes later
	}
	if !wildcardTLSInUse(cfg) {
		if out, err := kubectlRun(cfg, "delete", "tlsstores.traefik.io", "default", "-n", "traefik", "--ignore-not-found"); err != nil {
			fmt.Printf("  traefik: warn: TLSStore: %s\n", strings.TrimSpace(out))
		}
		return
	}
	fmt.Println("  traefik: applying TLSStore (default wildcard)")
	if err := manifestApply(cfg, manifest.CertManagerTLSStore, nil); err != nil {
		fmt.Printf("  traefik: warn: TLSStore: %v\n", err)
	}
}

func traefikApplyBasicAuth(deps *Deps, cfg core.Config) error {
	adminPass := strings.TrimSpace(envString(cfg, "ADMIN_UI_PASSWORD"))
	if adminPass == "" { // keep it across re-installs
		adminPass = existingSecretValue(cfg, "traefik", secretspkg.TraefikLogin, "password")
	}
	if adminPass == "" {
		adminPass = existingSecretValue(cfg, "traefik", "traefik-basic-auth", "password")
	}
	if adminPass == "" {
		adminPass = randPass(16)
	}
	entry, err := htpasswd("admin", adminPass)
	if err != nil {
		return fmt.Errorf("traefik: generate htpasswd: %w", err)
	}
	// Its own secret lets `proxkube secrets` (Zugänge) show the password later. It must not
	// be next to "users": Traefik rejects a basic-auth secret with more than one entry.
	if err := createOrUpdateSecret(cfg, "traefik", secretspkg.TraefikLogin, map[string]string{"username": "admin", "password": adminPass}); err != nil {
		return fmt.Errorf("traefik: store admin password: %w", err)
	}
	if err := createOrUpdateSecret(cfg, "traefik", "traefik-basic-auth", map[string]string{"users": entry}); err != nil {
		return fmt.Errorf("traefik: create basic-auth secret: %w", err)
	}
	fmt.Println("  traefik: admin UI user 'admin' – password: proxkube secrets (Desktop: Zugänge)")
	return nil
}

func traefikApplyDashboard(deps *Deps, cfg core.Config) error {
	if !envBool(cfg, "ADDON_TRAEFIK_DASHBOARD", false) {
		return nil
	}
	domain := clusterDomain(cfg)
	if domain == "" {
		return nil
	}
	fqdn := "traefik." + domain
	if err := manifestApply(cfg, manifest.TraefikDashboard, manifest.TraefikDashboardVars{
		FQDN:           fqdn,
		EDNSAnnotation: externalDNSAnnotation(cfg, fqdn),
	}); err != nil {
		return fmt.Errorf("traefik: apply dashboard ingressroute: %w", err)
	}
	fmt.Printf("  traefik: dashboard → https://%s/dashboard/\n", fqdn)
	return nil
}

func traefikApplyGatewayAPI(cfg core.Config) error {
	if !envBool(cfg, "GATEWAY_API", false) {
		return nil
	}
	const gwURL = "https://github.com/kubernetes-sigs/gateway-api/releases/download/v1.7.1/standard-install.yaml"
	fmt.Println("  traefik: installing Gateway API CRDs...")
	if out, err := kubectlRun(cfg, "apply", "-f", gwURL); err != nil {
		fmt.Printf("  traefik: warn: gateway CRDs: %s\n", out)
	}
	if err := manifestApply(cfg, manifest.TraefikGateway, nil); err != nil {
		return fmt.Errorf("traefik: apply gateway class: %w", err)
	}
	fmt.Println("  traefik: Gateway API enabled — GatewayClass 'traefik' ready")
	return nil
}

// ── flux ──────────────────────────────────────────────────────────────────────

const fluxURL = "https://github.com/fluxcd/flux2/releases/download/v2.10.2/install.yaml"

// FluxInstall applies the manifest of the Flux release and waits until its
// controllers run. Which repository they follow is set up with the flux
// program: flux bootstrap.
func FluxInstall(cfg core.Config) error {
	fmt.Println("  flux: applying the release v2.10.2…")
	if out, err := kubectlRun(cfg, "apply", "--server-side", "--force-conflicts", "-f", fluxURL); err != nil {
		return fmt.Errorf("flux: %w: %s", err, strings.TrimSpace(out))
	}
	if out, err := kubectlRun(cfg, "wait", "-n", "flux-system", "--for=condition=Available", "deployment", "--all", "--timeout=5m"); err != nil {
		return fmt.Errorf("flux: the controllers do not start: %w: %s", err, strings.TrimSpace(out))
	}
	fmt.Println("  flux: ✓ ready. Connect it with a repository: flux bootstrap --help")
	return nil
}

// ── metallb ───────────────────────────────────────────────────────────────────

// MetallbPostInstall applies the MetalLB IPAddressPool when configured.
func MetallbPostInstall(cfg core.Config) error {
	ipRange := strings.TrimSpace(envString(cfg, "METALLB_IP_RANGE"))
	if ipRange == "" {
		fmt.Println("  metallb: METALLB_IP_RANGE not set, skipping IPAddressPool")
		return nil
	}
	fmt.Printf("  metallb: applying IPAddressPool (%s)\n", ipRange)
	return manifestApply(cfg, manifest.MetallbPool, manifest.MetallbVars{
		IPRange: ipRange,
	})
}

// ── cert-manager ──────────────────────────────────────────────────────────────

// tryRestoreWildcardTLS reads the TLS backup written during a previous destroy.
func tryRestoreWildcardTLS(cfg core.Config) bool {
	backupPath := filepath.Join(cfg.LogDir, cfg.ClusterName+"-wildcard-tls.yaml")
	data, err := os.ReadFile(backupPath)
	if err != nil {
		return false
	}
	var tlsCrt, tlsKey string
	for _, line := range strings.Split(string(data), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			switch k {
			case "TLS_CRT":
				tlsCrt = strings.TrimSpace(v)
			case "TLS_KEY":
				tlsKey = strings.TrimSpace(v)
			}
		}
	}
	if tlsCrt == "" || tlsKey == "" {
		fmt.Printf("  cert-manager: warn: TLS backup at %s is empty or corrupt\n", backupPath)
		return false
	}
	cfDomain := strings.TrimSpace(envString(cfg, "CLOUDFLARE_DOMAIN"))
	if cfDomain == "" {
		return false
	}
	ensureNamespace(cfg, "traefik")
	if err := manifestApply(cfg, manifest.CertManagerTLSRestore, manifest.TLSRestoreVars{
		TLSCrt:       tlsCrt,
		TLSKey:       tlsKey,
		DomainDashed: strings.ReplaceAll(cfDomain, ".", "-"),
		CommonName:   "*." + cfDomain,
		AltNames:     cfDomain + ",*." + cfDomain,
	}); err != nil {
		fmt.Printf("  cert-manager: warn: TLS restore failed: %v\n", err)
		return false
	}
	fmt.Printf("  cert-manager: ✓ wildcard-tls restored from backup — ACME request skipped\n")
	return true
}

// CertManagerPostInstall configures cert-manager issuers and certificates.
func CertManagerPostInstall(cfg core.Config) error {
	tryRestoreWildcardTLS(cfg)

	fmt.Println("  cert-manager: waiting for webhook to be ready…")
	if err := waitForDeploymentReady(cfg, "cert-manager", "cert-manager-webhook", 2*time.Minute); err != nil {
		fmt.Printf("  cert-manager: warn: webhook readiness check: %v\n", err)
	}

	cfDomain := strings.TrimSpace(envString(cfg, "CLOUDFLARE_DOMAIN"))
	cfToken := strings.TrimSpace(envString(cfg, "CLOUDFLARE_API_TOKEN"))
	cfEmail := strings.TrimSpace(envString(cfg, "CLOUDFLARE_EMAIL"))

	if cfDomain != "" && cfToken != "" {
		fmt.Println("  cert-manager: applying Cloudflare API token secret")
		if err := manifestApply(cfg, manifest.CertManagerCFToken, manifest.CloudflareTokenVars{
			CloudflareAPIToken: cfToken,
		}); err != nil {
			return fmt.Errorf("cert-manager: cloudflare secret: %w", err)
		}
		fmt.Println("  cert-manager: applying DNS01 ClusterIssuers")
		if err := manifestApply(cfg, manifest.CertManagerDNS01, manifest.CertManagerDNS01Vars{
			CloudflareEmail:  cfEmail,
			CloudflareDomain: cfDomain,
		}); err != nil {
			return fmt.Errorf("cert-manager: dns01 issuers: %w", err)
		}
		// The wildcard Certificate lives in the traefik namespace so the
		// rendered Secret is right where Traefik expects it for
		// TLSStore/Ingress consumption. cert-manager runs before traefik
		// in the install order, though, so the namespace doesn't exist
		// yet when this apply fires — kubectl returns NotFound and the
		// whole addon errors. Pre-create it idempotently.
		ensureNamespace(cfg, "traefik")
		fmt.Println("  cert-manager: applying wildcard certificate")
		if err := manifestApply(cfg, manifest.CertManagerWildcard, manifest.WildcardCertVars{
			CloudflareDomain: cfDomain,
			DomainDashed:     strings.ReplaceAll(cfDomain, ".", "-"),
		}); err != nil {
			return fmt.Errorf("cert-manager: wildcard certificate: %w", err)
		}
		applyTLSStore(cfg)
	} else {
		acmeEmail := strings.TrimSpace(envString(cfg, "ADDON_TRAEFIK_ACME_EMAIL"))
		if acmeEmail != "" {
			fmt.Println("  cert-manager: applying HTTP01 ClusterIssuer")
			if err := manifestApply(cfg, manifest.CertManagerHTTP01, manifest.CertManagerHTTP01Vars{
				ACMEEmail: acmeEmail,
			}); err != nil {
				return fmt.Errorf("cert-manager: http01 issuer: %w", err)
			}
		}
	}
	return nil
}

// ── falco ─────────────────────────────────────────────────────────────────────

// FalcoPostInstall deploys the opt-in responder CronJob when configured.
func FalcoPostInstall(cfg core.Config) error {
	mode := falcoResponseMode(cfg)
	if mode == "off" {
		return nil
	}
	fmt.Printf("  falco: deploying responder CronJob (mode=%s)\n", mode)
	if err := manifestApply(cfg, manifest.FalcoResponder, manifest.FalcoResponderVars{
		ResponseMode: mode,
	}); err != nil {
		fmt.Printf("  falco: warn: responder: %v\n", err)
	}
	return nil
}

// ── kyverno ───────────────────────────────────────────────────────────────────

// KyvernoPostInstall applies Kyverno policies.
func KyvernoPostInstall(cfg core.Config) error {
	fmt.Println("  kyverno: applying ValidatingPolicies")
	if err := manifestApply(cfg, manifest.KyvernoPolicies, nil); err != nil {
		return err
	}
	if envBool(cfg, "KYVERNO_RESTRICT_PRIVILEGED_NS", true) {
		fmt.Println("  kyverno: applying restrict-privileged-namespaces policy (Audit mode)")
		if err := manifestApply(cfg, manifest.KyvernoRestrictPrivilegedNS, nil); err != nil {
			fmt.Printf("  kyverno: warn: restrict-privileged-namespaces: %v\n", err)
		}
	}
	return nil
}

// ── external-dns ──────────────────────────────────────────────────────────────

// ExternalDNSPostInstall patches the ClusterRole and logs ingresses.
func ExternalDNSPostInstall(deps *Deps, cfg core.Config) error {
	ednsPathClusterRole(cfg)
	ednsLogIngresses(cfg)
	fmt.Println("  external-dns: records appear in Cloudflare within ~60s after controller startup")

	if domain := clusterDomain(cfg); domain != "" {
		fmt.Printf("  external-dns: patching CoreDNS for hairpin DNS (%s)…\n", domain)
		if err := deps.UKPatchCoreDNS(cfg, domain); err != nil {
			fmt.Printf("  external-dns: warn: coredns patch: %v\n", err)
		}
	}
	return nil
}

func ednsPathClusterRole(cfg core.Config) {
	fmt.Println("  external-dns: patching ClusterRole for Traefik IngressRoute support")
	patch := []byte(`[
  {"op":"add","path":"/rules/-","value":{"apiGroups":["traefik.io"],"resources":["ingressroutes","ingressroutetcps","ingressrouteudps"],"verbs":["get","list","watch"]}},
  {"op":"add","path":"/rules/-","value":{"apiGroups":["traefik.containo.us"],"resources":["ingressroutes","ingressroutetcps","ingressrouteudps"],"verbs":["get","list","watch"]}}
]`)
	patchClient, perr := core.NewK8sClient(cfg)
	if perr != nil {
		fmt.Printf("  external-dns: warn: k8s client: %v\n", perr)
		return
	}
	pCtx, pCancel := context.WithTimeout(context.Background(), 15*time.Second)
	_, err := patchClient.RbacV1().ClusterRoles().Patch(pCtx,
		"external-dns", types.JSONPatchType, patch, metav1.PatchOptions{})
	pCancel()
	if err != nil {
		fmt.Printf("  external-dns: warn: clusterrole patch: %v\n", err)
	}
}

func ednsLogIngresses(cfg core.Config) {
	fmt.Println("  external-dns: scanning existing Ingress resources to sync…")
	client, cerr := core.NewK8sClient(cfg)
	if cerr != nil {
		fmt.Println("  external-dns: no Ingress resources found yet — DNS records will be created as you install addons")
		return
	}
	listCtx, listCancel := context.WithTimeout(context.Background(), 15*time.Second)
	ings, ierr := client.NetworkingV1().Ingresses("").List(listCtx, metav1.ListOptions{})
	listCancel()
	var found bool
	if ierr == nil {
		var header bool
		for _, ing := range ings.Items {
			var hosts []string
			for _, r := range ing.Spec.Rules {
				if r.Host != "" {
					hosts = append(hosts, r.Host)
				}
			}
			if len(hosts) == 0 {
				continue
			}
			if !header {
				fmt.Println("  external-dns: the following domains will be registered in Cloudflare:")
				header = true
			}
			fmt.Printf("    %-30s  %s/%s\n", strings.Join(hosts, " "), ing.Namespace, ing.Name)
			found = true
		}
	}
	if !found {
		fmt.Println("  external-dns: no Ingress resources found yet — DNS records will be created as you install addons")
	}
}

// ── external-secrets ─────────────────────────────────────────────────────────

// ExternalSecretsPostInstall configures the ClusterSecretStore for Vault
// and creates the vault-eso-token Secret that the store references.
func ExternalSecretsPostInstall(cfg core.Config) error {
	if !envBool(cfg, "ADDON_VAULT", false) {
		fmt.Println("  external-secrets: ADDON_VAULT not set, skipping ClusterSecretStore")
		return nil
	}
	fmt.Println("  external-secrets: waiting 10s for CRDs to be established...")
	time.Sleep(10 * time.Second)

	apiVer := "external-secrets.io/v1beta1"
	if client, err := core.NewK8sClient(cfg); err == nil {
		if res, err := client.Discovery().ServerResourcesForGroupVersion("external-secrets.io/v1"); err == nil {
			for _, r := range res.APIResources {
				if r.Name == "clustersecretstores" {
					apiVer = "external-secrets.io/v1"
					break
				}
			}
		}
	}
	fmt.Println("  external-secrets: applying ClusterSecretStore for Vault")
	if err := manifestApply(cfg, manifest.ExternalSecretsStore, manifest.ClusterSecretStoreVars{
		APIVersion: apiVer,
	}); err != nil {
		return err
	}

	// Create a dedicated Vault token for ESO and store it as the K8s Secret
	// that the ClusterSecretStore references.
	if err := esoCreateVaultToken(cfg); err != nil {
		fmt.Printf("  external-secrets: warn: vault-eso-token: %v\n", err)
	}
	return nil
}

// esoCreateVaultToken creates a Vault policy with read-only access to the kv-v2
// secret engine, generates a periodic token bound to that policy, and stores it
// in the K8s Secret vault-eso-token/external-secrets that ClusterSecretStore reads.
func esoCreateVaultToken(cfg core.Config) error {
	rootToken := vaultReadRootToken(cfg)
	if rootToken == "" {
		return fmt.Errorf("root token not found — run 'proxkube vault init' first")
	}

	script := fmt.Sprintf(`set -e
export VAULT_TOKEN='%s'
export VAULT_ADDR='http://127.0.0.1:8200'

vault policy write eso-reader - <<'POLICY'
path "secret/data/*"     { capabilities = ["read","list"] }
path "secret/metadata/*" { capabilities = ["read","list"] }
POLICY

vault token create \
  -policy=eso-reader \
  -period=24h \
  -renewable=true \
  -format=json | grep '"client_token"' | sed 's/.*"client_token": *"\([^"]*\)".*/\1/'
`, rootToken)

	out, err := kubectlRunTimeout(cfg, 60*time.Second,
		"exec", "-n", "vault", "vault-0", "--", "/bin/sh", "-c", script)
	if err != nil {
		return fmt.Errorf("vault exec: %w\n%s", err, out)
	}

	token := ""
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "hvs.") || strings.HasPrefix(line, "s.") {
			token = line
		}
	}
	if token == "" {
		return fmt.Errorf("could not parse token from output: %q", out)
	}

	if err := createOrUpdateSecret(cfg, "external-secrets", "vault-eso-token",
		map[string]string{"token": token}); err != nil {
		return fmt.Errorf("create secret: %w", err)
	}
	fmt.Println("  external-secrets: vault-eso-token Secret created")

	// ESO caches the failed-status of a ClusterSecretStore that referenced a
	// missing token Secret — without a controller restart it never retries.
	if _, err := kubectlRun(cfg, "rollout", "restart",
		"deployment/external-secrets", "-n", "external-secrets"); err != nil {
		fmt.Printf("  external-secrets: warn: rollout restart: %v\n", err)
	}
	return nil
}

// ── longhorn ──────────────────────────────────────────────────────────────────

func longhornWaitSchedulable(cfg core.Config) {
	fmt.Println("  longhorn: waiting for storage nodes to be schedulable…")
	restCfg, err := clientcmd.BuildConfigFromFlags("", cfg.KubeconfigPath)
	if err != nil {
		fmt.Println("  longhorn: warn: kubeconfig load failed, skipping wait")
		return
	}
	dc, err := dynamic.NewForConfig(restCfg)
	if err != nil {
		fmt.Println("  longhorn: warn: dynamic client failed, skipping wait")
		return
	}
	gvr := schema.GroupVersionResource{Group: "longhorn.io", Version: "v1beta2", Resource: "nodes"}
	nodeGVR := schema.GroupVersionResource{Version: "v1", Resource: "nodes"}
	for i := 0; i < 30; i++ {
		listCtx, listCancel := context.WithTimeout(context.Background(), 10*time.Second)
		list, err := dc.Resource(gvr).Namespace("longhorn-system").List(listCtx, metav1.ListOptions{})
		// Longhorn registers its node objects one by one; without the
		// expected count the wait ended as soon as the first worker showed up.
		want := 1
		if k8sNodes, nerr := dc.Resource(nodeGVR).List(listCtx, metav1.ListOptions{}); nerr == nil {
			want = max(1, storageNodeCount(k8sNodes.Items))
		}
		listCancel()
		if err == nil && len(list.Items) >= want && longhornAllSchedulable(list.Items) {
			fmt.Printf("  longhorn: ✓ %d node(s) schedulable\n", len(list.Items))
			return
		}
		time.Sleep(10 * time.Second)
	}
	fmt.Println("  longhorn: warn: nodes not all schedulable after 5 min, continuing anyway")
}

// storageNodeCount counts the Kubernetes nodes Longhorn can run on: those
// without a NoSchedule/NoExecute taint (control planes carry one).
func storageNodeCount(nodes []unstructured.Unstructured) int {
	n := 0
	for _, node := range nodes {
		taints, _, _ := nestedSliceFromUnstructured(node.Object, "spec", "taints")
		tainted := false
		for _, t := range taints {
			tm, _ := t.(map[string]any)
			if tm["effect"] == "NoSchedule" || tm["effect"] == "NoExecute" {
				tainted = true
				break
			}
		}
		if !tainted {
			n++
		}
	}
	return n
}

func longhornAllSchedulable(items []unstructured.Unstructured) bool {
	for _, n := range items {
		conds, _, _ := nestedSliceFromUnstructured(n.Object, "status", "conditions")
		if !longhornNodeSchedulable(conds) {
			return false
		}
	}
	return true
}

func longhornNodeSchedulable(conds []any) bool {
	for _, c := range conds {
		cm, _ := c.(map[string]any)
		if cm["type"] == "Schedulable" && cm["status"] == "True" {
			return true
		}
	}
	return false
}

func nestedSliceFromUnstructured(obj map[string]any, path ...string) ([]any, bool, error) {
	var cur any = obj
	for _, p := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false, nil
		}
		cur = m[p]
	}
	s, ok := cur.([]any)
	return s, ok, nil
}

// longhornReleaseOnNodeDown sets the policy in a Longhorn that is already
// installed: the values of the chart only count for new settings.
func longhornReleaseOnNodeDown(cfg core.Config) {
	const setting = "node-down-pod-deletion-policy"
	now, err := kubectl.Run(cfg, "-n", "longhorn-system", "get", "settings.longhorn.io", setting, "-o", "jsonpath={.value}")
	if err != nil || strings.TrimSpace(now) != "do-nothing" {
		return
	}
	if out, err := kubectl.Run(cfg, "-n", "longhorn-system", "patch", "settings.longhorn.io", setting, "--type", "merge", "-p", `{"value":"`+longhornNodeDownPolicy+`"}`); err != nil {
		fmt.Printf("  longhorn: warn: %s: %s\n", setting, strings.TrimSpace(out))
		return
	}
	fmt.Println("  longhorn: ✓ apps with data move to another node when theirs fails")
}

// LonghornPostInstall waits for schedulable nodes and creates an Ingress.
func LonghornPostInstall(deps *Deps, cfg core.Config) error {
	longhornWaitSchedulable(cfg)
	longhornReleaseOnNodeDown(cfg)

	domain := clusterDomain(cfg)
	if domain == "" {
		return nil
	}
	fqdn := "longhorn." + domain
	fmt.Printf("  longhorn: creating Ingress for %s\n", fqdn)
	authAnnotation := authentikForwardAuthAnnotation(cfg)
	if authAnnotation == "" {
		authAnnotation = "    traefik.ingress.kubernetes.io/router.middlewares: traefik-admin-auth@kubernetescrd\n"
	}
	return manifestApply(cfg, manifest.LonghornIngress, manifest.IngressVars{
		Name:             "longhorn",
		Namespace:        "longhorn-system",
		FQDN:             fqdn,
		ServiceName:      "longhorn-frontend",
		ServicePort:      80,
		IngressClassName: deps.AddonIngressClass(cfg, "longhorn"),
		IssuerAnnotation: issuerAnnotation(cfg),
		EDNSAnnotation:   externalDNSAnnotationFor(deps, cfg, fqdn, "longhorn"),
		AuthAnnotation:   authAnnotation,
		TLSSection:       tlsSection(cfg, fqdn),
	})
}

// ── hubble-ui ─────────────────────────────────────────────────────────────────

// HubbleUIRemove takes the address away and switches Hubble off in Cilium.
func HubbleUIRemove(deps *Deps, cfg core.Config) error {
	if out, err := kubectlRun(cfg, "delete", "ingress", "hubble-ui", "-n", "kube-system", "--ignore-not-found"); err != nil {
		return fmt.Errorf("hubble-ui: %w: %s", err, strings.TrimSpace(out))
	}
	out, err := deps.VMSSh(cfg, core.IncrementIPv4(cfg.CPIPStart, 0), "bash -lc 'cilium hubble disable 2>&1'")
	if err != nil {
		return fmt.Errorf("hubble-ui: cilium hubble disable: %w: %s", err, strings.TrimSpace(out))
	}
	hubbleTile(deps, cfg, false)
	fmt.Println("Hubble UI removed.")
	return nil
}

// hubbleTile shows or hides Hubble among the apps of authentik.
func hubbleTile(deps *Deps, cfg core.Config, show bool) {
	if !isAddonInstalled(deps, cfg, "authentik") || clusterDomain(cfg) == "" {
		return
	}
	hide := "True"
	if show {
		hide = "False"
	}
	script := "from authentik.core.models import Application\nApplication.objects.filter(slug='hubble-ui').update(meta_hide=" + hide + ")"
	if out, stderr, err := deps.ExecInFirstPod(cfg, "authentik", "app.kubernetes.io/component=worker",
		[]string{"python", "manage.py", "shell", "-c", script}, nil); err != nil {
		fmt.Printf("  hubble-ui: warn: tile in authentik: %v %s\n", err, withoutAuthentikLog(out+"\n"+stderr))
	}
}

// RunHubbleUIInstall enables Hubble UI and creates an Ingress.
func RunHubbleUIInstall(deps *Deps, cfg core.Config) error {
	// Hubble is part of Cilium; with another CNI there is nothing to install.
	if cni := strings.ToLower(strings.TrimSpace(cfg.CNIPlugin)); cni != "cilium" {
		if cni == "" {
			cni = "flannel"
		}
		return fmt.Errorf("hubble-ui needs the Cilium CNI (CNI_PLUGIN=cilium); this cluster uses %s", cni)
	}
	fmt.Println("  hubble-ui: enabling Hubble UI in Cilium…")
	cp1 := core.IncrementIPv4(cfg.CPIPStart, 0)
	out, err := deps.VMSSh(cfg, cp1, "bash -lc 'cilium hubble enable --ui 2>&1'")
	if strings.TrimSpace(out) != "" {
		fmt.Println(strings.TrimSpace(out))
	}
	if err != nil {
		return fmt.Errorf("hubble-ui: cilium hubble enable: %w", err)
	}

	domain := clusterDomain(cfg)
	if domain == "" {
		fmt.Println("  hubble-ui: no domain configured, skipping Ingress")
		return nil
	}
	fqdn := "hubble." + domain
	fmt.Printf("  hubble-ui: creating Ingress for %s\n", fqdn)
	if err := manifestApply(cfg, manifest.HubbleUIIngress, manifest.IngressVars{
		Name:             "hubble-ui",
		Namespace:        "kube-system",
		FQDN:             fqdn,
		ServiceName:      "hubble-ui",
		ServicePort:      80,
		IngressClassName: deps.AddonIngressClass(cfg, "hubble-ui"),
		IssuerAnnotation: issuerAnnotation(cfg),
		EDNSAnnotation:   externalDNSAnnotationFor(deps, cfg, fqdn, "hubble-ui"),
		AuthAnnotation:   authentikForwardAuthAnnotation(cfg),
		TLSSection:       tlsSection(cfg, fqdn),
	}); err != nil {
		return fmt.Errorf("hubble-ui: ingress: %w", err)
	}
	hubbleTile(deps, cfg, true)
	printAddonURL(deps, cfg, "hubble-ui")
	return nil
}

// ── tailscale ─────────────────────────────────────────────────────────────────

// TailscalePostInstall waits for the MagicDNS hostname and caches it.
func TailscalePostInstall(deps *Deps, cfg core.Config) error {
	if !deps.AnyAddonUsesTailnet(cfg) {
		return nil
	}
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return fmt.Errorf("tailscale post-install: kube client: %w", err)
	}
	fmt.Println("  tailscale: waiting for traefik-internal MagicDNS hostname…")
	const traefikNamespace = "traefik"
	const traefikInternalServiceName = "traefik-internal"
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	host, err := deps.WaitForTailnetHostname(ctx, client, traefikNamespace, traefikInternalServiceName)
	if err != nil {
		fmt.Printf("  tailscale: warn: MagicDNS hostname not yet available: %v\n", err)
		return nil
	}
	fmt.Printf("  tailscale: traefik-internal hostname cached: %s\n", host)
	storeCtx, storeCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer storeCancel()
	return deps.StoreTraefikInternalHostname(storeCtx, client, host)
}
