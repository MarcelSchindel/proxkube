package postinstall

// apps.go — post-install hooks for application addons:
// headlamp, uptime-kuma. Extracted from cmd/proxkube/addon_post_install_apps.go.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	addonpkg "github.com/MarcelSchindel/proxkube/internal/addon"
	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/manifest"
	"github.com/MarcelSchindel/proxkube/internal/observability/health"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// UKMonitor describes a single Uptime Kuma monitor entry.
type UKMonitor struct {
	Name   string
	Addon  string
	Extern string
	Intern string
}

// ── headlamp ──────────────────────────────────────────────────────────────────

// HeadlampPostInstall applies RBAC, Ingress, and prints the service-account token.
func HeadlampPostInstall(deps *Deps, cfg core.Config) error {
	fmt.Println("  headlamp: applying custom RBAC")
	if err := manifestApply(cfg, manifest.HeadlampRBAC, nil); err != nil {
		return fmt.Errorf("headlamp: rbac: %w", err)
	}

	domain := clusterDomain(cfg)
	if domain != "" {
		fqdn := "headlamp." + domain
		fmt.Printf("  headlamp: creating Ingress for %s\n", fqdn)
		if err := manifestApply(cfg, manifest.HeadlampIngress, manifest.HeadlampIngressVars{
			Domain:           fqdn,
			IngressClassName: deps.AddonIngressClass(cfg, "headlamp"),
			IssuerAnnotation: issuerAnnotation(cfg),
			EDNSAnnotation:   externalDNSAnnotationFor(deps, cfg, fqdn, "headlamp"),
			TLSSection:       tlsSection(cfg, fqdn),
		}); err != nil {
			return fmt.Errorf("headlamp: ingress: %w", err)
		}
	}

	fmt.Println("  headlamp: creating service account token")
	if err := manifestApply(cfg, manifest.HeadlampTokenSecret, nil); err != nil {
		fmt.Printf("  headlamp: warn: token secret: %v\n", err)
	} else {
		time.Sleep(3 * time.Second)
		if client, err := core.NewK8sClient(cfg); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			sec, gerr := client.CoreV1().Secrets("headlamp").Get(ctx, "headlamp-token", metav1.GetOptions{})
			cancel()
			if gerr == nil {
				if tok := sec.Data["token"]; len(tok) > 0 {
					fmt.Println("  headlamp: login token ready – see proxkube secrets (Desktop: Zugänge)")
				}
			}
		}
	}

	headlampConfigureOIDC(deps, cfg)
	return nil
}

// HeadlampEnsureOIDCPlaceholderSecret creates a placeholder
// `headlamp-oidc-credentials` Secret in the headlamp namespace IF none exists.
// Used as a PreInstall hook so `helm install --wait` doesn't deadlock on a
// pod that is stuck in CreateContainerConfigError because the env-var Secret
// referenced by the chart's externalSecret block doesn't exist yet.
// HeadlampPostInstall overwrites the placeholder with the real Authentik
// credentials.
func HeadlampEnsureOIDCPlaceholderSecret(cfg core.Config) error {
	if !envBool(cfg, "ADDON_AUTHENTIK", false) {
		return nil
	}
	ensureNamespace(cfg, "headlamp")
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return nil // best-effort: fall back to chart's own behaviour
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := client.CoreV1().Secrets("headlamp").Get(ctx, "headlamp-oidc-credentials", metav1.GetOptions{}); err == nil {
		return nil // already exists
	}
	return createOrUpdateSecret(cfg, "headlamp", "headlamp-oidc-credentials", map[string]string{
		"OIDC_CLIENT_ID":     "placeholder",
		"OIDC_CLIENT_SECRET": "placeholder",
		"OIDC_ISSUER_URL":    "https://placeholder.invalid",
		"OIDC_SCOPES":        "openid email groups profile",
	})
}

