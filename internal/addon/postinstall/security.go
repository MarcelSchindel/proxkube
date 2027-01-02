package postinstall

// security.go — post-install hooks for security/identity addons:
// authentik, vault, vaultwarden.

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/core"
	vaultpkg "github.com/MarcelSchindel/proxkube/internal/lifecycle/vault"
	"github.com/MarcelSchindel/proxkube/internal/manifest"
	secretspkg "github.com/MarcelSchindel/proxkube/internal/observability/secrets"
	"golang.org/x/crypto/argon2"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ── authentik ─────────────────────────────────────────────────────────────────

// authentikForwardAuthAnnotation returns the Traefik middleware annotation for
// Authentik ForwardAuth, or "" when Authentik is not configured.
func authentikForwardAuthAnnotation(cfg core.Config) string {
	if !envBool(cfg, "ADDON_AUTHENTIK", false) {
		return ""
	}
	return "    traefik.ingress.kubernetes.io/router.middlewares: traefik-authentik-forward-auth@kubernetescrd\n"
}

// AuthentikForwardAuthAnnotation is the exported form for callers outside this package.
func AuthentikForwardAuthAnnotation(cfg core.Config) string {
	return authentikForwardAuthAnnotation(cfg)
}

// AuthentikPostInstall applies ForwardAuth middleware, Ingress, and configures providers.
//
//nolint:gocognit // Linear sequence of post-install + reverse-order OIDC triggers; reads top-to-bottom.
func AuthentikPostInstall(deps *Deps, cfg core.Config) error {
	fmt.Println("  authentik: applying ForwardAuth middleware")
	if err := manifestApply(cfg, manifest.AuthentikForwardAuth, nil); err != nil {
		return fmt.Errorf("authentik: middleware: %w", err)
	}
	if _, err := kubectlRun(cfg, "rollout", "restart", "deployment/traefik", "-n", "traefik"); err != nil {
		fmt.Printf("  authentik: warn: traefik restart: %v\n", err)
	}
	domain := clusterDomain(cfg)
	if domain != "" {
		fqdn := "auth." + domain
		fmt.Printf("  authentik: creating Ingress for %s\n", fqdn)
		if err := manifestApply(cfg, manifest.SimpleIngress, manifest.IngressVars{
			Name:             "authentik",
			Namespace:        "authentik",
			FQDN:             fqdn,
			ServiceName:      "authentik-server",
			ServicePort:      80,
			IngressClassName: deps.AddonIngressClass(cfg, "authentik"),
			IssuerAnnotation: issuerAnnotation(cfg),
			EDNSAnnotation:   externalDNSAnnotationFor(deps, cfg, fqdn, "authentik"),
			TLSSection:       tlsSection(cfg, fqdn),
		}); err != nil {
			return fmt.Errorf("authentik: ingress: %w", err)
		}
	}

	if err := authentikConfigureForwardAuth(deps, cfg); err != nil {
		fmt.Printf("  authentik: warn: forward auth setup: %v\n", err)
	}

	if err := authentikFixEmailScope(deps, cfg); err != nil {
		fmt.Printf("  authentik: warn: email scope fix: %v\n", err)
	}

	// what is in the cluster counts: not everything that was installed later is
	// in the configuration
	there := installedAddons(deps, cfg)
	if there("longhorn") {
		fmt.Println("  authentik: updating Longhorn Ingress to use ForwardAuth")
		if err := LonghornPostInstall(deps, cfg); err != nil {
			fmt.Printf("  authentik: warn: longhorn ingress update: %v\n", err)
		}
	}

	// Wire Vault OIDC if Vault is already installed — handles the case where
	// Authentik is installed after Vault.
	if there("vault") {
		if rootToken := vaultReadRootToken(cfg); rootToken != "" {
			vaultConfigureOIDC(deps, cfg, rootToken)
		}
	}
	// Same for Headlamp — handles Authentik-after-Headlamp install order.
	if there("headlamp") {
		headlampConfigureOIDC(deps, cfg)
	}
	// Same for Grafana (monitoring) — handles Authentik-after-monitoring install.
	if there("monitoring") {
		grafanaConfigureOIDC(deps, cfg)
	}
	// Same for ArgoCD — wired via callback (gitops package, can't import directly).
	if there("argocd") && deps.ConfigureArgocdOIDC != nil {
		deps.ConfigureArgocdOIDC(cfg)
	}
	// Same for Gitea — also wired via callback for the same reason.
	if there("gitea") && deps.ConfigureGiteaOIDC != nil {
		deps.ConfigureGiteaOIDC(cfg)
	}
	// Harbor — same package as we are, so call directly.
	if there("harbor") {
		domain := clusterDomain(cfg)
		if domain != "" {
			harborFQDN := strings.TrimSpace(envString(cfg, "HARBOR_DOMAIN"))
			if harborFQDN == "" {
				harborFQDN = "harbor." + domain
			}
			harborConfigureOIDC(deps, cfg, harborFQDN)
		}
	}
	return nil
}

