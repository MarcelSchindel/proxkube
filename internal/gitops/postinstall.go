package gitops

// postinstall.go — post-install hooks for GitOps/CI addons:
// argocd, gitea, woodpecker, renovate.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	pi "github.com/MarcelSchindel/proxkube/internal/addon/postinstall"
	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/manifest"
)

// PostInstallDeps holds cmd-level callbacks that the post-install hooks need
// but that cannot be imported directly (they depend on cmd/proxkube state or
// other internal packages that would form cycles).
//
// Wire with buildGitopsPostInstallDeps() in cmd/proxkube.
type PostInstallDeps struct {
	// KubectlRun runs kubectl with the given args and returns stdout.
	KubectlRun func(cfg core.Config, args ...string) (string, error)

	// KubectlRunTimeout runs kubectl exec inside a pod with a timeout.
	// Required for Gitea API calls via the k8s-proxy path.
	KubectlRunTimeout func(cfg core.Config, args ...string) (string, error)

	// ManifestApply renders and applies a named manifest template.
	ManifestApply func(cfg core.Config, name string, vars any) error

	// IsAddonInstalled returns true when the named addon is currently installed.
	IsAddonInstalled func(cfg core.Config, name string) bool

	// EnsureNamespace creates the namespace if it does not exist.
	EnsureNamespace func(cfg core.Config, ns string)

	// ApplyPodSecurityLabels applies pod-security labels to a namespace.
	ApplyPodSecurityLabels func(cfg core.Config, ns, addon string)

	// CreateOrUpdateSecret creates or replaces a k8s Secret.
	CreateOrUpdateSecret func(cfg core.Config, ns, name string, data map[string]string) error

	// ClusterDomain returns the cluster's public domain, or "".
	ClusterDomain func(cfg core.Config) string

	// AddonIngressClass returns the IngressClass for an addon.
	AddonIngressClass func(cfg core.Config, addon string) string

	// IssuerAnnotation returns the cert-manager annotation value.
	IssuerAnnotation func(cfg core.Config) string

	// ExternalDNSAnnotationFor returns the external-dns annotation value.
	ExternalDNSAnnotationFor func(cfg core.Config, fqdn, addon string) string

	// TLSSection returns the Ingress TLS block YAML.
	TLSSection func(cfg core.Config, domain string) string
}

// ── argocd ────────────────────────────────────────────────────────────────────

// ArgocdPostInstall runs post-install steps for the argocd addon.
func ArgocdPostInstall(deps *PostInstallDeps, cfg core.Config) error {
	fmt.Println("  argocd: patching argocd-cm for Traefik Ingress health")
	raw, err := manifest.Render(manifest.ArgocdCMPatch, nil)
	if err == nil {
		if _, err := deps.KubectlRun(cfg, "patch", "configmap", "argocd-cm",
			"-n", "argocd", "--type=merge", "--patch", strings.TrimSpace(raw)); err != nil {
			fmt.Printf("  argocd: warn: argocd-cm patch: %v\n", err)
		}
	}

	if _, err := deps.KubectlRun(cfg, "patch", "configmap", "argocd-cmd-params-cm",
		"-n", "argocd", "--type=merge",
		"--patch", `{"data":{"server.insecure":"true"}}`); err != nil {
		fmt.Printf("  argocd: warn: argocd-cmd-params-cm patch: %v\n", err)
	}

	if _, err := deps.KubectlRun(cfg, "rollout", "restart", "deployment/argocd-server",
		"-n", "argocd"); err != nil {
		fmt.Printf("  argocd: warn: rollout restart: %v\n", err)
	}

	// Allow ArgoCD repo-server to reach Gitea on port 3000.
	// Applied here (not in GiteaPostInstall) because Gitea installs before ArgoCD,
	// so at GiteaPostInstall time ArgoCD does not exist yet.
	if deps.IsAddonInstalled(cfg, "gitea") {
		if err := deps.ManifestApply(cfg, manifest.AllowArgocdIngress, nil); err != nil {
			fmt.Printf("  argocd: warn: allow-argocd-ingress NetworkPolicy: %v\n", err)
		}
	}

	domain := deps.ClusterDomain(cfg)
	if domain != "" {
		fqdn := "argocd." + domain
		fmt.Printf("  argocd: creating Ingress for %s\n", fqdn)
		if err := deps.ManifestApply(cfg, manifest.SimpleIngress, manifest.IngressVars{
			Name:             "argocd",
			Namespace:        "argocd",
			FQDN:             fqdn,
			ServiceName:      "argocd-server",
			ServicePort:      80,
			IngressClassName: deps.AddonIngressClass(cfg, "argocd"),
			IssuerAnnotation: deps.IssuerAnnotation(cfg),
			EDNSAnnotation:   deps.ExternalDNSAnnotationFor(cfg, fqdn, "argocd"),
			TLSSection:       deps.TLSSection(cfg, fqdn),
		}); err != nil {
			return fmt.Errorf("argocd: ingress: %w", err)
		}
	}

	ArgocdConfigureOIDC(deps, cfg)
	return nil
}