// headlampConfigureOIDC creates an Authentik OIDC application for Headlamp and
// writes the resulting credentials to the Secret `headlamp-oidc-credentials`,
// which the headlamp deployment loads via extraEnv valueFrom (defined in the
// helm values). Skipped if Authentik is not installed/reachable. Idempotent.
//
// GitOps-safe: the Secret is not committed to the GitOps repo, so ArgoCD does
// not see drift when proxkube updates it. The committed helm values reference
// the Secret keys but never contain the credentials themselves.
//
// After login, Headlamp uses the user's OIDC ID token as the kubeconfig token —
// the cluster's existing oidc-k8s-admins ClusterRoleBinding (created by
// proxkube's OIDC setup) gates access to k8s-admins members.
func headlampConfigureOIDC(deps *Deps, cfg core.Config) {
	if !envBool(cfg, "ADDON_AUTHENTIK", false) {
		return
	}
	domain := clusterDomain(cfg)
	if domain == "" {
		return
	}
	if _, _, err := deps.ExecInFirstPod(cfg, "authentik",
		"app.kubernetes.io/component=worker", []string{"echo", "ok"}, nil); err != nil {
		fmt.Println("  headlamp: Authentik not reachable, skipping OIDC setup")
		return
	}

	fmt.Println("  headlamp: configuring Authentik OIDC auth…")
	headlampFQDN := "headlamp." + domain
	redirectURI := "https://" + headlampFQDN + "/oidc-callback"

	// Headlamp uses the OIDC ID token as its kubeconfig token, so kube-apiserver
	// must accept it — i.e., it must come from the SAME Authentik app that
	// kube-apiserver is configured with via the OIDC kubectl setup
	// (the `kubernetes` app). A separate `headlamp` app would issue tokens
	// with a different `iss` claim and kube-apiserver would reject them.
	clientID, clientSecret, err := AuthentikAddRedirectAndGetCreds(cfg, redirectURI)
	if err != nil {
		fmt.Println("  headlamp: warn: kubernetes Authentik app not found — run the OIDC kubectl setup first, then re-run 'addon install headlamp'")
		return
	}
	fmt.Printf("  headlamp: using kubernetes Authentik app (client_id=%s) + added redirect URI\n", clientID)

	issuerURL := "https://auth." + domain + "/application/o/kubernetes/"
	if err := createOrUpdateSecret(cfg, "headlamp", "headlamp-oidc-credentials", map[string]string{
		// Key names match the env-var names the chart's container expects
		// (so the chart's envFrom: secretRef: ... loads them directly as env).
		"OIDC_CLIENT_ID":     clientID,
		"OIDC_CLIENT_SECRET": clientSecret,
		"OIDC_ISSUER_URL":    issuerURL,
		"OIDC_SCOPES":        "openid email groups profile",
	}); err != nil {
		fmt.Printf("  headlamp: warn: write Secret: %v\n", err)
		return
	}

	if _, err := kubectlRun(cfg, "rollout", "restart",
		"deployment/headlamp", "-n", "headlamp"); err != nil {
		fmt.Printf("  headlamp: warn: rollout restart: %v\n", err)
	}
	fmt.Println("  headlamp: ✓ OIDC configured — k8s-admins members can log in via Authentik")
	fmt.Printf("  headlamp: open https://%s/ → Sign In → Authentik\n", headlampFQDN)
}

// ── uptime-kuma ───────────────────────────────────────────────────────────────

// UptimeKumaPostInstall waits for the pod, builds monitors, and calls SetupUptimeKuma.
func UptimeKumaPostInstall(deps *Deps, cfg core.Config) error {
	domain := clusterDomain(cfg)

	if !UKWaitPodReady(cfg) {
		return nil
	}
	time.Sleep(5 * time.Second)

	monitors := UKBuildMonitors(deps, cfg, domain)
	if len(monitors) == 0 {
		fmt.Println("  uptime-kuma: no addon URLs to monitor")
		return nil
	}

	username, password := UKStoredCredentials(cfg)
	if username == "" {
		username, password = UKResolveCredentials(cfg)
	}
	if deps.SetupUptimeKuma != nil {
		if err := deps.SetupUptimeKuma(cfg, username, password, monitors); err != nil {
			fmt.Printf("  uptime-kuma: warn: setup failed: %v\n", err)
		}
	}

	if err := createOrUpdateSecret(cfg, "uptime-kuma", "uptime-kuma-credentials",
		map[string]string{"username": username, "password": password}); err != nil {
		fmt.Printf("  uptime-kuma: warn: store credentials secret: %v\n", err)
	}

	fmt.Printf("  uptime-kuma: admin user %s – password: see proxkube secrets (Desktop: Zugänge)\n", username)
	return nil
}

// UKWaitPodReady polls until the uptime-kuma pod is ready (max 5 min).
func UKWaitPodReady(cfg core.Config) bool {
	fmt.Println("  uptime-kuma: waiting for pod readiness…")
	client, clientErr := core.NewK8sClient(cfg)
	for i := 0; i < 30 && clientErr == nil; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		pods, err := client.CoreV1().Pods("uptime-kuma").List(ctx, metav1.ListOptions{
			LabelSelector: "app=uptime-kuma",
		})
		cancel()
		if err == nil && len(pods.Items) > 0 && len(pods.Items[0].Status.ContainerStatuses) > 0 &&
			pods.Items[0].Status.ContainerStatuses[0].Ready {
			return true
		}
		time.Sleep(10 * time.Second)
	}
	fmt.Println("  uptime-kuma: warn: pod not ready after 5 min, skipping monitor setup")
	return false
}