// authentikConfigureForwardAuth runs a Django shell script inside the
// authentik-worker pod to create ProxyProviders and Applications.
func authentikConfigureForwardAuth(deps *Deps, cfg core.Config) error {
	domain := clusterDomain(cfg)
	if domain == "" {
		return nil
	}
	if !authentikWaitServerReady(deps, cfg) {
		return nil
	}
	time.Sleep(20 * time.Second)

	if !authentikWaitExecReady(deps, cfg) {
		return nil
	}

	script := authentikForwardAuthScript(domain, envBool(cfg, "ADDON_MOBILE", false) && MobileUsesDomain(cfg), isAddonInstalled(deps, cfg, "hubble-ui"))
	authentikRunScript(deps, cfg, script)
	return nil
}

// authentikWaitServerReady polls until the authentik server pod is Ready (max 15 min).
func authentikWaitServerReady(deps *Deps, cfg core.Config) bool {
	fmt.Println("  authentik: waiting for server readiness…")
	client, clientErr := core.NewK8sClient(cfg)
	for i := 0; i < 90 && clientErr == nil; i++ {
		listCtx, listCancel := context.WithTimeout(context.Background(), 5*time.Second)
		pods, err := client.CoreV1().Pods("authentik").List(listCtx, metav1.ListOptions{
			LabelSelector: "app.kubernetes.io/component=server",
		})
		listCancel()
		if err == nil && len(pods.Items) > 0 && len(pods.Items[0].Status.ContainerStatuses) > 0 &&
			pods.Items[0].Status.ContainerStatuses[0].Ready {
			return true
		}
		time.Sleep(10 * time.Second)
	}
	fmt.Println("  authentik: warn: server not ready after 15 min, skipping forward auth setup")
	return false
}

// authentikWaitExecReady polls until kubectl exec into the worker pod succeeds (max 3 min).
func authentikWaitExecReady(deps *Deps, cfg core.Config) bool {
	fmt.Println("  authentik: waiting for kubectl exec to become available…")
	for i := 0; i < 12; i++ {
		_, _, err := deps.ExecInFirstPod(cfg, "authentik",
			"app.kubernetes.io/component=worker",
			[]string{"echo", "ok"}, nil)
		if err == nil {
			return true
		}
		if strings.Contains(err.Error(), "Internal error occurred") ||
			strings.Contains(err.Error(), "error sending request") {
			fmt.Printf("  authentik: kubelet exec not ready yet, waiting 15s… (%d/12)\n", i+1)
			time.Sleep(15 * time.Second)
			continue
		}
		return true
	}
	fmt.Println("  authentik: warn: kubectl exec unavailable after 3 min — skipping forward auth setup")
	return false
}

// authentikFixEmailScope patches the built-in email scope mapping so that
// email_verified is always true. Authentik ships with it hardcoded to False,
// which causes kube-apiserver to reject OIDC tokens.
func authentikFixEmailScope(deps *Deps, cfg core.Config) error {
	script := `import os, django
os.environ.setdefault('DJANGO_SETTINGS_MODULE', 'authentik.root.settings')
django.setup()
from authentik.providers.oauth2.models import ScopeMapping
m = ScopeMapping.objects.filter(scope_name='email', name__contains='OpenID').first()
if not m:
    print('WARN: email scope mapping not found')
else:
    m.expression = 'return {\n    "email": request.user.email,\n    "email_verified": True\n}'
    m.save()
    print('fixed: email_verified=True')
`
	out, _, err := deps.ExecInFirstPod(cfg, "authentik", "app.kubernetes.io/component=server",
		[]string{"python", "-c", script}, nil)
	if err != nil {
		return fmt.Errorf("fix email scope: %w", err)
	}
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if l != "" {
			fmt.Println("  authentik: " + l)
		}
	}
	return nil
}

// appIcon is the picture of an app in authentik, from the collection that
// Homepage uses too.
func appIcon(name string) string {
	return "https://cdn.jsdelivr.net/gh/homarr-labs/dashboard-icons/png/" + name + ".png"
}

