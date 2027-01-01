// Package oidc manages OIDC integration for proxkube clusters.
// It detects prerequisites (Authentik installation), creates the Authentik
// OAuth2 provider, and patches kube-apiserver manifests with OIDC flags.
package oidc

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/install"
	kctl "github.com/MarcelSchindel/proxkube/internal/kubectl"
	certpkg "github.com/MarcelSchindel/proxkube/internal/lifecycle/cert"
	sshpkg "github.com/MarcelSchindel/proxkube/internal/ssh"
)

// PrereqResult holds the outcome of CheckPrereqs.
type PrereqResult struct {
	AuthentikInstalled bool
	SuggestedIssuer    string // pre-filled if Authentik is installed
	SuggestedClientID  string
}

// CheckPrereqs detects whether Authentik is installed and suggests defaults.
func CheckPrereqs(cfg core.Config) (PrereqResult, error) {
	result := PrereqResult{
		SuggestedClientID: "kubernetes",
	}

	cs, err := core.NewK8sClient(cfg)
	if err != nil {
		return result, nil // non-fatal: just skip Authentik detection
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	_, nsErr := cs.CoreV1().Namespaces().Get(ctx, "authentik", metav1.GetOptions{})
	result.AuthentikInstalled = nsErr == nil

	if result.AuthentikInstalled {
		domain := clusterDomain(cfg)
		if domain != "" {
			result.SuggestedIssuer = "https://auth." + domain + "/application/o/kubernetes/"
		}
	}

	// Check if OIDC flags are already set on the apiserver
	cp1 := core.IncrementIPv4(cfg.CPIPStart, 0)
	out, _ := sshpkg.VM(cfg, cp1,
		"sudo grep -o -- '--oidc-issuer-url=[^ ]*' /etc/kubernetes/manifests/kube-apiserver.yaml 2>/dev/null || true")
	if url := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(out), "--oidc-issuer-url=")); url != "" {
		result.SuggestedIssuer = url
	}

	return result, nil
}