// UKBuildMonitors returns the list of monitors for installed addons.
func UKBuildMonitors(deps *Deps, cfg core.Config, domain string) []UKMonitor {
	installed := installedAddonSet(deps, cfg)
	if deps.AddonChecks == nil {
		return nil
	}
	var monitors []UKMonitor
	for _, c := range deps.AddonChecks(cfg, domain) {
		if m, ok := buildMonitor(c, installed, domain); ok {
			monitors = append(monitors, m)
		}
	}
	if deps.AppMonitors != nil {
		monitors = append(monitors, deps.AppMonitors(cfg, domain)...)
	}
	return monitors
}

func installedAddonSet(deps *Deps, cfg core.Config) map[string]bool {
	installed := map[string]bool{}
	if rows, err := deps.FetchAddonStatus(cfg); err == nil {
		for _, r := range rows {
			if r.Status == "installed" {
				installed[r.Name] = true
			}
		}
	}
	return installed
}

func buildMonitor(c health.AddonCheck, installed map[string]bool, domain string) (UKMonitor, bool) {
	if c.Addon == "uptime-kuma" || !installed[c.Addon] {
		return UKMonitor{}, false
	}
	m := UKMonitor{Name: c.Label, Addon: c.Addon}
	if domain != "" && c.URL != "" {
		m.Extern = c.URL
	}
	if intern := AddonInternURL(c.Addon); intern != "" {
		m.Intern = intern
	}
	if m.Extern == "" && m.Intern == "" {
		return UKMonitor{}, false
	}
	return m, true
}

// UKResolveCredentials returns the admin username and password from env or defaults.
// UKStoredCredentials reads the admin login proxkube stored at the first
// install (Secret uptime-kuma/uptime-kuma-credentials). A reinstall must keep
// using it: the admin user already exists in the database with that password.
func UKStoredCredentials(cfg core.Config) (username, password string) {
	u, err1 := kubectlRun(cfg, "get", "secret", "uptime-kuma-credentials", "-n", "uptime-kuma", "-o", "jsonpath={.data.username}")
	p, err2 := kubectlRun(cfg, "get", "secret", "uptime-kuma-credentials", "-n", "uptime-kuma", "-o", "jsonpath={.data.password}")
	if err1 != nil || err2 != nil {
		return "", ""
	}
	ub, e1 := base64.StdEncoding.DecodeString(strings.TrimSpace(u))
	pb, e2 := base64.StdEncoding.DecodeString(strings.TrimSpace(p))
	if e1 != nil || e2 != nil || len(ub) == 0 || len(pb) == 0 {
		return "", ""
	}
	return string(ub), string(pb)
}

// UptimeKumaSyncMonitors adds monitors for every installed addon that does
// not have one yet (existing monitors are left alone). Runs after each addon
// install and from `proxkube uptime-kuma-sync`.
func UptimeKumaSyncMonitors(deps *Deps, cfg core.Config) error {
	if deps.SyncUptimeKuma == nil {
		return nil
	}
	username, password := ukLogin(cfg)
	if username == "" {
		return fmt.Errorf("no Uptime Kuma login known — set UPTIME_KUMA_ADMIN_USER and UPTIME_KUMA_ADMIN_PASS in the .env")
	}
	monitors := UKBuildMonitors(deps, cfg, clusterDomain(cfg))
	if len(monitors) == 0 {
		fmt.Println("  uptime-kuma: no addon URLs to monitor")
		return nil
	}
	return deps.SyncUptimeKuma(cfg, username, password, monitors)
}

// ukLogin: an account created by hand in the web UI wins, UPTIME_KUMA_ADMIN_USER/PASS.
func ukLogin(cfg core.Config) (username, password string) {
	username = strings.TrimSpace(envString(cfg, "UPTIME_KUMA_ADMIN_USER"))
	password = strings.TrimSpace(envString(cfg, "UPTIME_KUMA_ADMIN_PASS"))
	if username == "" || password == "" {
		return UKStoredCredentials(cfg)
	}
	return username, password
}

// UptimeKumaMonitorsOf returns the monitors of one add-on or app. Ask before it
// is removed, afterwards nobody knows its addresses.
func UptimeKumaMonitorsOf(deps *Deps, cfg core.Config, name string) []UKMonitor {
	var out []UKMonitor
	for _, m := range UKBuildMonitors(deps, cfg, clusterDomain(cfg)) {
		if m.Addon == name {
			out = append(out, m)
		}
	}
	return out
}

// UptimeKumaRemoveMonitors deletes monitors of something that is gone.
func UptimeKumaRemoveMonitors(deps *Deps, cfg core.Config, monitors []UKMonitor) error {
	if deps.RemoveUptimeKuma == nil || len(monitors) == 0 {
		return nil
	}
	username, password := ukLogin(cfg)
	if username == "" {
		return fmt.Errorf("no Uptime Kuma login known")
	}
	return deps.RemoveUptimeKuma(cfg, username, password, monitors)
}