// authentikForwardAuthScript returns the Django management-shell script for the given domain.
func authentikForwardAuthScript(domain string, mobile, hubble bool) string {
	hideHubble := "True"
	if hubble {
		hideHubble = "False"
	}
	mobileApp := ""
	if mobile {
		mobileApp = `
    ("mobile-forward-auth",    "proxkube Mobile",  "proxkube-mobile", "https://` + mobileDomainPrefix + `" + domain, "fa://fa-mobile", False),`
	}
	return `
import sys
domain = "` + domain + `"

try:
    from authentik.providers.proxy.models import ProxyProvider, ProxyMode
    from authentik.core.models import Application
    from authentik.flows.models import Flow
    from authentik.outposts.models import Outpost, OutpostType
except ImportError as e:
    print("  WARN: authentik import failed:", e)
    sys.exit(1)

# earlier versions of proxkube gave the admin a token that was the secret key
from django.conf import settings
from authentik.core.models import Token
if Token.objects.filter(key=settings.SECRET_KEY).delete()[0]:
    print("  removed: admin token that was the same as the secret key")

# who is in this group manages Grafana, Gitea, Argo CD and the others. Only filled
# when it is new, so that nobody comes back who was taken out
from authentik.core.models import Group, User
group, created = Group.objects.get_or_create(name="k8s-admins")
if created:
    admins = list(User.objects.filter(username="akadmin"))
    group.users.add(*admins)
    print("  created: group k8s-admins with " + ", ".join(u.username for u in admins))

flow = Flow.objects.filter(slug="default-provider-authorization-implicit-consent").first()
if not flow:
    flow = Flow.objects.filter(designation="authorization").first()
if not flow:
    print("  WARN: no authorization flow found")
    sys.exit(1)

services = [
    ("longhorn-forward-auth",  "Longhorn Storage", "longhorn",  "https://longhorn."  + domain, "` + appIcon("longhorn") + `", False),
    ("hubble-ui-forward-auth", "Hubble UI",        "hubble-ui", "https://hubble."    + domain, "` + appIcon("cilium") + `", ` + hideHubble + `),` + mobileApp + `
]

provider_pks = []
for provider_name, app_name, app_slug, ext_host, icon, hide in services:
    p, created = ProxyProvider.objects.update_or_create(
        name=provider_name,
        defaults={
            "authorization_flow": flow,
            "mode": ProxyMode.FORWARD_SINGLE,
            "external_host": ext_host,
        },
    )
    p.set_oauth_defaults()  # like the API of authentik does, without it no login comes back
    p.save()
    provider_pks.append(p.pk)
    app, _ = Application.objects.update_or_create(
        slug=app_slug,
        defaults={"name": app_name, "provider": p},
    )
    if hasattr(app, "meta_hide"):
        app.meta_hide = hide  # no tile for what is not installed
    if not app.meta_icon:
        app.meta_icon = icon
    app.save()
    if hide:
        continue
    verb = "created" if created else "updated"
    print(f"  {verb}: {app_name} -> {ext_host}")

outpost = Outpost.objects.filter(name="authentik Embedded Outpost", type=OutpostType.PROXY).first()
if outpost:
    for pk in provider_pks:
        outpost.providers.add(pk)
    cfg = outpost.config
    cfg.authentik_host = "https://auth." + domain
    cfg.authentik_host_insecure = False
    outpost.config = cfg
    outpost.save()
    print("  updated: embedded outpost providers + authentik_host=https://auth." + domain)
else:
    print("  WARN: embedded outpost not found")
`
}

// withoutAuthentikLog drops what authentik logs while it loads, a hundred lines
// of JSON around the few that matter.
func withoutAuthentikLog(out string) string {
	var keep []string
	for _, l := range strings.Split(out, "\n") {
		if t := strings.TrimSpace(l); t != "" && !strings.HasPrefix(t, "{") && !strings.HasPrefix(t, "###") {
			keep = append(keep, strings.TrimRight(l, "\r "))
		}
	}
	return strings.Join(keep, "\n")
}

// authentikRunScript executes the script in the worker pod with up to 3 retries.
func authentikRunScript(deps *Deps, cfg core.Config, script string) {
	fmt.Println("  authentik: configuring forward auth providers…")
	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		out, stderr, err := deps.ExecInFirstPod(cfg, "authentik",
			"app.kubernetes.io/component=worker",
			[]string{"python", "manage.py", "shell", "-c", script}, nil)
		if t := withoutAuthentikLog(out + "\n" + stderr); t != "" {
			fmt.Println(t)
		}
		if err == nil && !strings.Contains(out, "WARN: no authorization flow") {
			lastErr = nil
			break
		}
		lastErr = err
		fmt.Printf("  authentik: forward auth attempt %d/3 failed, retrying in 20s…\n", attempt)
		time.Sleep(20 * time.Second)
	}
	if lastErr != nil {
		fmt.Printf("  authentik: warn: forward auth setup failed after retries: %v\n", lastErr)
	}
}

// ── vault ─────────────────────────────────────────────────────────────────────