// ArgocdConfigureOIDC creates an Authentik OIDC application for ArgoCD and writes
// the resulting credentials to a non-chart-managed Secret `proxkube-argocd-oidc`
// in the argocd namespace. The argocd-cm ConfigMap (rendered by the helm chart
// from values supplied by argocdValuesYAML) references those credentials via
// `$proxkube-argocd-oidc:clientID` / `$proxkube-argocd-oidc:clientSecret`.
//
// Idempotent. GitOps-safe: every chart-managed resource (argocd-cm,
// argocd-rbac-cm, argocd-secret) is left untouched, so ArgoCD doesn't see
// drift on its next sync. The credential Secret is not in the GitOps repo.
//
// Exported so AuthentikPostInstall (in postinstall pkg) can call it via a
// callback when Authentik is installed *after* ArgoCD.
func ArgocdConfigureOIDC(deps *PostInstallDeps, cfg core.Config) {
	if strings.TrimSpace(cfg.RawEnv["ADDON_AUTHENTIK"]) != "true" {
		return
	}
	domain := deps.ClusterDomain(cfg)
	if domain == "" {
		return
	}
	if _, err := deps.KubectlRunTimeout(cfg,
		"exec", "-n", "authentik", "deploy/authentik-server", "--",
		"echo", "ok"); err != nil {
		fmt.Println("  argocd: Authentik not reachable, skipping OIDC setup")
		return
	}

	fmt.Println("  argocd: configuring Authentik OIDC auth…")
	argocdFQDN := "argocd." + domain
	redirectURIs := []string{"https://" + argocdFQDN + "/auth/callback"}

	clientID, clientSecret, err := pi.AuthentikCreateOIDCApp(cfg, "argocd", redirectURIs)
	if err != nil {
		fmt.Printf("  argocd: warn: Authentik OIDC app: %v\n", err)
		return
	}
	fmt.Printf("  argocd: Authentik app created (client_id=%s)\n", clientID)

	// Write the credentials to a Secret separate from chart-managed resources.
	// argocd-cm references this Secret via $<secretName>:<key> at runtime.
	if err := deps.CreateOrUpdateSecret(cfg, "argocd", "proxkube-argocd-oidc", map[string]string{
		"clientID":     clientID,
		"clientSecret": clientSecret,
	}); err != nil {
		fmt.Printf("  argocd: warn: write Secret: %v\n", err)
		return
	}
	// ArgoCD requires the `app.kubernetes.io/part-of: argocd` label on any
	// Secret referenced from argocd-cm via $<secret>:<key> — without it,
	// the value resolves to the literal string "$proxkube-argocd-oidc:clientID"
	// and Authentik returns a "Client ID Error".
	if _, err := deps.KubectlRun(cfg, "label", "secret", "proxkube-argocd-oidc",
		"-n", "argocd", "--overwrite",
		"app.kubernetes.io/part-of=argocd"); err != nil {
		fmt.Printf("  argocd: warn: label Secret: %v\n", err)
	}

	if _, err := deps.KubectlRun(cfg, "rollout", "restart",
		"deployment/argocd-server", "-n", "argocd"); err != nil {
		fmt.Printf("  argocd: warn: rollout restart: %v\n", err)
	}
	fmt.Println("  argocd: ✓ OIDC configured — k8s-admins → admin, others → readonly")
	fmt.Printf("  argocd: open https://%s/ → Log in via Authentik\n", argocdFQDN)
}