func UKResolveCredentials(cfg core.Config) (username, password string) {
	username = strings.TrimSpace(envString(cfg, "UPTIME_KUMA_ADMIN_USER"))
	if username == "" {
		username = "admin"
	}
	password = strings.TrimSpace(envString(cfg, "UPTIME_KUMA_ADMIN_PASS"))
	if password == "" {
		password = randPass(16)
	}
	return username, password
}

// ── harbor ────────────────────────────────────────────────────────────────────

// HarborPostInstall patches the Helm-managed harbor Ingress with the
// external-dns annotations so Cloudflare DNS records are created automatically.
// The Harbor Helm chart creates the Ingress itself without these annotations.
func HarborPostInstall(deps *Deps, cfg core.Config) error {
	domain := clusterDomain(cfg)
	harborDomain := strings.TrimSpace(envString(cfg, "HARBOR_DOMAIN"))
	if harborDomain == "" && domain != "" {
		harborDomain = "harbor." + domain
	}
	if harborDomain == "" {
		return nil
	}

	// External-DNS annotations and the Recreate updateStrategy now live in
	// the helm values (harborValuesYAML) so ArgoCD reconciles them as part
	// of the chart-rendered manifests — no more kubectl annotate / kubectl
	// patch which ArgoCD would revert on every sync.

	// On first install we only see the password we generated in harborSetArgs
	// in the Goharbor chart's harbor-core Secret. Persist it to a stable
	// proxkube-managed Secret so it survives helm upgrades and so subsequent
	// installs can read it back from harborAdminPasswordFromSecret.
	if pw := harborAdminPassword(cfg); pw != "" && harborAdminPasswordFromSecret(cfg) == "" {
		harborPersistAdminPassword(cfg, pw)
		fmt.Println("  harbor: admin password persisted to harbor/" + harborAdminPasswordSecretName)
	}

	harborConfigureOIDC(deps, cfg, harborDomain)
	return nil
}

// harborConfigureOIDC creates an Authentik OIDC application for Harbor and
// PUTs the OIDC config to Harbor's REST API. k8s-admins → Harbor admin,
// other Authentik users get auto-onboarded as regular Harbor users.
// Idempotent. Skipped when Authentik is not installed/reachable or when
// the Harbor admin password cannot be discovered.
//
// The Harbor API call is made via Python in the authentik-server pod
// hitting Harbor's cluster-internal Service URL — we cannot make it from
// the proxkube binary on the Proxmox host because hairpin NAT to the
// host's own public IP doesn't work, and Harbor's Ingress is HTTP-only
// (TLS termination is intentionally disabled in the helm values).
func harborConfigureOIDC(deps *Deps, cfg core.Config, harborFQDN string) {
	if !envBool(cfg, "ADDON_AUTHENTIK", false) {
		return
	}
	if _, _, err := deps.ExecInFirstPod(cfg, "authentik",
		"app.kubernetes.io/component=worker", []string{"echo", "ok"}, nil); err != nil {
		fmt.Println("  harbor: Authentik not reachable, skipping OIDC setup")
		return
	}

	adminPass := harborAdminPassword(cfg)
	if adminPass == "" {
		fmt.Println("  harbor: warn: admin password not found — set HARBOR_ADMIN_PASSWORD in your .env to enable OIDC setup")
		return
	}

	domain := clusterDomain(cfg)
	if domain == "" {
		return
	}

	fmt.Println("  harbor: configuring Authentik OIDC auth…")
	redirectURIs := []string{"https://" + harborFQDN + "/c/oidc/callback"}

	clientID, clientSecret, err := AuthentikCreateOIDCApp(cfg, "harbor", redirectURIs)
	if err != nil {
		fmt.Printf("  harbor: warn: Authentik OIDC app: %v\n", err)
		return
	}
	fmt.Printf("  harbor: Authentik app created (client_id=%s)\n", clientID)

	if err := harborApplyOIDCViaPython(deps, cfg, adminPass, domain, clientID, clientSecret); err != nil {
		fmt.Printf("  harbor: warn: PUT /configurations: %v\n", err)
		return
	}
	fmt.Println("  harbor: ✓ OIDC configured — k8s-admins → Harbor admin, others → user (auto-onboarded)")
	fmt.Printf("  harbor: open https://%s/ → 'LOGIN VIA OIDC PROVIDER'\n", harborFQDN)
}