// VaultPostInstall initializes, unseals, and configures Vault.
func VaultPostInstall(deps *Deps, cfg core.Config) error {
	vaultWaitReady(deps, cfg)

	var rootToken string
	initOut, stderr, err := deps.ExecInPod(cfg, "vault", "vault-0", "",
		[]string{"vault", "operator", "init", "-key-shares=5", "-key-threshold=3", "-format=json"}, nil)
	if err != nil {
		if strings.Contains(initOut+stderr+err.Error(), "already initialized") {
			fmt.Println("  vault: already initialized")
			rootToken = vaultReadRootToken(cfg)
		} else {
			fmt.Printf("  vault: warn: init: %v\n", err)
		}
		if err2 := vaultCreateIngress(deps, cfg); err2 != nil {
			return err2
		}
		vaultConfigureOIDC(deps, cfg, rootToken)
		return nil
	}

	rootToken = extractJSONString(initOut, "root_token")
	if err := createOrUpdateSecret(cfg, "vault", "vault-init-keys",
		map[string]string{"init.json": initOut}); err != nil {
		fmt.Printf("  vault: warn: store init keys: %v\n", err)
	}
	fmt.Println("  vault: init keys stored in Secret 'vault-init-keys' (namespace: vault)")
	// Same keys in the format 'proxkube vault unseal' / auto-unseal read.
	if res, perr := vaultpkg.ParseInitJSON([]byte(initOut)); perr == nil {
		if werr := vaultpkg.WriteKeysSecret(cfg, res, "addon post-install"); werr != nil {
			fmt.Printf("  vault: warn: store unseal keys: %v\n", werr)
		}
	}

	keys := extractJSONStringArray(initOut, "unseal_keys_b64")
	vaultUnsealAll(deps, cfg, keys)
	vaultEnableKV(deps, cfg, initOut)
	if err := vaultCreateIngress(deps, cfg); err != nil {
		return err
	}
	vaultConfigureOIDC(deps, cfg, rootToken)
	return nil
}

// vaultReadRootToken reads the root token from the K8s Secret written by
// VaultPostInstall (vault-init-keys) or by `proxkube vault init` (vault-unseal-keys).
func vaultReadRootToken(cfg core.Config) string {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, name := range []string{"vault-init-keys", "vault-unseal-keys"} {
		sec, err := client.CoreV1().Secrets("vault").Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			continue
		}
		if raw, ok := sec.Data["init.json"]; ok {
			if t := extractJSONString(string(raw), "root_token"); t != "" {
				return t
			}
		}
		if raw, ok := sec.Data["root-token"]; ok {
			if t := strings.TrimSpace(string(raw)); t != "" {
				return t
			}
		}
	}
	return ""
}

// vaultConfigureOIDC creates an Authentik OIDC application for Vault and
// configures Vault's OIDC auth method. Only k8s-admins members can log in.
// Idempotent — safe to call on reinstall. Skipped when Authentik is not installed
// or not reachable.
func vaultConfigureOIDC(deps *Deps, cfg core.Config, rootToken string) {
	if !envBool(cfg, "ADDON_AUTHENTIK", false) || rootToken == "" {
		return
	}
	domain := clusterDomain(cfg)
	if domain == "" {
		return
	}

	// Quick reachability check — don't wait if Authentik isn't installed yet.
	if _, _, err := deps.ExecInFirstPod(cfg, "authentik",
		"app.kubernetes.io/component=worker", []string{"echo", "ok"}, nil); err != nil {
		fmt.Println("  vault: Authentik not reachable, skipping OIDC setup (run 'addon install vault' after Authentik)")
		return
	}

	fmt.Println("  vault: configuring Authentik OIDC auth…")
	vaultFQDN := "vault." + domain
	redirectURIs := []string{
		"https://" + vaultFQDN + "/ui/vault/auth/oidc/oidc/callback",
		"http://localhost:8250/oidc/callback",
	}

	clientID, clientSecret, err := AuthentikCreateOIDCApp(cfg, "vault", redirectURIs)
	if err != nil {
		fmt.Printf("  vault: warn: Authentik OIDC app: %v\n", err)
		return
	}
	fmt.Printf("  vault: Authentik app created (client_id=%s)\n", clientID)

	issuerURL := "https://auth." + domain + "/application/o/vault/"
	if err := vaultWriteOIDCConfig(deps, cfg, rootToken, issuerURL, clientID, clientSecret, vaultFQDN); err != nil {
		fmt.Printf("  vault: warn: OIDC config: %v\n", err)
		return
	}
	fmt.Println("  vault: ✓ OIDC configured — only k8s-admins group can log in")
	fmt.Printf("  vault: open https://%s/ui/ → Method: OIDC → Sign in with Authentik\n", vaultFQDN)
}