// ── gitea ─────────────────────────────────────────────────────────────────────

// GiteaPostInstall runs post-install steps for the gitea addon.
func GiteaPostInstall(deps *PostInstallDeps, cfg core.Config) error {
	if err := giteaPersistAdminSecret(deps, cfg); err != nil {
		fmt.Printf("  gitea: warn: persist admin secret: %v\n", err)
	}

	domain := deps.ClusterDomain(cfg)
	if domain == "" {
		return nil
	}
	giteaDomain := strings.TrimSpace(cfg.EnvString("GITEA_DOMAIN"))
	if giteaDomain == "" {
		giteaDomain = "git." + domain
	}
	fmt.Printf("  gitea: creating Ingress for %s\n", giteaDomain)
	if err := deps.ManifestApply(cfg, manifest.SimpleIngress, manifest.IngressVars{
		Name:             "gitea",
		Namespace:        "gitea",
		FQDN:             giteaDomain,
		ServiceName:      "gitea-http",
		ServicePort:      3000,
		IngressClassName: deps.AddonIngressClass(cfg, "gitea"),
		IssuerAnnotation: deps.IssuerAnnotation(cfg),
		EDNSAnnotation:   deps.ExternalDNSAnnotationFor(cfg, giteaDomain, "gitea"),
		TLSSection:       deps.TLSSection(cfg, giteaDomain),
	}); err != nil {
		return err
	}

	GiteaConfigureOIDC(deps, cfg, giteaDomain)
	return nil
}

// GiteaConfigureOIDC registers Authentik as an OAuth2/OIDC auth source in Gitea
// (`gitea admin auth add-oauth` or `update-oauth`). Members of the k8s-admins
// Authentik group are granted Gitea admin via --admin-group. All other
// Authentik users get a regular Gitea account created on first login.
//
// Idempotent — checks `gitea admin auth list` for an existing `authentik` source
// and updates instead of duplicating.
//
// Once Gitea has OIDC, Woodpecker (which uses Gitea OAuth2 as its own auth
// backend) automatically benefits — Woodpecker login flows through Gitea →
// Authentik.
func GiteaConfigureOIDC(deps *PostInstallDeps, cfg core.Config, giteaFQDN string) {
	if strings.TrimSpace(cfg.RawEnv["ADDON_AUTHENTIK"]) != "true" {
		return
	}
	domain := deps.ClusterDomain(cfg)
	if domain == "" {
		return
	}
	if _, err := deps.KubectlRunTimeout(cfg,
		"exec", "-n", "authentik", "deploy/authentik-server", "--",
		"echo", "ok"); err != nil {
		fmt.Println("  gitea: Authentik not reachable, skipping OIDC setup")
		return
	}

	fmt.Println("  gitea: configuring Authentik OIDC auth source…")
	redirectURIs := []string{"https://" + giteaFQDN + "/user/oauth2/authentik/callback"}

	clientID, clientSecret, err := pi.AuthentikCreateOIDCApp(cfg, "gitea", redirectURIs)
	if err != nil {
		fmt.Printf("  gitea: warn: Authentik OIDC app: %v\n", err)
		return
	}
	fmt.Printf("  gitea: Authentik app created (client_id=%s)\n", clientID)

	autoDiscover := "https://auth." + domain + "/application/o/gitea/.well-known/openid-configuration"

	// Map the OIDC k8s-admins group to the proxkube org's Owners team so that
	// users logging in via Authentik immediately see and can manage the GitOps
	// repos. --group-team-map-removal keeps team membership in sync — users
	// dropped from k8s-admins lose access on next login.
	groupTeamMap := `{"k8s-admins":{"proxkube":["Owners"]}}`

	// add-oauth fails if a source with the same name already exists, and there
	// is no `upsert` flag — so we check the list first and call update-oauth
	// with the existing ID instead. The list is whitespace-aligned columns
	// where the first column is the numeric ID.
	script := fmt.Sprintf(`set -e
EXISTING_ID=$(gitea admin auth list 2>/dev/null | awk '$2 == "authentik" {print $1}' | head -1)
if [ -n "$EXISTING_ID" ]; then
  echo "updating existing source id=$EXISTING_ID"
  gitea admin auth update-oauth --id "$EXISTING_ID" \
    --provider openidConnect \
    --key '%s' \
    --secret '%s' \
    --auto-discover-url '%s' \
    --scopes 'openid email profile groups' \
    --group-claim-name groups \
    --admin-group k8s-admins \
    --group-team-map '%s' \
    --group-team-map-removal
else
  echo "creating new source"
  gitea admin auth add-oauth --name authentik \
    --provider openidConnect \
    --key '%s' \
    --secret '%s' \
    --auto-discover-url '%s' \
    --scopes 'openid email profile groups' \
    --group-claim-name groups \
    --admin-group k8s-admins \
    --group-team-map '%s' \
    --group-team-map-removal
fi
echo GITEA_OIDC_OK
`, clientID, clientSecret, autoDiscover, groupTeamMap, clientID, clientSecret, autoDiscover, groupTeamMap)

	// Resolve the actual Gitea pod name — Helm-chart versions vary between
	// StatefulSet pod (gitea-0) and Deployment pod (gitea-<hash>).
	podOut, err := deps.KubectlRunTimeout(cfg,
		"get", "pod", "-n", "gitea",
		"-l", "app.kubernetes.io/name=gitea",
		"-o", "jsonpath={.items[0].metadata.name}")
	if err != nil || strings.TrimSpace(podOut) == "" {
		fmt.Printf("  gitea: warn: could not find gitea pod: %v\n", err)
		return
	}
	pod := strings.TrimSpace(podOut)

	out, err := deps.KubectlRunTimeout(cfg,
		"exec", "-n", "gitea", pod, "-c", "gitea", "--",
		"/bin/sh", "-c", script)
	if err != nil {
		fmt.Printf("  gitea: warn: gitea admin auth: %v\n%s\n", err, out)
		return
	}
	if !strings.Contains(out, "GITEA_OIDC_OK") {
		fmt.Printf("  gitea: warn: gitea admin auth did not complete:\n%s\n", out)
		return
	}
	fmt.Println("  gitea: ✓ OIDC configured — k8s-admins → Gitea admin + proxkube/Owners team")
	fmt.Printf("  gitea: open https://%s/ → 'Sign in with authentik'\n", giteaFQDN)
}