// CreateAuthentikOIDCProvider creates an OAuth2/OIDC provider "kubernetes" in
// Authentik via kubectl exec. Returns the client_id and client_secret.
func CreateAuthentikOIDCProvider(cfg core.Config, onLine func(string)) (clientID, clientSecret string, err error) {
	onLine("→ Creating Authentik OIDC provider via kubectl exec…")

	// Python script executed inside the Authentik server container.
	// We must call django.setup() explicitly because kubectl exec does not
	// inherit the DJANGO_SETTINGS_MODULE env var from the container entrypoint.
	// Authentik >= 2024.x changed redirect_uris from a plain newline-separated
	// string to a list of RedirectURI dataclass objects. We handle both formats
	// with a try/except so the script works on older installs too.
	script := strings.Join([]string{
		"import os, django",
		"os.environ.setdefault('DJANGO_SETTINGS_MODULE', 'authentik.root.settings')",
		"django.setup()",
		"import json",
		"from authentik.flows.models import Flow",
		"from authentik.core.models import Application",
		"from authentik.providers.oauth2.models import OAuth2Provider, ScopeMapping",
		"try:",
		"  from authentik.providers.oauth2.models import RedirectURI, RedirectURIMatchingMode",
		"  uris = [RedirectURI(url='http://localhost:8000', matching_mode=RedirectURIMatchingMode.STRICT), RedirectURI(url='http://localhost:18000', matching_mode=RedirectURIMatchingMode.STRICT)]",
		"except ImportError:",
		"  uris = 'http://localhost:8000\\nhttp://localhost:18000'",
		"flow = Flow.objects.filter(designation='authorization').first()",
		"if not flow: raise SystemExit('ERROR: no authorization flow')",
		"scopes = list(ScopeMapping.objects.filter(scope_name__in=['openid','email','profile','offline_access']))",
		"provider, _ = OAuth2Provider.objects.get_or_create(name='kubernetes', defaults={'authorization_flow': flow, 'client_type': 'confidential', 'client_id': 'kubernetes', 'redirect_uris': uris})",
		"if hasattr(provider, 'grant_types'): provider.grant_types = ['authorization_code', 'refresh_token']",
		"provider.property_mappings.set(scopes); provider.save()",
		"app, _ = Application.objects.get_or_create(slug='kubernetes', defaults={'name':'Kubernetes','provider':provider})",
		"if not app.provider: app.provider = provider; app.save()",
		"print(json.dumps({'client_id': provider.client_id, 'client_secret': str(provider.client_secret)}))",
	}, "\n")

	out, execErr := kctl.RunTimeout(cfg, 60*time.Second,
		"exec", "-n", "authentik", "deploy/authentik-server", "--",
		"python", "-c", script,
	)
	if execErr != nil {
		return "", "", fmt.Errorf("kubectl exec into authentik: %w\n%s", execErr, out)
	}

	// Find the JSON line in the output
	var result struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "{") {
			if jErr := json.Unmarshal([]byte(line), &result); jErr == nil && result.ClientID != "" {
				break
			}
		}
	}
	if result.ClientID == "" {
		return "", "", fmt.Errorf("could not parse Authentik response: %s", out)
	}
	onLine(fmt.Sprintf("  ✓ Provider created: client_id=%s", result.ClientID))

	// Assign an RS256 signing key and add the groups scope so kube-apiserver
	// can validate JWTs and extract group membership.
	postScript := `import os, django
os.environ.setdefault('DJANGO_SETTINGS_MODULE', 'authentik.root.settings')
django.setup()
from authentik.crypto.models import CertificateKeyPair
from authentik.providers.oauth2.models import OAuth2Provider, ScopeMapping
from authentik.core.models import Group, User

provider = OAuth2Provider.objects.get(name='kubernetes')

# RS256 signing key
cert = CertificateKeyPair.objects.filter(name__icontains='self-signed').first() \
    or CertificateKeyPair.objects.first()
if cert:
    provider.signing_key = cert
    provider.save()
    print('signing_key set:', cert.name)
else:
    print('WARN: no certificate found, provider will use HS256')

# Ensure groups scope is included
groups_scope = ScopeMapping.objects.filter(managed='goauthentik.io/providers/oauth2/scope-groups').first()
if not groups_scope:
    groups_scope = ScopeMapping.objects.filter(name__icontains='group').first()
if groups_scope and not provider.property_mappings.filter(pk=groups_scope.pk).exists():
    provider.property_mappings.add(groups_scope)
    provider.save()
    print('groups scope added:', groups_scope.scope_name)

# Create k8s-admins group and add admin users to it
group, created = Group.objects.get_or_create(name='k8s-admins')
try:
    for u in User.objects.filter(roles__name='authentik Admins', is_active=True):
        group.users.add(u)
except Exception:
    pass
admin = User.objects.filter(username='akadmin').first()
if admin:
    group.users.add(admin)
group.save()
members = list(group.users.values_list('email', flat=True))
verb = 'created' if created else 'updated'
print(f'k8s-admins group {verb}, members: {members}')
`
	postOut, _ := kctl.RunTimeout(cfg, 60*time.Second,
		"exec", "-n", "authentik", "deploy/authentik-server", "--",
		"python", "-c", postScript,
	)
	for _, l := range strings.Split(strings.TrimSpace(postOut), "\n") {
		if l != "" {
			onLine("  " + l)
		}
	}

	return result.ClientID, result.ClientSecret, nil
}