// AuthentikAddRedirectAndGetCreds adds a redirect URI to the existing
// `kubernetes` Authentik app (created by the OIDC kubectl setup) without
// removing any redirect URIs that are already there, and returns the app's
// client_id and client_secret. Used by services that authenticate to the
// Kubernetes API server using the OIDC ID token (Headlamp) — they MUST
// share the same Authentik app as kube-apiserver, otherwise tokens issued
// by another app are rejected with "issuer mismatch" by kube-apiserver.
//
// Returns an error if the `kubernetes` app does not exist yet (typically
// happens when the OIDC kubectl setup has not been run).
func AuthentikAddRedirectAndGetCreds(cfg core.Config, redirectURI string) (clientID, clientSecret string, err error) {
	script := strings.Join([]string{
		"import os, django, json, sys",
		"os.environ.setdefault('DJANGO_SETTINGS_MODULE', 'authentik.root.settings')",
		"django.setup()",
		"from authentik.providers.oauth2.models import OAuth2Provider",
		"p = OAuth2Provider.objects.filter(name='kubernetes').first()",
		"if not p: sys.stderr.write('ERROR: kubernetes app not found\\n'); sys.exit(1)",
		"try:",
		"  from authentik.providers.oauth2.models import RedirectURI, RedirectURIMatchingMode",
		"  existing = list(p.redirect_uris) if p.redirect_uris else []",
		"  if not any(getattr(u,'url',str(u)) == '" + redirectURI + "' for u in existing):",
		"    existing.append(RedirectURI(url='" + redirectURI + "', matching_mode=RedirectURIMatchingMode.STRICT))",
		"    p.redirect_uris = existing",
		"    p.save()",
		"except ImportError:",
		"  s = p.redirect_uris or ''",
		"  parts = [x for x in s.split('\\n') if x.strip()]",
		"  if '" + redirectURI + "' not in parts:",
		"    parts.append('" + redirectURI + "')",
		"    p.redirect_uris = '\\n'.join(parts)",
		"    p.save()",
		"print(json.dumps({'client_id': p.client_id, 'client_secret': str(p.client_secret)}))",
	}, "\n")

	out, execErr := kubectlRunTimeout(cfg, 60*time.Second,
		"exec", "-n", "authentik", "deploy/authentik-server", "--",
		"python", "-c", script,
	)
	if execErr != nil {
		return "", "", fmt.Errorf("exec script: %w\n%s", execErr, withoutAuthentikLog(out))
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var m map[string]string
		if json.Unmarshal([]byte(line), &m) == nil {
			if id, ok := m["client_id"]; ok && id != "" {
				return id, m["client_secret"], nil
			}
		}
	}
	return "", "", fmt.Errorf("kubernetes app not found or no credentials in output: %q", out)
}

// AuthentikCreateOIDCApp creates (or updates) an OAuth2/OIDC provider + application
// in Authentik with the given app name (e.g. "vault", "headlamp") and returns the
// client_id and client_secret. The Authentik issuer URL becomes
// https://auth.<domain>/application/o/<appName>/.
//
// Uses the same pattern as CreateAuthentikOIDCProvider in internal/lifecycle/oidc:
// django.setup() must be called explicitly, and we exec into the server pod via kubectl.
func AuthentikCreateOIDCApp(cfg core.Config, appName string, redirectURIs []string) (clientID, clientSecret string, err error) {
	// Build a newline-separated redirect URI string for older Authentik; newer
	// Authentik (≥2024.x) uses RedirectURI dataclass objects — handled via try/except.
	uriLines := strings.Join(redirectURIs, "\\n")
	displayName := strings.ToUpper(appName[:1]) + appName[1:]
	if appName == "argocd" {
		displayName = "Argo CD"
	}

	script := strings.Join([]string{
		"import os, django, json",
		"os.environ.setdefault('DJANGO_SETTINGS_MODULE', 'authentik.root.settings')",
		"django.setup()",
		"from authentik.flows.models import Flow",
		"from authentik.core.models import Application",
		"from authentik.providers.oauth2.models import OAuth2Provider, ScopeMapping",
		"from authentik.crypto.models import CertificateKeyPair",
		"try:",
		"  from authentik.providers.oauth2.models import RedirectURI, RedirectURIMatchingMode",
		"  uris = [RedirectURI(url=u, matching_mode=RedirectURIMatchingMode.STRICT) for u in '" + uriLines + "'.split('\\n')]",
		"except ImportError:",
		"  uris = '" + uriLines + "'",
		"flow = Flow.objects.filter(designation='authorization').first()",
		"if not flow: raise SystemExit('ERROR: no authorization flow')",
		"cert = CertificateKeyPair.objects.filter(name__icontains='self-signed').first() or CertificateKeyPair.objects.first()",
		"scopes = list(ScopeMapping.objects.filter(scope_name__in=['openid','email','profile']))",
		"groups_scope = ScopeMapping.objects.filter(managed='goauthentik.io/providers/oauth2/scope-groups').first()",
		"if groups_scope: scopes.append(groups_scope)",
		"provider, _ = OAuth2Provider.objects.get_or_create(name='" + appName + "', defaults={'authorization_flow': flow, 'client_type': 'confidential', 'redirect_uris': uris, 'signing_key': cert})",
		"provider.redirect_uris = uris",
		"provider.property_mappings.set(scopes)",
		// since 2026.5 a provider allows nothing by itself, older ones have no such field
		"if hasattr(provider, 'grant_types'): provider.grant_types = ['authorization_code', 'refresh_token']",
		"provider.save()",
		"app, _ = Application.objects.get_or_create(slug='" + appName + "', defaults={'name': '" + displayName + "', 'provider': provider})",
		"if not app.provider: app.provider = provider; app.save()",
		"if app.name == 'Argocd': app.name = 'Argo CD'; app.save()", // versions before 1.6.68
		"if not app.meta_icon: app.meta_icon = '" + appIcon(strings.Replace(appName, "argocd", "argo-cd", 1)) + "'; app.save()",
		"print(json.dumps({'client_id': provider.client_id, 'client_secret': str(provider.client_secret)}))",
	}, "\n")

	out, execErr := kubectlRunTimeout(cfg, 60*time.Second,
		"exec", "-n", "authentik", "deploy/authentik-server", "--",
		"python", "-c", script,
	)
	if execErr != nil {
		return "", "", fmt.Errorf("exec script: %w\n%s", execErr, withoutAuthentikLog(out))
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var m map[string]string
		if json.Unmarshal([]byte(line), &m) == nil {
			if id, ok := m["client_id"]; ok && id != "" {
				return id, m["client_secret"], nil
			}
		}
	}
	return "", "", fmt.Errorf("no credentials in output: %q", out)
}