func giteaPersistAdminSecret(deps *PostInstallDeps, cfg core.Config) error {
	pw := strings.TrimSpace(cfg.EnvString("GITEA_ADMIN_PASSWORD"))
	if pw == "" {
		pw = strings.TrimSpace(cfg.EnvString("GITEA_ADMIN_PASSWORD_OUT"))
	}
	if pw == "" {
		pw = giteaPasswordFromHelmRelease(cfg)
	}
	if pw == "" {
		return fmt.Errorf("could not determine admin password (set GITEA_ADMIN_PASSWORD in config)")
	}
	if err := deps.CreateOrUpdateSecret(cfg, "gitea", "gitea-admin-secret",
		map[string]string{"username": "gitea_admin", "password": pw}); err != nil {
		return err
	}
	fmt.Println("  gitea: admin credentials saved to secret gitea/gitea-admin-secret")
	return nil
}

func giteaPasswordFromHelmRelease(cfg core.Config) string {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	releaseMap, err := LoadLatestHelmReleaseInfo(ctx, client)
	if err != nil {
		return ""
	}
	var info HelmReleaseInfo
	found := false
	for _, v := range releaseMap {
		if v.Release == "gitea" || v.Chart == "gitea" {
			info = v
			found = true
			break
		}
	}
	if !found {
		return ""
	}
	giteaSec, _ := info.Config["gitea"].(map[string]any)
	if giteaSec == nil {
		return ""
	}
	adminSec, _ := giteaSec["admin"].(map[string]any)
	if adminSec == nil {
		return ""
	}
	pw, _ := adminSec["password"].(string)
	return strings.TrimSpace(pw)
}

// ── woodpecker ────────────────────────────────────────────────────────────────