// harborApplyOIDCViaPython exec's into the authentik-server pod and uses
// Python's stdlib (urllib) to PUT the OIDC config to Harbor's cluster-internal
// API endpoint. Polls /api/v2.0/health for up to 5 minutes first so fresh
// installs have time for all Harbor components to roll out.
func harborApplyOIDCViaPython(deps *Deps, cfg core.Config, adminPass, domain, clientID, clientSecret string) error {
	payload, _ := json.Marshal(map[string]any{
		"auth_mode":          "oidc_auth",
		"oidc_name":          "Authentik",
		"oidc_endpoint":      "https://auth." + domain + "/application/o/harbor/",
		"oidc_client_id":     clientID,
		"oidc_client_secret": clientSecret,
		"oidc_scope":         "openid,profile,email,groups",
		"oidc_groups_claim":  "groups",
		"oidc_admin_group":   "k8s-admins",
		"oidc_user_claim":    "email",
		"oidc_auto_onboard":  true,
		"oidc_verify_cert":   true,
	})

	script := fmt.Sprintf(`
import sys, time, json, base64, urllib.request, urllib.error
url_health = "http://harbor-core.harbor.svc.cluster.local:80/api/v2.0/health"
url_config = "http://harbor-core.harbor.svc.cluster.local:80/api/v2.0/configurations"
auth = "Basic " + base64.b64encode(b"admin:%s").decode()

deadline = time.time() + 300
while time.time() < deadline:
    try:
        with urllib.request.urlopen(url_health, timeout=5) as r:
            if r.status < 500:
                break
    except Exception:
        pass
    time.sleep(3)
else:
    sys.stderr.write("ERROR: harbor /health did not respond within 5min\n")
    sys.exit(1)

body = %s
req = urllib.request.Request(url_config, data=body.encode(), method="PUT",
    headers={"Authorization": auth, "Content-Type": "application/json"})
try:
    with urllib.request.urlopen(req, timeout=30) as r:
        sys.stdout.write("HARBOR_OIDC_OK status=" + str(r.status) + "\n")
except urllib.error.HTTPError as e:
    sys.stderr.write("ERROR: " + str(e.code) + " " + e.read().decode() + "\n")
    sys.exit(1)
`, adminPass, fmt.Sprintf("%q", string(payload)))

	out, err := kubectlRunTimeout(cfg, 6*time.Minute,
		"exec", "-n", "authentik", "deploy/authentik-server", "--",
		"python", "-c", script,
	)
	if err != nil {
		return fmt.Errorf("python exec: %w\n%s", err, out)
	}
	if !strings.Contains(out, "HARBOR_OIDC_OK") {
		return fmt.Errorf("did not complete:\n%s", out)
	}
	return nil
}

// harborAdminPasswordSecretName is the proxkube-managed K8s secret holding the
// Harbor admin password. Persisted on the first install so subsequent installs
// reuse the same password (Harbor stores it in its DB at first init and
// ignores later helm `harborAdminPassword` changes).
const harborAdminPasswordSecretName = "harbor-admin-secret"

// harborAdminPassword returns the Harbor admin password — env var first,
// then the proxkube-managed Secret, then any Harbor-namespace Secret that
// carries HARBOR_ADMIN_PASSWORD as fallback (e.g. the Goharbor chart's
// `harbor-core` Secret on clusters that pre-date the proxkube-managed one).
func harborAdminPassword(cfg core.Config) string {
	if pw := strings.TrimSpace(envString(cfg, "HARBOR_ADMIN_PASSWORD")); pw != "" {
		return pw
	}
	if pw := harborAdminPasswordFromSecret(cfg); pw != "" {
		return pw
	}
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	secs, err := client.CoreV1().Secrets("harbor").List(ctx, metav1.ListOptions{})
	if err != nil {
		return ""
	}
	for _, s := range secs.Items {
		if pw, ok := s.Data["HARBOR_ADMIN_PASSWORD"]; ok && len(pw) > 0 {
			return strings.TrimSpace(string(pw))
		}
	}
	return ""
}

// harborAdminPasswordFromSecret reads the password from the proxkube-managed
// Secret (harbor/harbor-admin-secret), or returns "" if absent.
func harborAdminPasswordFromSecret(cfg core.Config) string {
	return existingSecretValue(cfg, "harbor", harborAdminPasswordSecretName, "password")
}

// existingSecretValue returns key from Secret ns/name if the cluster has it
// ("" otherwise). Used to keep generated credentials stable across
// re-installs and upgrades instead of generating new ones every time.
func existingSecretValue(cfg core.Config, ns, name, key string) string {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sec, err := client.CoreV1().Secrets(ns).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(sec.Data[key]))
}

// harborPersistAdminPassword writes the admin password to the proxkube-managed
// K8s Secret so subsequent installs reuse it.
func harborPersistAdminPassword(cfg core.Config, password string) {
	if password == "" {
		return
	}
	if err := createOrUpdateSecret(cfg, "harbor", harborAdminPasswordSecretName,
		map[string]string{"username": "admin", "password": password}); err != nil {
		fmt.Printf("  harbor: warn: persist admin secret: %v\n", err)
	}
}