// vaultWriteOIDCConfig enables and configures the OIDC auth method in Vault.
// Sets listing_visibility=unauth so the Vault UI defaults to OIDC at the login screen.
func vaultWriteOIDCConfig(deps *Deps, cfg core.Config, rootToken, issuerURL, clientID, clientSecret, vaultFQDN string) error {
	// vault write accepts '-' to read the full request body as JSON from stdin.
	// This is the only reliable way to pass map-typed fields like bound_claims
	// — key=value positional args cannot express nested JSON structures.
	roleJSON := fmt.Sprintf(
		`{"user_claim":"email","groups_claim":"groups","oidc_scopes":["email","profile","groups"],"allowed_redirect_uris":["https://%s/ui/vault/auth/oidc/oidc/callback","http://localhost:8250/oidc/callback"],"bound_audiences":["%s"],"bound_claims":{"groups":["k8s-admins"]},"token_policies":["vault-admin"],"token_ttl":"1h"}`,
		vaultFQDN, clientID,
	)
	script := fmt.Sprintf(`set -e
export VAULT_TOKEN='%s'
export VAULT_ADDR='http://127.0.0.1:8200'

vault auth enable oidc 2>/dev/null || true

vault write auth/oidc/config \
  oidc_discovery_url='%s' \
  oidc_client_id='%s' \
  oidc_client_secret='%s' \
  default_role=k8s-admins

vault policy write vault-admin - <<'POLICY'
path "*" { capabilities = ["create","read","update","delete","list","sudo"] }
POLICY

echo '%s' | vault write auth/oidc/role/k8s-admins -

vault auth tune -listing-visibility=unauth oidc/

echo VAULT_OIDC_OK
`, rootToken, issuerURL, clientID, clientSecret, roleJSON)

	out, stderr, execErr := deps.ExecInPod(cfg, "vault", "vault-0", "",
		[]string{"/bin/sh", "-c", script}, nil)
	if execErr != nil {
		return fmt.Errorf("vault oidc script: %w\n%s\n%s", execErr, out, stderr)
	}
	if !strings.Contains(out, "VAULT_OIDC_OK") {
		return fmt.Errorf("oidc script did not complete:\n%s\n%s", out, stderr)
	}
	return nil
}

// vaultWaitReady polls vault status until the process is reachable (max 3 min).
func vaultWaitReady(deps *Deps, cfg core.Config) {
	fmt.Println("  vault: waiting for vault-0 process to accept connections…")
	for i := 0; i < 36; i++ {
		out, _, _ := deps.ExecInPod(cfg, "vault", "vault-0", "",
			[]string{"vault", "status", "-format=json"}, nil)
		if strings.Contains(out, `"sealed"`) {
			return
		}
		time.Sleep(5 * time.Second)
	}
	fmt.Println("  vault: warn: vault-0 did not become ready within 3m")
}

// vaultUnsealAll unseals every vault server pod using the first 3 keys.
func vaultUnsealAll(deps *Deps, cfg core.Config, keys []string) {
	pods := vaultListPods(cfg)
	for _, pod := range pods {
		fmt.Printf("  vault: unsealing %s…\n", pod)
		for i, key := range keys {
			if i >= 3 {
				break
			}
			if _, _, err := deps.ExecInPod(cfg, "vault", pod, "",
				[]string{"vault", "operator", "unseal", key}, nil); err != nil {
				fmt.Printf("  vault: warn: %s unseal key %d: %v\n", pod, i+1, err)
			}
		}
	}
}