// WoodpeckerEnsureOAuthPlaceholderSecret pre-creates the
// `woodpecker-gitea-oauth` Secret if it does not yet exist, so
// `helm install --wait` doesn't deadlock on a Pod stuck in
// CreateContainerConfigError because the env-var Secret referenced by
// the chart's extraSecretNamesForEnvFrom block doesn't exist yet.
// WoodpeckerPostInstall overwrites the placeholder with the real
// Gitea OAuth2 credentials.
func WoodpeckerEnsureOAuthPlaceholderSecret(deps *PostInstallDeps, cfg core.Config) error {
	if strings.TrimSpace(cfg.RawEnv["ADDON_GITEA"]) != "true" {
		return nil
	}
	deps.EnsureNamespace(cfg, "woodpecker")
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := client.CoreV1().Secrets("woodpecker").Get(ctx, "woodpecker-gitea-oauth", metav1.GetOptions{}); err == nil {
		return nil
	}
	return deps.CreateOrUpdateSecret(cfg, "woodpecker", "woodpecker-gitea-oauth", map[string]string{
		"WOODPECKER_GITEA_CLIENT": "placeholder",
		"WOODPECKER_GITEA_SECRET": "placeholder",
	})
}

// WoodpeckerPostInstall runs post-install steps for the woodpecker addon.
// Creates the Ingress, then auto-creates the Gitea OAuth2 application for
// Woodpecker and patches the woodpecker-server deployment with the
// resulting client credentials so login works without manual UI clicks.
func WoodpeckerPostInstall(deps *PostInstallDeps, cfg core.Config) error {
	domain := deps.ClusterDomain(cfg)
	if domain == "" {
		return nil
	}
	wpDomain := strings.TrimSpace(cfg.EnvString("WOODPECKER_DOMAIN"))
	if wpDomain == "" {
		wpDomain = "ci." + domain
	}
	fmt.Printf("  woodpecker: creating Ingress for %s\n", wpDomain)
	if err := deps.ManifestApply(cfg, manifest.SimpleIngress, manifest.IngressVars{
		Name:             "woodpecker",
		Namespace:        "woodpecker",
		FQDN:             wpDomain,
		ServiceName:      "woodpecker-server",
		ServicePort:      80,
		IngressClassName: deps.AddonIngressClass(cfg, "woodpecker"),
		IssuerAnnotation: deps.IssuerAnnotation(cfg),
		EDNSAnnotation:   deps.ExternalDNSAnnotationFor(cfg, wpDomain, "woodpecker"),
		TLSSection:       deps.TLSSection(cfg, wpDomain),
	}); err != nil {
		return err
	}

	woodpeckerWireGiteaOAuth(deps, cfg, wpDomain)
	return nil
}

// woodpeckerWireGiteaOAuth creates (or recreates) the Gitea OAuth2 application
// for Woodpecker and writes the resulting credentials to the K8s Secret
// `woodpecker-gitea-oauth`, which the woodpecker-server StatefulSet loads via
// extraSecretNamesForEnvFrom (defined in the helm values). Skipped if Gitea
// is not installed.
//
// GitOps-safe: the Secret is not committed to the GitOps repo, so ArgoCD does
// not see drift when proxkube updates it — and the helm values that ARE in the
// repo contain no credentials. A previous in-place `kubectl set env` was
// reverted by ArgoCD on every sync.
//
// Idempotent: the Gitea API does not return existing OAuth2 client_secrets on
// list, so we delete any pre-existing app with the same name and create fresh.
// This invalidates the previous credentials, but the Secret is updated in the
// same call so the woodpecker-server picks them up after a pod restart.
func woodpeckerWireGiteaOAuth(deps *PostInstallDeps, cfg core.Config, wpDomain string) {
	if strings.TrimSpace(cfg.RawEnv["ADDON_GITEA"]) != "true" {
		fmt.Println("  woodpecker: ADDON_GITEA not set, skipping OAuth2 wiring")
		return
	}
	redirectURI := "https://" + wpDomain + "/authorize"
	fmt.Println("  woodpecker: creating Gitea OAuth2 app…")

	clientID, clientSecret, err := GiteaCreateOrGetOAuth2App(deps, cfg, "woodpecker", []string{redirectURI})
	if err != nil {
		fmt.Printf("  woodpecker: warn: Gitea OAuth2 app: %v\n", err)
		return
	}
	fmt.Printf("  woodpecker: Gitea OAuth2 app created (client_id=%s)\n", clientID)

	if err := deps.CreateOrUpdateSecret(cfg, "woodpecker", "woodpecker-gitea-oauth", map[string]string{
		"WOODPECKER_GITEA_CLIENT": clientID,
		"WOODPECKER_GITEA_SECRET": clientSecret,
	}); err != nil {
		fmt.Printf("  woodpecker: warn: write Secret: %v\n", err)
		return
	}

	// Restart so the new Secret values get loaded via envFrom.
	if _, err := deps.KubectlRun(cfg, "rollout", "restart",
		"statefulset/woodpecker-server", "-n", "woodpecker"); err != nil {
		fmt.Printf("  woodpecker: warn: rollout restart: %v\n", err)
	}
	fmt.Println("  woodpecker: ✓ OAuth2 wired via Secret — login flows through Gitea (and Authentik if Gitea OIDC is set up)")
}