// ConfigureKubeAPIServerOIDC patches kube-apiserver.yaml on every CP to add
// OIDC flags, then waits for the apiserver to recover.
//
//nolint:gocognit // Linear per-CP patch + recovery sequence; reads top-to-bottom.
func ConfigureKubeAPIServerOIDC(cfg core.Config, issuerURL, clientID, clientSecret string, onLine func(string)) error {
	if cfg.CPCount < 1 {
		return fmt.Errorf("CP_COUNT must be ≥ 1")
	}

	// Python patch script; uses stdlib only (yaml not guaranteed on all distros,
	// so we fall back to a line-based insert).
	patchScript := fmt.Sprintf(`
import sys, re

manifest = '/etc/kubernetes/manifests/kube-apiserver.yaml'
with open(manifest) as f:
    lines = f.readlines()

# Remove any existing --oidc-* flags
lines = [l for l in lines if '--oidc-' not in l]

# Find the last kube-apiserver command-line flag and insert after it
oidc_flags = [
    '    - --oidc-issuer-url=%s\n',
    '    - --oidc-client-id=%s\n',
    '    - --oidc-username-claim=email\n',
    '    - --oidc-groups-claim=groups\n',
]
insert_after = -1
for i, l in enumerate(lines):
    if l.strip().startswith('- --'):
        insert_after = i
if insert_after < 0:
    print('ERROR: could not locate command flags in kube-apiserver.yaml')
    sys.exit(1)
for j, flag in enumerate(oidc_flags):
    lines.insert(insert_after + 1 + j, flag)
with open(manifest, 'w') as f:
    f.writelines(lines)
print('patched')
`, issuerURL, clientID)

	for i := 0; i < cfg.CPCount; i++ {
		ip := core.IncrementIPv4(cfg.CPIPStart, i)
		onLine(fmt.Sprintf("══ cp-%d (%s) ══", i+1, ip))

		onLine("  → Patching /etc/kubernetes/manifests/kube-apiserver.yaml…")
		out, err := sshpkg.VM(cfg, ip, "sudo python3 -c "+install.ShellEscape(patchScript))
		for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
			if l != "" {
				onLine("    " + l)
			}
		}
		if err != nil {
			return fmt.Errorf("cp-%d (%s): patch apiserver manifest: %w", i+1, ip, err)
		}

		// Kubelet detects the manifest change and restarts the apiserver pod (~10-30s).
		// We just wait for /healthz to come back.
		onLine("  → Waiting for API server to reload (~30s)…")
		time.Sleep(15 * time.Second)
		if err := certpkg.WaitControlPlane(cfg, ip); err != nil {
			return fmt.Errorf("cp-%d (%s): API server did not recover: %w", i+1, ip, err)
		}
		onLine("  ✓ API server healthy with OIDC config")
	}

	installHairpinNAT(cfg, issuerURL, onLine)
	createOIDCClusterRoleBinding(cfg, onLine)
	reconfigureHeadlampIfInstalled(cfg, onLine)

	onLine("")
	onLine("✓ kube-apiserver configured for OIDC.")
	onLine("")
	// Determine public API endpoint for kubeconfig instructions.
	// Priority: explicit APISERVER_EXTRA_SANS > auto-detected Proxmox public IP > LB VIP > CP1 IP
	apiEndpoint := core.IncrementIPv4(cfg.CPIPStart, 0)
	if cfg.LBEnabled && strings.TrimSpace(cfg.LBVIP) != "" {
		apiEndpoint = strings.TrimSpace(cfg.LBVIP)
	}
	if pubIPRaw, pveErr := sshpkg.Run(cfg,
		"ip route get 8.8.8.8 2>/dev/null | awk '{for(i=1;i<=NF;i++) if($i==\"src\") print $(i+1); exit}'",
	); pveErr == nil {
		if pubIP := strings.TrimSpace(pubIPRaw); pubIP != "" {
			apiEndpoint = pubIP
		}
	}
	if sans := strings.TrimSpace(cfg.APIServerExtraSANs); sans != "" {
		if first := strings.TrimSpace(strings.SplitN(sans, ",", 2)[0]); first != "" {
			apiEndpoint = first
		}
	}

	// Read CA cert from first CP node and save it on the Proxmox host
	cp1 := core.IncrementIPv4(cfg.CPIPStart, 0)
	caCert, _ := sshpkg.VM(cfg, cp1, "cat /etc/kubernetes/pki/ca.crt")
	caCert = strings.TrimSpace(caCert)
	proxmoxCACertPath := "~/.kube/proxkube/ca.crt"
	if caCert != "" {
		if _, saveErr := sshpkg.Run(cfg, fmt.Sprintf(
			"mkdir -p ~/.kube/proxkube && cat > %s << 'PROXKUBEEOF'\n%s\nPROXKUBEEOF",
			proxmoxCACertPath, caCert,
		)); saveErr != nil {
			onLine(fmt.Sprintf("  warn: could not save CA cert on Proxmox: %v", saveErr))
		} else {
			onLine(fmt.Sprintf("  ✓ CA cert saved on Proxmox at %s", proxmoxCACertPath))
		}
	}

	onLine("Run on your local machine to set up OIDC kubectl access:")
	onLine("")
	onLine("  # 1. Save CA certificate (fetch from Proxmox):")
	onLine("  mkdir -p ~/.kube/proxkube")
	onLine(fmt.Sprintf("  ssh root@%s \"cat %s\" > ~/.kube/proxkube/ca.crt", cfg.ProxmoxHost, proxmoxCACertPath))
	onLine("")
	onLine("  # 2. Add cluster:")
	onLine(fmt.Sprintf("  kubectl config set-cluster %s --server=https://%s:6443 --certificate-authority=$HOME/.kube/proxkube/ca.crt --embed-certs=true", cfg.ClusterName, apiEndpoint))
	onLine("")
	onLine("  # 3. Add OIDC credentials:")
	onLine("  kubectl config set-credentials oidc-user \\")
	onLine("    --exec-api-version=client.authentication.k8s.io/v1beta1 \\")
	onLine("    --exec-command=kubelogin \\")
	onLine("    --exec-arg=get-token \\")
	onLine(fmt.Sprintf("    --exec-arg=--oidc-issuer-url=%s \\", issuerURL))
	onLine(fmt.Sprintf("    --exec-arg=--oidc-client-id=%s \\", clientID))
	if clientSecret != "" {
		onLine(fmt.Sprintf("    --exec-arg=--oidc-client-secret=%s \\", clientSecret))
	}
	onLine("    --exec-arg=--oidc-extra-scope=email \\")
	onLine("    --exec-arg=--oidc-extra-scope=profile \\")
	onLine("    --exec-arg=--oidc-extra-scope=groups")
	onLine("")
	onLine("  # 4. Add context:")
	onLine(fmt.Sprintf("  kubectl config set-context oidc@%s --cluster=%s --user=oidc-user", cfg.ClusterName, cfg.ClusterName))
	onLine("")
	onLine("Any Authentik user in the 'k8s-admins' group gets cluster-admin access.")
	return nil
}