// vaultListPods returns the names of vault server pods, falling back to ["vault-0"].
func vaultListPods(cfg core.Config) []string {
	var pods []string
	if client, cerr := core.NewK8sClient(cfg); cerr == nil {
		listCtx, listCancel := context.WithTimeout(context.Background(), 10*time.Second)
		podList, perr := client.CoreV1().Pods("vault").List(listCtx, metav1.ListOptions{
			LabelSelector: "app.kubernetes.io/name=vault,component=server",
		})
		listCancel()
		if perr == nil {
			for _, p := range podList.Items {
				pods = append(pods, p.Name)
			}
		}
	}
	if len(pods) == 0 {
		return []string{"vault-0"}
	}
	return pods
}

// vaultEnableKV enables the kv-v2 secrets engine using the root token from initOut.
func vaultEnableKV(deps *Deps, cfg core.Config, initOut string) {
	rootToken := extractJSONString(initOut, "root_token")
	if rootToken == "" {
		return
	}
	if _, _, err := deps.ExecInPod(cfg, "vault", "vault-0", "",
		[]string{"env", "VAULT_TOKEN=" + rootToken,
			"vault", "secrets", "enable", "-path=secret", "kv-v2"}, nil); err != nil {
		fmt.Printf("  vault: warn: enable kv-v2: %v\n", err)
	} else {
		fmt.Println("  vault: kv-v2 enabled at 'secret/'")
	}
}

func vaultCreateIngress(deps *Deps, cfg core.Config) error {
	domain := clusterDomain(cfg)
	if domain == "" {
		return nil
	}
	fqdn := "vault." + domain
	fmt.Printf("  vault: creating Ingress for %s\n", fqdn)
	return manifestApply(cfg, manifest.SimpleIngress, manifest.IngressVars{
		Name:             "vault",
		Namespace:        "vault",
		FQDN:             fqdn,
		ServiceName:      "vault-ui",
		ServicePort:      8200,
		IngressClassName: deps.AddonIngressClass(cfg, "vault"),
		IssuerAnnotation: issuerAnnotation(cfg),
		EDNSAnnotation:   externalDNSAnnotationFor(deps, cfg, fqdn, "vault"),
		TLSSection:       tlsSection(cfg, fqdn),
	})
}

func extractJSONString(jsonStr, key string) string {
	needle := `"` + key + `":`
	idx := strings.Index(jsonStr, needle)
	if idx < 0 {
		return ""
	}
	rest := strings.TrimSpace(jsonStr[idx+len(needle):])
	if !strings.HasPrefix(rest, `"`) {
		return ""
	}
	rest = rest[1:]
	end := strings.Index(rest, `"`)
	if end < 0 {
		return ""
	}
	return rest[:end]
}

func extractJSONStringArray(jsonStr, key string) []string {
	needle := `"` + key + `":`
	idx := strings.Index(jsonStr, needle)
	if idx < 0 {
		return nil
	}
	rest := strings.TrimSpace(jsonStr[idx+len(needle):])
	if !strings.HasPrefix(rest, "[") {
		return nil
	}
	end := strings.Index(rest, "]")
	if end < 0 {
		return nil
	}
	block := rest[1:end]
	var out []string
	for _, part := range strings.Split(block, ",") {
		val := strings.Trim(strings.TrimSpace(part), `"`)
		if val != "" {
			out = append(out, val)
		}
	}
	return out
}

// ── vaultwarden ───────────────────────────────────────────────────────────────