// ── renovate ─────────────────────────────────────────────────────────────────

// RenovatePostInstall runs post-install steps for the renovate addon.
func RenovatePostInstall(deps *PostInstallDeps, cfg core.Config) error {
	if !cfg.EnvBool("ADDON_GITEA", false) {
		fmt.Println("  renovate: ADDON_GITEA not set, skipping")
		return nil
	}

	giteaFQDN := strings.TrimSpace(cfg.EnvString("GITEA_DOMAIN"))
	if giteaFQDN == "" {
		if domain := deps.ClusterDomain(cfg); domain != "" {
			giteaFQDN = "git." + domain
		}
	}
	giteaURL := "https://" + giteaFQDN

	deps.EnsureNamespace(cfg, "renovate")
	deps.ApplyPodSecurityLabels(cfg, "renovate", "renovate")

	// resolve token: env override → auto-create via Gitea API
	renovateToken := strings.TrimSpace(cfg.EnvString("RENOVATE_GITEA_TOKEN"))
	if renovateToken == "" {
		tok, err := GiteaCreateOrGetToken(deps, cfg, "renovate-bot")
		if err != nil {
			fmt.Printf("  renovate: warn: could not create Gitea token automatically (%v)\n", err)
			fmt.Println("  renovate: set RENOVATE_GITEA_TOKEN in your config and re-run")
		} else {
			renovateToken = tok
			fmt.Println("  renovate: Gitea access token created/retrieved")
		}
	}

	if err := deps.CreateOrUpdateSecret(cfg, "renovate", "renovate-secret",
		map[string]string{
			"token": renovateToken, // key must match cronjob.yaml secretKeyRef
		}); err != nil {
		return fmt.Errorf("renovate: secret: %w", err)
	}

	// build renovate config — autodiscover all repos on this Gitea instance
	renovateCfg := fmt.Sprintf(`{
  "$schema": "https://docs.renovatebot.com/renovate-schema.json",
  "platform": "gitea",
  "endpoint": "%s",
  "autodiscover": true,
  "automergeType": "pr",
  "labels": ["renovate"],
  "timezone": "Europe/Berlin",
  "schedule": ["before 6am on Monday"]
}`, giteaURL)

	if err := CreateOrUpdateConfigMap(cfg, "renovate", "renovate-config",
		map[string]string{"config.json": renovateCfg}); err != nil {
		return fmt.Errorf("renovate: configmap: %w", err)
	}
	fmt.Println("  renovate: ConfigMap renovate-config created/updated")

	schedule := strings.TrimSpace(cfg.EnvString("RENOVATE_CRON_SCHEDULE"))
	if schedule == "" {
		schedule = "0 2 * * 1" // Monday 02:00
	}

	fmt.Println("  renovate: applying CronJob")
	return deps.ManifestApply(cfg, manifest.RenovateCronJob, manifest.RenovateVars{
		Schedule: schedule,
	})
}

// ── token helpers ─────────────────────────────────────────────────────────────