// AddonInternURL returns the cluster-internal k8s service URL for an addon.
func AddonInternURL(addon string) string {
	switch addon {
	case "traefik":
		return "http://traefik.traefik.svc.cluster.local:80"
	case "argocd":
		return "http://argocd-server.argocd.svc.cluster.local:80"
	case "longhorn":
		return "http://longhorn-frontend.longhorn-system.svc.cluster.local:80"
	case "headlamp":
		return "http://headlamp.headlamp.svc.cluster.local:4466"
	case "monitoring":
		return "http://kube-prometheus-stack-grafana.monitoring.svc.cluster.local:80"
	case "loki":
		return "http://loki.monitoring.svc.cluster.local:3100/ready"
	case "authentik":
		return "http://authentik-server.authentik.svc.cluster.local:80/-/health/live/"
	case "vaultwarden":
		return "http://vaultwarden.vaultwarden.svc.cluster.local:80"
	case "hubble-ui":
		return "http://hubble-ui.kube-system.svc.cluster.local:80"
	case "harbor":
		return "http://harbor-portal.harbor.svc.cluster.local:80"
	case "vault":
		return "http://vault.vault.svc.cluster.local:8200/v1/sys/health"
	case "gitea":
		return "http://gitea-http.gitea.svc.cluster.local:3000"
	case "woodpecker":
		return "http://woodpecker-server.woodpecker.svc.cluster.local:80"
	case "alertmanager":
		return "http://kube-prometheus-stack-alertmanager.monitoring.svc.cluster.local:9093"
	}
	return ""
}

// ── homepage ──────────────────────────────────────────────────────────────────

// HomepagePostInstall ensures Homepage's ConfigMap holds an up-to-date
// services.yaml derived from the currently-installed addons. The chart's
// values.yaml carries an empty default; this hook patches the rendered
// ConfigMap so adding/removing addons later refreshes the dashboard.
// Also persists the Proxmox API token to a Secret that the Homepage Pod
// loads via envFrom — so the Proxmox tile can authenticate.
func HomepagePostInstall(deps *Deps, cfg core.Config) error {
	domain := clusterDomain(cfg)
	if domain == "" {
		return nil
	}
	homepagePersistProxmoxToken(cfg)

	servicesYAML := buildHomepageServicesYAML(deps, cfg, domain)
	if servicesYAML == "" {
		return nil
	}
	patch := `{"data":{"services.yaml":` + jsonQuote(servicesYAML) + `}}`
	out, err := kubectlRun(cfg, "patch", "configmap", "homepage", "-n", "homepage",
		"--type=merge", "--patch", patch)
	if err != nil {
		fmt.Printf("  homepage: warn: services.yaml patch: %v\n", err)
		return nil
	}
	if strings.Contains(out, "(no change)") {
		return nil
	}
	if _, err := kubectlRun(cfg, "rollout", "restart",
		"deployment/homepage", "-n", "homepage"); err != nil {
		fmt.Printf("  homepage: warn: rollout restart: %v\n", err)
	}
	fmt.Printf("  homepage: ✓ dashboard ready at https://home.%s\n", domain)
	return nil
}

// HomepageRefresh brings the tiles up to date after an add-on came or went.
func HomepageRefresh(deps *Deps, cfg core.Config) {
	if out, err := kubectlRun(cfg, "get", "deploy", "homepage", "-n", "homepage", "-o", "name", "--ignore-not-found"); err != nil || strings.TrimSpace(out) == "" {
		return
	}
	if err := HomepagePostInstall(deps, cfg); err != nil {
		fmt.Printf("  homepage: warn: %v\n", err)
	}
}

// HomepageEnsureProxmoxPlaceholderSecret creates the homepage-proxmox Secret
// (with a placeholder value) BEFORE helm install runs, so the Pod doesn't
// deadlock on a missing envFrom reference while helm --wait is blocking.
// HomepagePostInstall later overwrites the placeholder with the real token.
// No-op when the Proxmox API token is not configured (chart values then
// won't render the envFrom block either).
func HomepageEnsureProxmoxPlaceholderSecret(cfg core.Config) error {
	if strings.TrimSpace(envString(cfg, "PROXMOX_API_TOKEN_SECRET")) == "" {
		return nil
	}
	ensureNamespace(cfg, "homepage")
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := client.CoreV1().Secrets("homepage").Get(ctx, "homepage-proxmox", metav1.GetOptions{}); err == nil {
		return nil
	}
	return createOrUpdateSecret(cfg, "homepage", "homepage-proxmox", map[string]string{
		"HOMEPAGE_VAR_PROXMOX_PASS": "placeholder",
	})
}