// VaultwardenPostInstall deploys Vaultwarden with PVC, secret, and Ingress.
func VaultwardenPostInstall(deps *Deps, cfg core.Config) error {
	ensureNamespace(cfg, "vaultwarden")
	ApplyPodSecurityLabels(cfg, "vaultwarden", "vaultwarden")

	sc := storageClassForAddon(deps, cfg, "")
	scLine := ""
	if sc != "" {
		scLine = "  storageClassName: " + sc + "\n"
	}
	storage := strings.TrimSpace(envString(cfg, "VAULTWARDEN_STORAGE"))
	if storage == "" {
		storage = "5Gi"
	}

	fmt.Println("  vaultwarden: applying PVC")
	if err := manifestApply(cfg, manifest.VaultwardenPVC, manifest.VaultwardenPVCVars{
		Storage:          storage,
		StorageClassLine: scLine,
	}); err != nil {
		fmt.Printf("  vaultwarden: warn: PVC: %v\n", err)
	}

	adminToken := strings.TrimSpace(envString(cfg, "VAULTWARDEN_ADMIN_TOKEN"))
	if adminToken == "" {
		// keep the token across re-installs instead of replacing it every time
		adminToken = existingSecretValue(cfg, "vaultwarden", secretspkg.VaultwardenLogin, "admin_token")
	}
	if adminToken == "" { // until 1.6.46 it was here in plain text
		adminToken = existingSecretValue(cfg, "vaultwarden", "vaultwarden-secret", "ADMIN_TOKEN")
	}
	if adminToken == "" {
		adminToken = randPass(32)
	}
	if err := vaultwardenStoreToken(cfg, adminToken); err != nil {
		fmt.Printf("  vaultwarden: warn: admin token secret: %v\n", err)
	}
	fmt.Println("  vaultwarden: admin token – see proxkube secrets (Desktop: Zugänge)")

	version := strings.TrimSpace(envString(cfg, "VAULTWARDEN_VERSION"))
	if version == "" {
		version = manifest.VaultwardenVersion
	}

	domain := clusterDomain(cfg)
	vwDomain := strings.TrimSpace(envString(cfg, "VAULTWARDEN_DOMAIN"))
	if vwDomain == "" && domain != "" {
		vwDomain = "vaultwarden." + domain
	}

	domainEnvBlock := ""
	if vwDomain != "" {
		domainEnvBlock = fmt.Sprintf("        - name: DOMAIN\n          value: \"https://%s\"\n", vwDomain)
	}

	signups := envBool(cfg, "VAULTWARDEN_SIGNUPS_ALLOWED", false)
	fmt.Println("  vaultwarden: applying deployment + service")
	if err := manifestApply(cfg, manifest.VaultwardenDeploy, manifest.VaultwardenDeployVars{
		Version:        version,
		DomainEnvBlock: domainEnvBlock,
		SignupsAllowed: signups,
	}); err != nil {
		fmt.Printf("  vaultwarden: warn: deployment: %v\n", err)
	}

	if vwDomain == "" {
		return nil
	}
	if !signups {
		fmt.Printf("  vaultwarden: nobody can sign up by themselves. Invite yourself first: https://%s/admin\n", vwDomain)
	}
	fmt.Printf("  vaultwarden: creating Ingress for %s\n", vwDomain)
	return manifestApply(cfg, manifest.VaultwardenIngress, manifest.VaultwardenIngressVars{
		Domain:           vwDomain,
		IngressClassName: deps.AddonIngressClass(cfg, "vaultwarden"),
		IssuerAnnotation: issuerAnnotation(cfg),
		EDNSAnnotation:   externalDNSAnnotationFor(deps, cfg, vwDomain, "vaultwarden"),
		TLSSection:       tlsSection(cfg, vwDomain),
	})
}

// vaultwardenStoreToken gives Vaultwarden only the hash of the admin token. The
// token itself is in a secret that no pod mounts, for `proxkube secrets`.
func vaultwardenStoreToken(cfg core.Config, token string) error {
	hash := token
	if !strings.HasPrefix(token, "$argon2") { // the user may have set a hash
		if err := createOrUpdateSecret(cfg, "vaultwarden", secretspkg.VaultwardenLogin, map[string]string{"admin_token": token}); err != nil {
			return err
		}
		hash = existingSecretValue(cfg, "vaultwarden", "vaultwarden-secret", "ADMIN_TOKEN")
		if argon2Matches(hash, token) {
			return nil
		}
		var err error
		if hash, err = argon2Hash(token); err != nil {
			return err
		}
	}
	if err := createOrUpdateSecret(cfg, "vaultwarden", "vaultwarden-secret", map[string]string{"ADMIN_TOKEN": hash}); err != nil {
		return err
	}
	// a running one reads the token only when it starts, a new one is not there yet
	_, _ = kubectlRun(cfg, "-n", "vaultwarden", "rollout", "restart", "deployment/vaultwarden")
	return nil
}

// The parameters of `vaultwarden hash` (preset bitwarden).
const (
	argonMemory, argonTime, argonLanes = 64 * 1024, 3, 4
	argonPrefix                        = "$argon2id$v=19$m=65536,t=3,p=4$"
)

func argon2PHC(token string, salt []byte) string {
	key := argon2.IDKey([]byte(token), salt, argonTime, argonMemory, argonLanes, 32)
	return argonPrefix + base64.RawStdEncoding.EncodeToString(salt) + "$" + base64.RawStdEncoding.EncodeToString(key)
}

func argon2Hash(token string) (string, error) {
	salt := make([]byte, 32)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	return argon2PHC(token, salt), nil
}

func argon2Matches(phc, token string) bool {
	rest, ok := strings.CutPrefix(phc, argonPrefix)
	if !ok {
		return false
	}
	enc, _, _ := strings.Cut(rest, "$")
	salt, err := base64.RawStdEncoding.DecodeString(enc)
	return err == nil && len(salt) >= 8 && subtle.ConstantTimeCompare([]byte(argon2PHC(token, salt)), []byte(phc)) == 1
}