// GiteaCreateOrGetOAuth2App creates (or deletes+recreates) a Gitea OAuth2
// application owned by the gitea_admin user and returns its client_id and
// client_secret. Used by Woodpecker (and any future addon needing Gitea OAuth2)
// to wire up server-side login automatically.
//
// Idempotent: the Gitea list endpoint never returns an existing app's
// client_secret, so the only way to ensure we end up with usable credentials
// is to delete any prior app with the same name and create fresh.
func GiteaCreateOrGetOAuth2App(deps *PostInstallDeps, cfg core.Config, name string, redirectURIs []string) (clientID, clientSecret string, err error) {
	adminUser, adminPass, err := GiteaAdminCreds(cfg)
	if err != nil {
		return "", "", fmt.Errorf("read admin creds: %w", err)
	}
	k8s, err := core.NewK8sClient(cfg)
	if err != nil {
		return "", "", err
	}
	gc := &GiteaClient{
		BaseURL: "k8s-proxy://gitea/gitea-http:3000",
		HTTP:    &http.Client{Timeout: HTTPClientGiteaTimeout},
		Kube:    k8s,
		Cfg:     cfg,
		deps:    &Deps{KubectlRunTimeout: deps.KubectlRunTimeout},
	}

	// Find any existing app with the same name and delete it (the API never
	// returns the client_secret of an already-created app, so re-creating is
	// the only way to get usable credentials). The list endpoint returns a
	// JSON array, which doesn't fit gc.Request's map[string]string return —
	// so we shell out to kubectl exec curl directly and json.Unmarshal here.
	listOut, listErr := deps.KubectlRunTimeout(cfg,
		"exec", "-n", "gitea", "deploy/gitea", "-c", "gitea", "--",
		"curl", "-sf", "-u", adminUser+":"+adminPass,
		"http://localhost:3000/api/v1/user/applications/oauth2",
	)
	if listErr == nil {
		var apps []map[string]any
		if jerr := json.Unmarshal([]byte(strings.TrimSpace(listOut)), &apps); jerr == nil {
			for _, app := range apps {
				if n, _ := app["name"].(string); n != name {
					continue
				}
				idVal, _ := app["id"].(float64)
				if idVal == 0 {
					continue
				}
				_, _ = gc.Request("DELETE",
					fmt.Sprintf("/api/v1/user/applications/oauth2/%d", int64(idVal)),
					nil, adminUser, adminPass)
			}
		}
	}

	// Create fresh.
	resp, err := gc.Request("POST", "/api/v1/user/applications/oauth2", map[string]any{
		"name":                name,
		"redirect_uris":       redirectURIs,
		"confidential_client": true,
	}, adminUser, adminPass)
	if err != nil {
		return "", "", fmt.Errorf("create oauth2 app: %w", err)
	}
	clientID = strings.TrimSpace(resp["client_id"])
	clientSecret = strings.TrimSpace(resp["client_secret"])
	if clientID == "" || clientSecret == "" {
		return "", "", fmt.Errorf("create oauth2 app: empty credentials in response")
	}
	return clientID, clientSecret, nil
}

// GiteaCreateOrGetToken creates (or deletes+recreates) a Gitea access token.
// Primary path: exec `gitea admin user generate-access-token` inside a Gitea
// pod — works without any admin password and bypasses API basic-auth, which
// can fail when the helm-provided password drifts from the actual DB state
// or when the gitea-admin-secret is missing.
// Fallback: the original k8s-proxy + basic-auth API path.
func GiteaCreateOrGetToken(deps *PostInstallDeps, cfg core.Config, tokenName string) (string, error) {
	scopes := []string{
		"write:issue", "write:repository", "read:user",
		"write:notification", "read:organization",
	}
	tok, cliErr := giteaCreateTokenViaCLI(deps, cfg, "gitea_admin", tokenName, scopes)
	if cliErr == nil {
		return tok, nil
	}
	fmt.Printf("  gitea: CLI token path failed (%v) — falling back to API\n", cliErr)

	adminUser, adminPass, err := GiteaAdminCreds(cfg)
	if err != nil {
		return "", fmt.Errorf("read admin creds: %w", err)
	}
	k8s, err := core.NewK8sClient(cfg)
	if err != nil {
		return "", err
	}
	gc := &GiteaClient{
		BaseURL: "k8s-proxy://gitea/gitea-http:3000",
		HTTP:    &http.Client{Timeout: HTTPClientGiteaTimeout},
		Kube:    k8s,
		Cfg:     cfg,
		deps:    &Deps{KubectlRunTimeout: deps.KubectlRunTimeout},
	}
	// delete existing token (idempotent)
	_, _ = gc.Request("DELETE", "/api/v1/users/"+adminUser+"/tokens/"+tokenName, nil, adminUser, adminPass)
	// create fresh token
	resp, err := gc.Request("POST", "/api/v1/users/"+adminUser+"/tokens", map[string]any{
		"name":   tokenName,
		"scopes": scopes,
	}, adminUser, adminPass)
	if err != nil {
		return "", fmt.Errorf("create token: %w", err)
	}
	tok = strings.TrimSpace(resp["sha1"])
	if tok == "" {
		return "", fmt.Errorf("empty sha1 in gitea response")
	}
	return tok, nil
}