// createOIDCClusterRoleBinding creates a ClusterRoleBinding that grants
// cluster-admin to members of the Authentik 'k8s-admins' group.
func createOIDCClusterRoleBinding(cfg core.Config, onLine func(string)) {
	onLine("  → Creating ClusterRoleBinding for OIDC group k8s-admins…")
	manifest := `apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: oidc-k8s-admins
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: cluster-admin
subjects:
- apiGroup: rbac.authorization.k8s.io
  kind: Group
  name: k8s-admins
`
	if err := kctl.Apply(cfg, manifest); err != nil {
		onLine(fmt.Sprintf("  warn: ClusterRoleBinding: %v", err))
		return
	}
	onLine("  ✓ ClusterRoleBinding oidc-k8s-admins → cluster-admin (group: k8s-admins)")
}

// reconfigureHeadlampIfInstalled re-points the headlamp-oidc-credentials
// Secret at the kubernetes Authentik app once that app is created (so its
// OIDC tokens are accepted by the now-OIDC-enabled kube-apiserver).
//
// Headlamp uses the OIDC ID token AS the kubeconfig token, so its OIDC
// issuer must match what kube-apiserver trusts. When headlamp is installed
// before this OIDC kubectl setup runs (typical homelab installer order),
// its initial Secret either doesn't exist or points at a placeholder;
// after the setup creates the kubernetes app, we update Headlamp to use it.
func reconfigureHeadlampIfInstalled(cfg core.Config, onLine func(string)) {
	cs, err := core.NewK8sClient(cfg)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, nsErr := cs.CoreV1().Namespaces().Get(ctx, "headlamp", metav1.GetOptions{}); nsErr != nil {
		return // headlamp not installed
	}

	domain := clusterDomain(cfg)
	if domain == "" {
		return
	}
	headlampFQDN := "headlamp." + domain
	redirectURI := "https://" + headlampFQDN + "/oidc-callback"

	onLine("→ Updating Headlamp to use the kubernetes Authentik app…")

	// Add Headlamp's redirect URI to the kubernetes app and read its creds.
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
	out, execErr := kctl.RunTimeout(cfg, 60*time.Second,
		"exec", "-n", "authentik", "deploy/authentik-server", "--",
		"python", "-c", script,
	)
	if execErr != nil {
		onLine(fmt.Sprintf("  warn: Authentik exec: %v", execErr))
		return
	}
	var creds struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "{") {
			_ = json.Unmarshal([]byte(line), &creds)
			break
		}
	}
	if creds.ClientID == "" {
		onLine("  warn: could not read kubernetes app credentials")
		return
	}

	issuerURL := "https://auth." + domain + "/application/o/kubernetes/"
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "headlamp-oidc-credentials", Namespace: "headlamp"},
		StringData: map[string]string{
			"OIDC_CLIENT_ID":     creds.ClientID,
			"OIDC_CLIENT_SECRET": creds.ClientSecret,
			"OIDC_ISSUER_URL":    issuerURL,
			"OIDC_SCOPES":        "openid email groups profile",
		},
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel2()
	if _, gErr := cs.CoreV1().Secrets("headlamp").Get(ctx2, secret.Name, metav1.GetOptions{}); gErr == nil {
		_, _ = cs.CoreV1().Secrets("headlamp").Update(ctx2, secret, metav1.UpdateOptions{})
	} else {
		_, _ = cs.CoreV1().Secrets("headlamp").Create(ctx2, secret, metav1.CreateOptions{})
	}

	if _, err := kctl.Run(cfg, "rollout", "restart",
		"deployment/headlamp", "-n", "headlamp"); err != nil {
		onLine(fmt.Sprintf("  warn: rollout restart: %v", err))
	}
	onLine("  ✓ Headlamp re-pointed at kubernetes Authentik app + restarted")
}