// homepagePersistProxmoxToken creates the Secret `homepage-proxmox` carrying
// the Proxmox API token under the env-var name HOMEPAGE_VAR_PROXMOX_PASS so
// the Proxmox service tile in services.yaml (which references
// {{HOMEPAGE_VAR_PROXMOX_PASS}}) can authenticate. No-op when the token is
// not configured.
func homepagePersistProxmoxToken(cfg core.Config) {
	token := strings.TrimSpace(envString(cfg, "PROXMOX_API_TOKEN_SECRET"))
	if token == "" {
		return
	}
	if err := createOrUpdateSecret(cfg, "homepage", "homepage-proxmox", map[string]string{
		"HOMEPAGE_VAR_PROXMOX_PASS": token,
	}); err != nil {
		fmt.Printf("  homepage: warn: persist proxmox token: %v\n", err)
	}
}

// buildHomepageServicesYAML emits a Homepage-compatible services.yaml that
// groups every installed addon with a public web UI under category headers
// (Infrastructure / Observability / GitOps / Security / Apps).
func buildHomepageServicesYAML(deps *Deps, cfg core.Config, domain string) string {
	type svc = homepageSvc
	groups := map[string][]svc{}
	there := installedAddons(deps, cfg)

	// addK8s registers a tile for an installed addon. namespace + app or
	// podSelector enable Homepage's kubernetes integration to render pod
	// CPU/memory stats on the tile (requires metrics-server). When app
	// is set, Homepage selects pods via app.kubernetes.io/name=<app>.
	// When podSelector is set, it overrides app and lets us match pods
	// by the chart's actual labels (legacy `app=…`, multi-label combos
	// like name+component, etc.). Pass app="" when supplying podSelector.
	addK8s := func(group, name, sub, desc, icon, namespace, app, podSelector string) {
		if !there(name) {
			return
		}
		fqdn := sub + "." + domain
		group = homepageText(deps, group)
		groups[group] = append(groups[group], svc{
			Name: niceName(name), URL: "https://" + fqdn, Desc: homepageText(deps, desc), Icon: icon,
			Namespace: namespace, App: app, PodSelector: podSelector,
		})
	}
	// Hypervisor — Proxmox tile with live stats widget (CPU/Memory/VMs/LXC).
	// Only render when API credentials + host are configured. password is a
	// Homepage env-var placeholder resolved at runtime from the K8s Secret
	// homepage-proxmox (loaded via envFrom in helm values).
	if tile, ok := homepageProxmoxTile(cfg); ok {
		servers := homepageText(deps, "Hypervisor")
		groups[servers] = append(groups[servers], tile)
	}

	// Infrastructure
	if envBool(cfg, "ADDON_TRAEFIK_DASHBOARD", false) {
		addK8s("Infrastructure", "traefik", "traefik", "Ingress controller dashboard", "traefik.png", "traefik", "traefik", "")
	}
	// Longhorn UI uses legacy `app=longhorn-ui` label, not app.kubernetes.io/name.
	addK8s("Infrastructure", "longhorn", "longhorn", "Distributed block storage", "longhorn.png", "longhorn-system", "longhorn-ui", "app=longhorn-ui")
	// GitOps
	addK8s("GitOps", "gitea", "git", "Self-hosted Git server", "gitea.png", "gitea", "gitea", "")
	addK8s("GitOps", "argocd", "argocd", "GitOps continuous delivery", "argo-cd.png", "argocd", "argocd-server", "")
	// Woodpecker chart labels server pods as name=server, instance=woodpecker.
	addK8s("GitOps", "woodpecker", "ci", "CI/CD pipelines", "woodpecker-ci.png", "woodpecker", "server", "app.kubernetes.io/instance=woodpecker,app.kubernetes.io/name=server")
	// Observability
	addK8s("Observability", "monitoring", "grafana", "Dashboards & metrics", "grafana.png", "monitoring", "grafana", "")
	// Uptime Kuma chart uses legacy `app=uptime-kuma`.
	addK8s("Observability", "uptime-kuma", "status", "Status page & uptime monitoring", "uptime-kuma.png", "uptime-kuma", "uptime-kuma", "app=uptime-kuma")
	addK8s("Observability", "hubble-ui", "hubble", "Cilium network flow visualization", "cilium.png", "kube-system", "hubble-ui", "")
	// Security
	// Authentik server pods carry name=authentik + component=server (worker pods share the name).
	addK8s("Security", "authentik", "auth", "SSO / Identity provider", "authentik.png", "authentik", "authentik", "app.kubernetes.io/name=authentik,app.kubernetes.io/component=server")
	addK8s("Security", "vault", "vault", "Secrets management", "vault.png", "vault", "vault", "")
	// Vaultwarden chart uses legacy `app=vaultwarden`.
	addK8s("Security", "vaultwarden", "vaultwarden", "Password manager", "bitwarden.png", "vaultwarden", "vaultwarden", "app=vaultwarden")
	// Apps
	// Harbor portal pods: name=harbor + component=portal (other components share name=harbor).
	addK8s("Apps", "harbor", "harbor", "Container registry", "harbor.png", "harbor", "harbor", "app.kubernetes.io/name=harbor,app.kubernetes.io/component=portal")
	addK8s("Apps", "headlamp", "headlamp", "Kubernetes web UI", "kubernetes-dashboard.png", "headlamp", "headlamp", "")

	return renderHomepageGroups(groups)
}