// GiteaAdminCreds reads the gitea admin username and password from the
// gitea/gitea-admin-secret k8s Secret.
func GiteaAdminCreds(cfg core.Config) (string, string, error) {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return "", "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sec, err := client.CoreV1().Secrets("gitea").Get(ctx, "gitea-admin-secret", metav1.GetOptions{})
	if err != nil {
		return "", "", fmt.Errorf("gitea-admin-secret: %w", err)
	}
	user := strings.TrimSpace(string(sec.Data["username"]))
	pass := strings.TrimSpace(string(sec.Data["password"]))
	if user == "" || pass == "" {
		return "", "", fmt.Errorf("gitea-admin-secret missing username or password")
	}
	return user, pass, nil
}

// CreateOrUpdateConfigMap creates or replaces a k8s ConfigMap.
func CreateOrUpdateConfigMap(cfg core.Config, namespace, name string, data map[string]string) error {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Data:       data,
	}
	_, getErr := client.CoreV1().ConfigMaps(namespace).Get(ctx, name, metav1.GetOptions{})
	switch {
	case k8serrors.IsNotFound(getErr):
		_, err = client.CoreV1().ConfigMaps(namespace).Create(ctx, cm, metav1.CreateOptions{})
	case getErr == nil:
		_, err = client.CoreV1().ConfigMaps(namespace).Update(ctx, cm, metav1.UpdateOptions{})
	default:
		err = getErr
	}
	return err
}

// giteaCreateTokenViaCLI generates a Gitea access token via `gitea admin user
// generate-access-token` inside a running Gitea pod. The CLI does not require
// API auth, so this works even when basic-auth has drifted out of sync with
// the database (e.g. after OIDC-only setup or when gitea-admin-secret is
// missing). The same token name is recreated idempotently — Gitea CLI fails
// "already exists" if the name is taken, so we suffix with a fresh epoch each
// call; orphan tokens with the previous suffixes are harmless.
func giteaCreateTokenViaCLI(deps *PostInstallDeps, cfg core.Config, user, tokenName string, scopes []string) (string, error) {
	pod, err := deps.KubectlRun(cfg, "-n", "gitea", "get", "pod",
		"-l", "app.kubernetes.io/name=gitea",
		"-o", "jsonpath={.items[0].metadata.name}")
	if err != nil {
		return "", fmt.Errorf("locate gitea pod: %w", err)
	}
	pod = strings.TrimSpace(pod)
	if pod == "" {
		return "", fmt.Errorf("no gitea pod found")
	}

	uniqueName := fmt.Sprintf("%s-%d", tokenName, time.Now().Unix())
	out, err := deps.KubectlRun(cfg,
		"-n", "gitea", "exec", pod, "-c", "gitea", "--",
		"gitea", "admin", "user", "generate-access-token",
		"--username", user,
		"--token-name", uniqueName,
		"--scopes", strings.Join(scopes, ","),
	)
	if err != nil {
		return "", fmt.Errorf("generate-access-token: %w (output: %s)", err, strings.TrimSpace(out))
	}
	for _, line := range strings.Split(out, "\n") {
		i := strings.LastIndex(line, ":")
		if i < 0 {
			continue
		}
		cand := strings.TrimSpace(line[i+1:])
		if len(cand) == 40 {
			return cand, nil
		}
	}
	return "", fmt.Errorf("token not found in CLI output: %s", strings.TrimSpace(out))
}