// installHairpinNAT adds a persistent iptables DNAT rule on each CP node so
// kube-apiserver can reach the OIDC discovery endpoint when the issuer hostname
// resolves to the node's own public IP (Hetzner/bare-metal hairpin NAT problem).
//
//nolint:gocognit // Linear per-CP iptables rule install; reads top-to-bottom.
func installHairpinNAT(cfg core.Config, issuerURL string, onLine func(string)) {
	// Extract hostname from issuer URL
	hostname := issuerURL
	if idx := strings.Index(hostname, "://"); idx >= 0 {
		hostname = hostname[idx+3:]
	}
	if idx := strings.Index(hostname, "/"); idx >= 0 {
		hostname = hostname[:idx]
	}

	onLine("  → Installing hairpin NAT on CP nodes…")

	// Get Traefik HTTPS NodePort
	nodePortOut, err := kctl.RunTimeout(cfg, 15*time.Second,
		"get", "svc", "traefik", "-n", "traefik",
		"-o", `jsonpath={.spec.ports[?(@.name=="websecure")].nodePort}`,
	)
	if err != nil || strings.TrimSpace(nodePortOut) == "" {
		onLine("  warn: could not get Traefik nodePort, skipping hairpin NAT")
		return
	}
	nodePort := strings.TrimSpace(nodePortOut)

	// Get first worker node internal IP
	workerIPOut, err := kctl.RunTimeout(cfg, 15*time.Second,
		"get", "nodes",
		"-l", "!node-role.kubernetes.io/control-plane",
		"-o", `jsonpath={.items[0].status.addresses[?(@.type=="InternalIP")].address}`,
	)
	if err != nil || strings.TrimSpace(workerIPOut) == "" {
		onLine("  warn: could not get worker node IP, skipping hairpin NAT")
		return
	}
	workerIP := strings.TrimSpace(workerIPOut)

	for i := 0; i < cfg.CPCount; i++ {
		ip := core.IncrementIPv4(cfg.CPIPStart, i)

		// Resolve public IP of OIDC issuer from this CP node
		pubIPOut, _ := sshpkg.VM(cfg, ip,
			"getent hosts "+hostname+" 2>/dev/null | awk '{print $1}' | head -1")
		pubIP := strings.TrimSpace(pubIPOut)
		if pubIP == "" {
			onLine(fmt.Sprintf("  warn: cp-%d: could not resolve %s, skipping", i+1, hostname))
			continue
		}

		httpsNodePort := nodePort
		httpNodePortOut, _ := kctl.RunTimeout(cfg, 15*time.Second,
			"get", "svc", "traefik", "-n", "traefik",
			"-o", `jsonpath={.spec.ports[?(@.name=="web")].nodePort}`,
		)
		httpNodePort := strings.TrimSpace(httpNodePortOut)
		if httpNodePort == "" {
			httpNodePort = "30080"
		}

		destHTTPS := workerIP + ":" + httpsNodePort
		destHTTP := workerIP + ":" + httpNodePort

		addRule := func(dport, dest string) {
			check := fmt.Sprintf("sudo iptables -t nat -C OUTPUT -d %s -p tcp --dport %s -j DNAT --to-destination %s 2>/dev/null", pubIP, dport, dest)
			add := fmt.Sprintf("sudo iptables -t nat -A OUTPUT -d %s -p tcp --dport %s -j DNAT --to-destination %s", pubIP, dport, dest)
			if _, checkErr := sshpkg.VM(cfg, ip, check); checkErr != nil {
				if _, addErr := sshpkg.VM(cfg, ip, add); addErr != nil {
					onLine(fmt.Sprintf("  warn: cp-%d: iptables port %s: %v", i+1, dport, addErr))
				}
			}
		}
		addRule("443", destHTTPS)
		addRule("80", destHTTP)

		// Persist via systemd oneshot so rules survive reboots
		svcContent := fmt.Sprintf(`[Unit]
Description=Hairpin NAT for OIDC (%s)
After=network.target

[Service]
Type=oneshot
ExecStart=/sbin/iptables -t nat -A OUTPUT -d %s -p tcp --dport 443 -j DNAT --to-destination %s
ExecStart=/sbin/iptables -t nat -A OUTPUT -d %s -p tcp --dport 80  -j DNAT --to-destination %s
RemainAfterExit=yes

[Install]
WantedBy=multi-user.target
`, hostname, pubIP, destHTTPS, pubIP, destHTTP)
		encoded := base64.StdEncoding.EncodeToString([]byte(svcContent))
		persistCmd := fmt.Sprintf(
			"echo %s | base64 -d | sudo tee /etc/systemd/system/proxkube-hairpin-nat.service >/dev/null && sudo systemctl daemon-reload && sudo systemctl enable proxkube-hairpin-nat.service",
			encoded)
		if _, persistErr := sshpkg.VM(cfg, ip, persistCmd); persistErr != nil {
			onLine(fmt.Sprintf("  warn: cp-%d: persist hairpin NAT: %v", i+1, persistErr))
		} else {
			onLine(fmt.Sprintf("  ✓ cp-%d (%s): hairpin NAT %s:443→%s :80→%s (persistent)", i+1, ip, pubIP, destHTTPS, destHTTP))
		}
	}
}

// clusterDomain resolves the primary cluster domain from env (Cloudflare first, then ACME).
func clusterDomain(cfg core.Config) string {
	d := strings.TrimSpace(cfg.EnvString("CLOUDFLARE_DOMAIN"))
	if d == "" {
		d = strings.TrimSpace(cfg.EnvString("ADDON_TRAEFIK_ACME_DOMAIN"))
	}
	return d
}