// installedAddons tells what is in the cluster. Without an answer from there,
// what the configuration asks for counts.
func installedAddons(deps *Deps, cfg core.Config) func(string) bool {
	rows, err := deps.FetchAddonStatus(cfg)
	if err != nil {
		return func(name string) bool {
			return envBool(cfg, "ADDON_"+strings.ReplaceAll(strings.ToUpper(name), "-", "_"), false)
		}
	}
	return func(name string) bool {
		return slices.ContainsFunc(rows, func(r addonpkg.Row) bool { return r.Name == name && r.Status == "installed" })
	}
}

type homepageSvc struct{ Name, URL, Desc, Icon, Widget, Namespace, App, PodSelector string }

// homepageProxmoxTile renders the Proxmox tile when API credentials + host
// are configured. password is a Homepage env-var placeholder resolved at
// runtime from the K8s Secret homepage-proxmox (loaded via envFrom).
func homepageProxmoxTile(cfg core.Config) (homepageSvc, bool) {
	pmHost := strings.TrimSpace(envString(cfg, "PROXMOX_HOST"))
	pmTokenID := strings.TrimSpace(envString(cfg, "PROXMOX_API_TOKEN_ID"))
	pmTokenSec := strings.TrimSpace(envString(cfg, "PROXMOX_API_TOKEN_SECRET"))
	pmNode := strings.TrimSpace(envString(cfg, "PROXMOX_NODE"))
	if pmHost == "" || pmTokenID == "" || pmTokenSec == "" {
		return homepageSvc{}, false
	}
	if pmNode == "" {
		pmNode = "pve"
	}
	pmURL := "https://" + pmHost + ":8006"
	widget := fmt.Sprintf("          type: proxmox\n          url: %s\n          username: %s\n          password: \"{{HOMEPAGE_VAR_PROXMOX_PASS}}\"", pmURL, pmTokenID)
	desc := pmNode
	if nodes := strings.FieldsFunc(cfg.ProxmoxNodes, func(r rune) bool { return r == ',' || r == ' ' }); len(nodes) > 1 {
		desc = strings.Join(nodes, " · ") // without a node the numbers are those of all servers
	} else {
		widget += "\n          node: " + pmNode
	}
	return homepageSvc{Name: "Proxmox", URL: pmURL, Desc: desc, Icon: "proxmox.png", Widget: widget}, true
}

// renderHomepageGroups writes the groups in a stable order as services.yaml.
func renderHomepageGroups(groups map[string][]homepageSvc) string {
	if len(groups) == 0 {
		return ""
	}

	// Stable group order (don't rely on map iteration).
	order := homepageGroups()
	var b strings.Builder
	for _, g := range order {
		items, ok := groups[g]
		if !ok {
			continue
		}
		fmt.Fprintf(&b, "- %s:\n", g)
		for _, s := range items {
			fmt.Fprintf(&b, "    - %s:\n        href: %s\n        description: %s\n        icon: %s\n",
				s.Name, s.URL, s.Desc, s.Icon)
			if s.Namespace != "" {
				fmt.Fprintf(&b, "        namespace: %s\n", s.Namespace)
			}
			if s.App != "" {
				fmt.Fprintf(&b, "        app: %s\n", s.App)
			}
			if s.PodSelector != "" {
				fmt.Fprintf(&b, "        podSelector: %q\n", s.PodSelector)
			}
			if s.Widget != "" {
				fmt.Fprintf(&b, "        widget:\n%s\n", s.Widget)
			}
		}
	}
	return b.String()
}

// niceName converts an addon name like "uptime-kuma" → "Uptime Kuma".
func niceName(s string) string {
	if s == "argocd" {
		return "Argo CD"
	}
	parts := strings.Split(s, "-")
	for i, p := range parts {
		if p == "" {
			continue
		}
		parts[i] = strings.ToUpper(p[:1]) + p[1:]
	}
	return strings.Join(parts, " ")
}

// jsonQuote returns s as a JSON string literal (with surrounding quotes and
// embedded newlines escaped). Used to embed a YAML blob inside a kubectl
// JSON merge-patch payload without dragging in encoding/json everywhere.
func jsonQuote(s string) string {
	out, _ := json.Marshal(s)
	return string(out)
}
