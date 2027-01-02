package postinstall

// config.go — Helm values generators and --set flag builders for all addons.
// Corresponds to cmd/proxkube/addon_config.go.

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	addonpkg "github.com/MarcelSchindel/proxkube/internal/addon"
	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/grafana"
)

// RandPass returns a random alphanumeric password of length n.
func RandPass(n int) string { return randPass(n) }

// randHex returns n random bytes encoded as a hex string (2n chars).
func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "changeme"
	}
	return hex.EncodeToString(b)
}

// randPass returns a random alphanumeric password of length n.
func randPass(n int) string {
	const chars = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, n*3) // over-allocate to filter
	rand.Read(b)
	var out strings.Builder
	for _, c := range b {
		idx := int(c) % len(chars)
		out.WriteByte(chars[idx])
		if out.Len() >= n {
			break
		}
	}
	return out.String()
}

// AddonHelmValuesYAML returns a YAML values string for addons whose configuration
// cannot be expressed with simple --set flags. Returns "" if not needed.
func AddonHelmValuesYAML(deps *Deps, cfg core.Config, addonName string) string {
	if d := addonpkg.ByName(addonName); d != nil && d.ValuesYAML != nil {
		return d.ValuesYAML(cfg)
	}
	return ""
}

// metricsServerValuesYAML — kubeadm-provisioned clusters serve kubelet metrics
// with self-signed certs, so metrics-server must skip kubelet TLS verification.
func metricsServerValuesYAML(_ core.Config) string {
	return `args:
  - --kubelet-insecure-tls
  - --kubelet-preferred-address-types=InternalIP,Hostname,ExternalIP
defaultArgs:
  - --cert-dir=/tmp
  - --kubelet-use-node-status-port
  - --metric-resolution=15s
`
}

// falcoResponseMode returns the configured Falco response mode.
func falcoResponseMode(cfg core.Config) string {
	switch strings.ToLower(strings.TrimSpace(envString(cfg, "FALCO_RESPONSE_MODE"))) {
	case "annotate":
		return "annotate"
	case "kill":
		return "kill"
	default:
		return "off"
	}
}

// falcoValuesYAML enables falcosidekick with the kubernetesevents output when
// a response mode is selected.
func falcoValuesYAML(cfg core.Config) string {
	if falcoResponseMode(cfg) == "off" {
		return ""
	}
	return `falcosidekick:
  enabled: true
  webui:
    enabled: false
  config:
    kubernetesevents:
      enabled: true
      minimumpriority: warning
`
}

// clusterDomain resolves the primary cluster domain from env.
func clusterDomain(cfg core.Config) string {
	d := strings.TrimSpace(envString(cfg, "CLOUDFLARE_DOMAIN"))
	if d == "" {
		d = strings.TrimSpace(envString(cfg, "ADDON_TRAEFIK_ACME_DOMAIN"))
	}
	return d
}

// storageClassForAddon derives the appropriate storage class for an addon.
func storageClassForAddon(deps *Deps, cfg core.Config, envKey string) string {
	if sc := strings.TrimSpace(envString(cfg, envKey)); sc != "" {
		return sc
	}
	if isAddonInstalled(deps, cfg, "longhorn") {
		return "longhorn"
	}
	return ""
}

// ──────────────────────────────────────────────────────────────────────────────
// traefik
// ──────────────────────────────────────────────────────────────────────────────

func traefikValuesYAML(deps *Deps, cfg core.Config) string {
	var b strings.Builder

	svcType := "NodePort"
	if isAddonInstalled(deps, cfg, "metallb") {
		svcType = "LoadBalancer"
	}
	// chart 43 rejects service.type; service.spec is what it was merged into all along
	fmt.Fprintf(&b, "service:\n  spec:\n    type: %s\n", svcType)
	if svcType == "NodePort" {
		b.WriteString("ports:\n  web:\n    nodePort: 30080\n  websecure:\n    nodePort: 30443\n")
	}

	b.WriteString(`providers:
  kubernetesCRD:
    enabled: true
    allowCrossNamespace: true
  kubernetesIngress:
    enabled: true
log:
  level: INFO
resources:
  requests:
    cpu: 100m
    memory: 128Mi
  limits:
    cpu: 1
    memory: 512Mi
`)

	// HA: several replicas on different nodes, never all evicted at once
	if n, err := strconv.Atoi(strings.TrimSpace(envString(cfg, "TRAEFIK_REPLICAS"))); err == nil && n > 1 {
		fmt.Fprintf(&b, `deployment:
  replicas: %d
podDisruptionBudget:
  enabled: true
  minAvailable: 1
topologySpreadConstraints:
- maxSkew: 1
  topologyKey: kubernetes.io/hostname
  whenUnsatisfiable: ScheduleAnyway
  labelSelector:
    matchLabels:
      app.kubernetes.io/name: traefik
`, n)
	}

	if envBool(cfg, "ADDON_TRAEFIK_DASHBOARD", false) {
		b.WriteString("api:\n  dashboard: true\n  insecure: true\n")
	}

	if envBool(cfg, "ADDON_TRAEFIK_LETS_ENCRYPT", false) {
		email := strings.TrimSpace(envString(cfg, "ADDON_TRAEFIK_ACME_EMAIL"))
		fmt.Fprintf(&b, `certificatesResolvers:
  letsencrypt:
    acme:
      email: %s
      storage: /data/acme.json
      httpChallenge:
        entryPoint: web
persistence:
  enabled: true
  size: 128Mi
`, email)
	}

	return b.String()
}

// ──────────────────────────────────────────────────────────────────────────────
// monitoring (kube-prometheus-stack)
// ──────────────────────────────────────────────────────────────────────────────

func monitoringValuesYAML(cfg core.Config) string {
	gfPass := strings.TrimSpace(envString(cfg, "MONITORING_GRAFANA_PASSWORD"))
	if gfPass == "" {
		gfPass = randPass(16)
		fmt.Println("  Generated a Grafana password – see proxkube secrets (Desktop: Zugänge); set MONITORING_GRAFANA_PASSWORD to choose your own.")
	}
	small := MonitoringSmall(cfg)
	retention := strings.TrimSpace(envString(cfg, "MONITORING_RETENTION"))
	if retention == "" {
		retention = "7d"
		if small {
			retention = "2d"
		}
	}

	// Grafana OIDC config: stable values inline, credentials loaded from a
	// separate Secret via envFromSecret. The Secret is created at post-install
	// time by grafanaConfigureOIDC and is NOT in the GitOps repo, so ArgoCD
	// reconciles only what's here without ever seeing the credentials.
	domain := clusterDomain(cfg)
	// our own dashboard is the first page, the sidecar stores it there
	oidcBlock := "  grafana.ini:\n    dashboards:\n      default_home_dashboard_path: " + grafana.HomePath + "\n"
	if envBool(cfg, "ADDON_AUTHENTIK", false) && domain != "" {
		grafanaFQDN := "grafana." + domain
		authBase := "https://auth." + domain + "/application/o"
		oidcBlock = fmt.Sprintf(`  envFromSecret: grafana-oidc-credentials
  grafana.ini:
    dashboards:
      default_home_dashboard_path: %s
    server:
      root_url: "https://%s/"
      domain: "%s"
    auth:
      oauth_auto_login: true
      disable_login_form: true
    auth.generic_oauth:
      enabled: true
      name: Authentik
      scopes: "openid email profile"
      auth_url: "%s/authorize/"
      token_url: "%s/token/"
      api_url: "%s/userinfo/"
      role_attribute_path: "contains(groups[*], 'k8s-admins') && 'GrafanaAdmin' || 'Viewer'"
      allow_assign_grafana_admin: true
    users:
      auto_assign_org: true
      auto_assign_org_role: Viewer
`, grafana.HomePath, grafanaFQDN, grafanaFQDN, authBase, authBase, authBase)
	}

	if small {
		return monitoringSmallValuesYAML(gfPass, oidcBlock, retention)
	}
	return fmt.Sprintf(`grafana:
  adminPassword: %q
%s  sidecar:
    datasources:
      enabled: true
      label: grafana_datasource
      labelValue: "1"
    dashboards:
      enabled: true
      label: grafana_dashboard
prometheus:
  prometheusSpec:
    retention: %s
alertmanager:
  enabled: true
kubeEtcd:
  enabled: false
kubeControllerManager:
  enabled: false
kubeScheduler:
  enabled: false
kubeProxy:
  enabled: false
`, gfPass, oidcBlock, retention)
}

// monitoringSmallValuesYAML is the "small" profile: no Alertmanager, short
// retention with a size cap and memory limits on every component, so the
// stack stays around 600 MiB instead of ~1.5 GiB.
func monitoringSmallValuesYAML(gfPass, oidcBlock, retention string) string {
	return fmt.Sprintf(`grafana:
  adminPassword: %q
%s  resources:
    requests: {cpu: 50m, memory: 128Mi}
    limits: {memory: 256Mi}
  sidecar:
    datasources:
      enabled: true
      label: grafana_datasource
      labelValue: "1"
    dashboards:
      enabled: true
      label: grafana_dashboard
    resources:
      limits: {memory: 96Mi}
prometheus:
  prometheusSpec:
    retention: %s
    retentionSize: 1GB
    scrapeInterval: 60s
    resources:
      requests: {cpu: 100m, memory: 256Mi}
      limits: {memory: 600Mi}
prometheusOperator:
  resources:
    requests: {cpu: 20m, memory: 48Mi}
    limits: {memory: 128Mi}
kube-state-metrics:
  resources:
    requests: {cpu: 10m, memory: 32Mi}
    limits: {memory: 96Mi}
prometheus-node-exporter:
  resources:
    requests: {cpu: 10m, memory: 24Mi}
    limits: {memory: 64Mi}
alertmanager:
  enabled: false
kubeEtcd:
  enabled: false
kubeControllerManager:
  enabled: false
kubeScheduler:
  enabled: false
kubeProxy:
  enabled: false
`, gfPass, oidcBlock, retention)
}

// ──────────────────────────────────────────────────────────────────────────────
// gitea
// ──────────────────────────────────────────────────────────────────────────────

// giteaRegistration is the setting that keeps strangers from making an account
// in Gitea. With authentik, those who may log in there still get one; hiding
// the button alone leaves the page open.
func giteaRegistration(cfg core.Config) string {
	if envBool(cfg, "ADDON_AUTHENTIK", false) {
		return "ALLOW_ONLY_EXTERNAL_REGISTRATION"
	}
	return "DISABLE_REGISTRATION"
}

// closedByOurs reports whether the rules of the charts have to go: those of the
// databases let in every pod of the cluster, and rules add up.
func closedByOurs(cfg core.Config) bool { return envBool(cfg, "NETWORK_POLICIES_ENABLED", true) }

// GiteaUpgradeValues is what installations of earlier versions do not have.
func GiteaUpgradeValues(cfg core.Config) map[string]any {
	v := map[string]any{"gitea": map[string]any{"config": map[string]any{"service": map[string]any{giteaRegistration(cfg): true}}}}
	if closedByOurs(cfg) {
		off := map[string]any{"networkPolicy": map[string]any{"enabled": false}}
		v["postgresql"] = map[string]any{"primary": off}
		v["valkey"] = off
	}
	return v
}

func giteaValuesYAML(deps *Deps, cfg core.Config) string {
	domain := clusterDomain(cfg)
	giteaDomain := strings.TrimSpace(envString(cfg, "GITEA_DOMAIN"))
	if giteaDomain == "" && domain != "" {
		giteaDomain = "git." + domain
	}

	adminPass := strings.TrimSpace(envString(cfg, "GITEA_ADMIN_PASSWORD"))
	if adminPass == "" {
		adminPass = existingSecretValue(cfg, "gitea", "gitea-admin-secret", "password")
	}
	if adminPass == "" {
		adminPass = randPass(16)
		fmt.Println("  Generated a Gitea admin password – see proxkube secrets (Desktop: Zugänge); set GITEA_ADMIN_PASSWORD to choose your own.")
	}

	externalURL := "http://localhost:3000"
	if giteaDomain != "" {
		externalURL = "https://" + giteaDomain
	}

	storage := strings.TrimSpace(envString(cfg, "GITEA_STORAGE"))
	if storage == "" {
		storage = "10Gi"
	}
	valkeyStorage := strings.TrimSpace(envString(cfg, "GITEA_VALKEY_STORAGE"))
	if valkeyStorage == "" {
		valkeyStorage = "2Gi"
	}

	sc := storageClassForAddon(deps, cfg, "GITEA_STORAGE_CLASS")
	valkeyPass := randPass(24)

	emailDomain := giteaDomain
	if emailDomain == "" {
		emailDomain = "gitea.local"
	}
	sshDomain := giteaDomain
	if sshDomain == "" {
		sshDomain = "localhost"
	}

	var b strings.Builder
	fmt.Fprintf(&b, `gitea:
  admin:
    username: gitea_admin
    password: %q
    email: "admin@%s"
  config:
    server:
      DOMAIN: %s
      ROOT_URL: %s
      SSH_DOMAIN: %s
`, adminPass, emailDomain, giteaDomain, externalURL, sshDomain)

	// When Authentik is enabled, force OIDC-only UI login: hide the local
	// password form and the registration button. This does NOT break the
	// GitOps setup — gitea_admin authenticates via API basic auth (HTTP
	// header), which Gitea handles independently of the UI signin form.
	fmt.Fprintf(&b, "    service:\n      %s: true\n", giteaRegistration(cfg))
	if envBool(cfg, "ADDON_AUTHENTIK", false) {
		b.WriteString(`      ENABLE_PASSWORD_SIGNIN_FORM: false
      SHOW_REGISTRATION_BUTTON: false
      REQUIRE_SIGNIN_VIEW: true
`)
	}

	fmt.Fprintf(&b, "persistence:\n  enabled: true\n  size: %s\n", storage)
	if sc != "" {
		fmt.Fprintf(&b, "  storageClass: %s\n", sc)
	}

	// Gitea uses an RWO PVC — the default RollingUpdate strategy creates a new
	// pod that can't mount the volume while the old one still holds it
	// ("Multi-Attach error"). Recreate kills the old pod first, then starts the
	// new one. Acceptable for Gitea since it's a single-replica StatefulSet/Deployment.
	b.WriteString(`strategy:
  type: Recreate
  rollingUpdate: null
`)

	b.WriteString(`resources:
  requests:
    cpu: 200m
    memory: 512Mi
  limits:
    cpu: 2
    memory: 2Gi
`)

	fmt.Fprintf(&b, `valkey-cluster:
  enabled: false
valkey:
  enabled: true
  auth:
    password: %q
  master:
    persistence:
      enabled: true
      size: %s
`, valkeyPass, valkeyStorage)
	if sc != "" {
		fmt.Fprintf(&b, "      storageClass: %s\n", sc)
	}
	if closedByOurs(cfg) {
		b.WriteString("  networkPolicy:\n    enabled: false\n")
	}

	fmt.Fprintf(&b, `postgresql-ha:
  enabled: false
postgresql:
  enabled: true
`)
	if closedByOurs(cfg) || sc != "" {
		b.WriteString("  primary:\n")
	}
	if closedByOurs(cfg) {
		b.WriteString("    networkPolicy:\n      enabled: false\n")
	}
	if sc != "" {
		fmt.Fprintf(&b, "    persistence:\n      storageClass: %s\n", sc)
	}

	return b.String()
}

// ──────────────────────────────────────────────────────────────────────────────
// woodpecker
// ──────────────────────────────────────────────────────────────────────────────

func woodpeckerValuesYAML(deps *Deps, cfg core.Config) string {
	domain := clusterDomain(cfg)

	giteaDomain := strings.TrimSpace(envString(cfg, "GITEA_DOMAIN"))
	if giteaDomain == "" && domain != "" {
		giteaDomain = "git." + domain
	}
	wpDomain := strings.TrimSpace(envString(cfg, "WOODPECKER_DOMAIN"))
	if wpDomain == "" && domain != "" {
		wpDomain = "ci." + domain
	}

	giteaURL := "http://gitea-http.gitea.svc.cluster.local:3000"
	if giteaDomain != "" {
		giteaURL = "https://" + giteaDomain
	}
	wpHost := "http://localhost"
	if wpDomain != "" {
		wpHost = "https://" + wpDomain
	}

	agentSecret := randHex(32)

	agentReplicas := strings.TrimSpace(envString(cfg, "WOODPECKER_AGENT_REPLICAS"))
	if agentReplicas == "" {
		agentReplicas = "2"
	}
	storage := strings.TrimSpace(envString(cfg, "WOODPECKER_STORAGE"))
	if storage == "" {
		storage = "5Gi"
	}

	sc := storageClassForAddon(deps, cfg, "WOODPECKER_STORAGE_CLASS")

	// WOODPECKER_GITEA_CLIENT / WOODPECKER_GITEA_SECRET are intentionally NOT
	// in `server.env` — they are loaded via envFrom from the Secret
	// `woodpecker-gitea-oauth` which WoodpeckerPostInstall creates with the
	// real OAuth2 credentials. This keeps the helm values committable to a
	// GitOps repo (no secrets in Git) and prevents ArgoCD from reverting any
	// in-place env-var patches.
	var b strings.Builder
	fmt.Fprintf(&b, `server:
  env:
    WOODPECKER_GITEA: "true"
    WOODPECKER_GITEA_URL: %q
    WOODPECKER_HOST: %q
    WOODPECKER_AGENT_SECRET: %q
  extraSecretNamesForEnvFrom:
    - woodpecker-gitea-oauth
  persistentVolume:
    enabled: true
    size: %s
`, giteaURL, wpHost, agentSecret, storage)
	if sc != "" {
		fmt.Fprintf(&b, "    storageClass: %s\n", sc)
	}

	b.WriteString(`  resources:
    requests:
      cpu: 50m
      memory: 128Mi
    limits:
      cpu: 500m
      memory: 512Mi
`)

	fmt.Fprintf(&b, `agent:
  env:
    WOODPECKER_BACKEND: kubernetes
    WOODPECKER_AGENT_SECRET: %q
  replicaCount: %s
  resources:
    requests:
      cpu: 100m
      memory: 256Mi
    limits:
      cpu: 2
      memory: 1Gi
`, agentSecret, agentReplicas)

	return b.String()
}

// ── --set flag helpers for simple addons ──────────────────────────────────────

func certManagerSetArgs() []string {
	return []string{"--set", "crds.enabled=true"}
}

// longhornNodeDownPolicy releases the volumes of a node that is gone. With the
// default of Longhorn, "do-nothing", an app with data stays stuck until that
// node comes back.
const longhornNodeDownPolicy = "delete-both-statefulset-and-deployment-pod"

func longhornSetArgs(cfg core.Config) []string {
	replicas := strings.TrimSpace(envString(cfg, "LONGHORN_REPLICA_COUNT"))
	if replicas == "" {
		replicas = "1"
	}
	return []string{
		"--set", "defaultSettings.defaultReplicaCount=" + replicas,
		"--set", "persistence.defaultClassReplicaCount=" + replicas,
		"--set", "defaultSettings.storageOverProvisioningPercentage=500",
		"--set", "defaultSettings.storageMinimalAvailablePercentage=10",
		"--set", "defaultSettings.storageReservedPercentageForDefaultDisk=0",
		"--set", "csi.kubeletRootDir=/var/lib/kubelet",
		"--set", "defaultSettings.nodeDownPodDeletionPolicy=" + longhornNodeDownPolicy,
	}
}

func externalDNSSetArgs(cfg core.Config) []string {
	domain := clusterDomain(cfg)
	zone := strings.TrimSpace(envString(cfg, "CLOUDFLARE_ZONE"))
	if zone == "" {
		zone = domain
	}
	clusterName := cfg.ClusterName

	targets := cfg.PublicIPs()
	if len(targets) == 0 {
		targets = []string{core.IncrementIPv4(cfg.WorkerIPStart, 0)}
	}

	args := []string{
		"--set", "provider.name=cloudflare",
		"--set", "env[0].name=CF_API_TOKEN",
		"--set", "env[0].valueFrom.secretKeyRef.name=cloudflare-api-token",
		"--set", "env[0].valueFrom.secretKeyRef.key=cloudflare_api_token",
		// 0.22 renamed the annotations, without this it ignores the addresses of all
		// add-ons. As a variable, because older versions do not know the option.
		"--set", "env[1].name=EXTERNAL_DNS_ANNOTATION_PREFIX",
		"--set", "env[1].value=external-dns.alpha.kubernetes.io/",
		"--set", "domainFilters[0]=" + zone,
		"--set", "policy=sync",
		"--set", "txtOwnerId=" + clusterName,
		"--set", "txtPrefix=_edns.",
		"--set", "sources[0]=ingress",
		"--set", "sources[1]=service",
		"--set", "sources[2]=traefik-proxy",
	}
	for i, t := range targets {
		args = append(args, "--set", fmt.Sprintf("extraArgs[%d]=--default-targets=%s", i, t))
	}
	if envBool(cfg, "CLOUDFLARE_PROXIED", false) {
		args = append(args, "--set", "cloudflare.proxied=true")
	}
	return args
}

func harborSetArgs(deps *Deps, cfg core.Config) []string {
	adminPass := strings.TrimSpace(envString(cfg, "HARBOR_ADMIN_PASSWORD"))
	if adminPass == "" {
		// Reuse a previously-persisted password if it exists. Harbor stores the
		// admin password in its DB at first install and ignores subsequent
		// helm `harborAdminPassword` changes — so generating a new one here on
		// every upgrade would cause 401s in postinstall API calls.
		adminPass = harborAdminPasswordFromSecret(cfg)
	}
	if adminPass == "" {
		adminPass = randPass(16)
		fmt.Println("  Generated a Harbor admin password – see proxkube secrets (Desktop: Zugänge); set HARBOR_ADMIN_PASSWORD to choose your own.")
	}
	storage := strings.TrimSpace(envString(cfg, "HARBOR_STORAGE"))
	if storage == "" {
		storage = "10Gi"
	}
	domain := clusterDomain(cfg)
	harborDomain := strings.TrimSpace(envString(cfg, "HARBOR_DOMAIN"))
	if harborDomain == "" && domain != "" {
		harborDomain = "harbor." + domain
	}

	args := []string{
		"--set", "harborAdminPassword=" + adminPass,
		"--set", "persistence.persistentVolumeClaim.registry.size=" + storage,
		"--set", "notary.enabled=false",
		"--set", "core.resources.requests.cpu=100m",
		"--set", "core.resources.requests.memory=256Mi",
		"--set", "core.resources.limits.cpu=1",
		"--set", "core.resources.limits.memory=512Mi",
		"--set", "registry.registry.resources.requests.cpu=100m",
		"--set", "registry.registry.resources.requests.memory=256Mi",
		"--set", "registry.registry.resources.limits.cpu=1",
		"--set", "registry.registry.resources.limits.memory=512Mi",
		"--set", "jobservice.resources.requests.cpu=50m",
		"--set", "jobservice.resources.requests.memory=128Mi",
		"--set", "jobservice.resources.limits.cpu=500m",
		"--set", "jobservice.resources.limits.memory=256Mi",
		// Strategy=Recreate for the RWO-PVC-backed deployments is set in
		// harborValuesYAML — a YAML block is needed (not --set) because
		// rollingUpdate must be explicitly nulled for Helm to drop it.
	}
	if sc := storageClassForAddon(deps, cfg, "HARBOR_STORAGE_CLASS"); sc != "" {
		args = append(args, "--set", "persistence.persistentVolumeClaim.registry.storageClass="+sc)
	}
	if harborDomain != "" {
		args = append(args,
			"--set", "expose.type=ingress",
			"--set", "expose.ingress.hosts.core="+harborDomain,
			"--set", "expose.ingress.className=traefik",
			"--set", "externalURL=https://"+harborDomain,
			"--set", "expose.tls.enabled=false",
		)
	} else {
		// No domain: plain HTTP ClusterIP service. TLS must be off — with the
		// chart default (tls.enabled, certSource=auto) the install fails with
		// "expose.tls.auto.commonName is required". externalURL matches a
		// `kubectl port-forward svc/harbor 8080:80` (proxkube Desktop "Open").
		args = append(args,
			"--set", "expose.type=clusterIP",
			"--set", "expose.tls.enabled=false",
			"--set", "externalURL=http://localhost:8080",
		)
	}
	return args
}

func vaultSetArgs(deps *Deps, cfg core.Config) []string {
	replicas := strings.TrimSpace(envString(cfg, "VAULT_HA_REPLICAS"))
	if replicas == "" {
		replicas = "1"
	}
	storageSize := strings.TrimSpace(envString(cfg, "VAULT_STORAGE"))
	if storageSize == "" {
		storageSize = "5Gi"
	}
	haEnabled := "false"
	if replicas != "1" && replicas != "0" {
		haEnabled = "true"
	}
	sc := storageClassForAddon(deps, cfg, "VAULT_STORAGE_CLASS")
	if sc == "" {
		sc = "longhorn"
		if !isAddonInstalled(deps, cfg, "longhorn") {
			sc = ""
		}
	}
	args := []string{
		"--set", "server.replicas=" + replicas,
		"--set", "server.ha.enabled=" + haEnabled,
		"--set", "server.ha.raft.enabled=" + haEnabled,
		"--set", "server.dataStorage.size=" + storageSize,
		"--set", "injector.enabled=true",
		"--set", "ui.enabled=true",
		"--set", "server.affinity=",
	}
	if sc != "" {
		args = append(args, "--set", "server.dataStorage.storageClass="+sc)
	}
	return args
}

func authentikSetArgs(deps *Deps, cfg core.Config) []string {
	// Re-installs and upgrades must keep the secret key and the DB password: a new
	// key invalidates sessions/tokens, a new DB password locks authentik out of
	// its already initialised PostgreSQL. Order: .env → running cluster → new.
	keep := func(envKey, secretKey string, gen func() string) (string, bool) {
		if v := strings.TrimSpace(envString(cfg, envKey)); v != "" {
			return v, false
		}
		if v := existingSecretValue(cfg, "authentik", "authentik", secretKey); v != "" {
			return v, false
		}
		return gen(), true
	}
	secretKey, _ := keep("AUTHENTIK_SECRET_KEY", "AUTHENTIK_SECRET_KEY", func() string { return randHex(32) })
	adminPass, newPass := keep("AUTHENTIK_ADMIN_PASSWORD", "AUTHENTIK_BOOTSTRAP_PASSWORD", func() string { return randPass(16) })
	if newPass {
		fmt.Println("  Generated an Authentik admin password – see proxkube secrets (Desktop: Zugänge); set AUTHENTIK_ADMIN_PASSWORD to choose your own.")
	}
	dbPass, _ := keep("AUTHENTIK_DB_PASSWORD", "AUTHENTIK_POSTGRESQL__PASSWORD", func() string { return randHex(16) })
	// never the secret key: authentik would take its own outpost, which signs in
	// with that key, for the admin, and refuse it the list of protected apps
	bootstrapToken, _ := keep("AUTHENTIK_BOOTSTRAP_TOKEN", "AUTHENTIK_BOOTSTRAP_TOKEN", func() string { return randHex(32) })
	if bootstrapToken == secretKey {
		bootstrapToken = randHex(32)
	}

	domain := clusterDomain(cfg)

	args := []string{
		"--set", "authentik.secret_key=" + secretKey,
		"--set", "authentik.bootstrap_password=" + adminPass,
		"--set", "authentik.bootstrap_token=" + bootstrapToken,
		"--set", "authentik.postgresql.password=" + dbPass,
		"--set", "postgresql.enabled=true",
		"--set", "postgresql.auth.password=" + dbPass,
		"--set", "redis.enabled=true",
	}
	if sc := storageClassForAddon(deps, cfg, "AUTHENTIK_STORAGE_CLASS"); sc != "" {
		args = append(args,
			"--set", "postgresql.primary.persistence.storageClass="+sc,
			"--set", "redis.master.persistence.storageClass="+sc,
		)
	}
	if closedByOurs(cfg) {
		args = append(args, "--set", "postgresql.primary.networkPolicy.enabled=false")
	}
	// since 2026.8 authentik wants to know its own address, and does not start without it
	if domain == "" {
		return append(args, "--set-json", `global.env=[{"name":"AUTHENTIK_WEB__BASE_URL","value":"http://authentik-server.authentik.svc.cluster.local"}]`)
	}
	return append(args,
		"--set", "authentik.domain=auth."+domain,
		"--set-json", fmt.Sprintf(`global.env=[{"name":"AUTHENTIK_HOST_BROWSER","value":"https://auth.%[1]s"},{"name":"AUTHENTIK_WEB__BASE_URL","value":"https://auth.%[1]s"}]`, domain),
	)
}

// ── loki ──────────────────────────────────────────────────────────────────────

func lokiValuesYAML(deps *Deps, cfg core.Config) string {
	size := strings.TrimSpace(envString(cfg, "LOKI_STORAGE_SIZE"))
	if size == "" {
		size = "10Gi"
	}
	scLine := ""
	if sc := storageClassForAddon(deps, cfg, "LOKI_STORAGE_CLASS"); sc != "" {
		scLine = "\n    storageClass: " + sc
	}
	return fmt.Sprintf(`deploymentMode: SingleBinary

loki:
  auth_enabled: false
  commonConfig:
    replication_factor: 1
  storage:
    type: filesystem
  schemaConfig:
    configs:
      - from: "2024-01-01"
        store: tsdb
        object_store: filesystem
        schema: v13
        index:
          prefix: loki_index_
          period: 24h

singleBinary:
  replicas: 1
  persistence:
    enabled: true
    size: %s%s
  resources:
    requests:
      cpu: 100m
      memory: 256Mi
    limits:
      cpu: 1
      memory: 1Gi

read:
  replicas: 0
write:
  replicas: 0
backend:
  replicas: 0

gateway:
  enabled: false

chunksCache:
  enabled: false

resultsCache:
  enabled: false

monitoring:
  selfMonitoring:
    enabled: false
    grafanaAgent:
      installOperator: false
  lokiCanary:
    enabled: false
  dashboards:
    enabled: true

test:
  enabled: false
`, size, scLine)
}

// harborValuesYAML emits two GitOps-safe pieces:
//   - registry/jobservice updateStrategy = Recreate (RWO PVC needs serialised
//     pod swaps; rollingUpdate must be explicit-null because Helm's recursive
//     merge would otherwise keep the chart-default {maxSurge,maxUnavailable})
//   - external-dns annotations on the chart-rendered Ingress, so kubectl
//     annotate is no longer needed (ArgoCD would revert that on every sync)
//
// It also raises the internal database's exec-probe timeouts from the chart
// default of 1s. On slow disks /docker-healthcheck.sh overruns that, kubelet
// kills it, and its orphaned psql child is reaped by postgres (PID 1) with
// exit 141 — postgres treats that as a crashed backend and restarts every
// connection, so harbor-core gets "connection refused" and jobservice panics.
func harborValuesYAML(deps *Deps, cfg core.Config) string {
	var b strings.Builder
	b.WriteString(`registry:
  updateStrategy:
    type: Recreate
    rollingUpdate: null
jobservice:
  updateStrategy:
    type: Recreate
    rollingUpdate: null
database:
  internal:
    livenessProbe:
      timeoutSeconds: 10
    readinessProbe:
      timeoutSeconds: 10
`)

	domain := clusterDomain(cfg)
	harborDomain := strings.TrimSpace(envString(cfg, "HARBOR_DOMAIN"))
	if harborDomain == "" && domain != "" {
		harborDomain = "harbor." + domain
	}
	if envBool(cfg, "ADDON_EXTERNAL_DNS", false) && harborDomain != "" {
		fmt.Fprintf(&b, `expose:
  ingress:
    annotations:
      external-dns.alpha.kubernetes.io/hostname: "%s"
`, harborDomain)
		if target := addonPublicTarget(cfg); target != "" {
			fmt.Fprintf(&b, `      external-dns.alpha.kubernetes.io/target: "%s"
`, target)
		}
	}
	return b.String()
}

// headlampValuesYAML emits helm values that wire Headlamp's OIDC env vars
// from a non-chart-managed Secret (headlamp-oidc-credentials). The chart's
// config.oidc.externalSecret renders an envFrom block on the headlamp
// container — the Secret must therefore contain the four env-var-named
// keys OIDC_CLIENT_ID, OIDC_CLIENT_SECRET, OIDC_ISSUER_URL, OIDC_SCOPES
// (the chart uses K8s $(VAR) substitution inside other env vars like
// the OIDC redirect URL).
func headlampValuesYAML(cfg core.Config) string {
	if !envBool(cfg, "ADDON_AUTHENTIK", false) {
		return ""
	}
	if clusterDomain(cfg) == "" {
		return ""
	}
	return `config:
  oidc:
    externalSecret:
      enabled: true
      name: headlamp-oidc-credentials
`
}

// argocdKeep gives the admins their rights, but takes the delete button from the applications of proxkube:
// it would delete the app itself. What they are for is in Git, and
// proxkube gitops off lets go of them without harm.
const argocdKeep = `      g, k8s-admins, role:admin
      p, role:admin, applications, delete, proxkube-base/*, deny
      p, role:admin, applications, delete, proxkube-apps/*, deny
`

// argocdValuesYAML emits helm values for the argo/argo-cd chart that include:
//   - the public URL (so login redirects to https://argocd.<domain> work)
//   - server.insecure=true (TLS terminated at Traefik Ingress)
//   - the OIDC config block referencing two keys in a separate Secret
//     ($proxkube-argocd-oidc:clientID / clientSecret) so credentials are
//     never committed to the GitOps repo
//   - RBAC mapping k8s-admins → role:admin and the default role to readonly
//
// The Authentik app + the proxkube-argocd-oidc Secret are created by
// ArgocdConfigureOIDC in internal/gitops at post-install time. The chart
// itself stays driftless under ArgoCD because all stable config lives in
// values, and the credential Secret is not chart-managed.
func argocdValuesYAML(cfg core.Config) string {
	domain := clusterDomain(cfg)
	if domain == "" { // nothing to wire for a login
		return "configs:\n  rbac:\n    policy.csv: |\n" + argocdKeep
	}
	argocdFQDN := "argocd." + domain
	authentikInstalled := envBool(cfg, "ADDON_AUTHENTIK", false)

	var b strings.Builder
	b.WriteString(`configs:
  cm:
    url: "https://` + argocdFQDN + `"
`)
	if authentikInstalled {
		fmt.Fprintf(&b, `    oidc.config: |
      name: Authentik
      issuer: https://auth.%s/application/o/argocd/
      clientID: $proxkube-argocd-oidc:clientID
      clientSecret: $proxkube-argocd-oidc:clientSecret
      requestedScopes: ["openid","profile","email","groups"]
      requestedIDTokenClaims:
        groups:
          essential: true
`, domain)
	}
	b.WriteString(`  params:
    server.insecure: "true"
`)
	b.WriteString("  rbac:\n    policy.csv: |\n" + argocdKeep)
	if authentikInstalled {
		b.WriteString(`    policy.default: role:readonly
    scopes: "[groups, email]"
`)
	}
	return b.String()
}

// ── exported ValuesYAML / ExtraArgs wrappers (used by addon_registry shim) ───

// ArgocdValuesYAML is the exported ValuesYAML hook for argocd.
func ArgocdValuesYAML(cfg core.Config) string { return argocdValuesYAML(cfg) }

// HeadlampValuesYAML is the exported ValuesYAML hook for headlamp.
func HeadlampValuesYAML(cfg core.Config) string { return headlampValuesYAML(cfg) }

// HomepageValuesYAML is the exported ValuesYAML hook for homepage.
func HomepageValuesYAML(deps *Deps, cfg core.Config) string {
	return homepageValuesYAML(deps, cfg)
}

// homepageValuesYAML produces values for the jameswynn/homepage chart. The
// services.yaml is left empty here and patched by HomepagePostInstall once
// the rendered ConfigMap exists; this lets the dashboard pick up addons
// installed before AND after homepage itself. Adds the K8s widget +
// minimal settings + RBAC needed for in-cluster pod/node info.
func homepageValuesYAML(deps *Deps, cfg core.Config) string {
	domain := clusterDomain(cfg)
	if domain == "" {
		return ""
	}
	homeFQDN := "home." + domain
	language := "en"
	if deps.German != nil && deps.German() {
		language = "de"
	}
	// with one certificate for all apps, Traefik has it already
	issuer, tls := "", ""
	if !wildcardTLSInUse(cfg) {
		issuer = "      cert-manager.io/cluster-issuer: letsencrypt-prod\n"
		tls = "    tls:\n      - secretName: wildcard-tls\n        hosts:\n          - " + homeFQDN + "\n"
	}
	// Homepage rejects requests whose Host is not listed. Keep localhost:3000
	// so `kubectl port-forward svc/homepage 3000:3000` (proxkube Desktop's
	// "Open" button) works alongside the ingress host.
	allowedHosts := homeFQDN + ",localhost:3000,127.0.0.1:3000"

	// The chart accepts a multi-line `config.<file>` value per Homepage
	// config file. Empty services on first install — postinstall fills it.
	// Proxmox creds live in a Secret (created by HomepagePostInstall) so the
	// helm values committed to GitOps don't leak the token. The chart's
	// envFrom loads it as HOMEPAGE_VAR_PROXMOX_PASS which the Proxmox
	// service tile references via {{HOMEPAGE_VAR_PROXMOX_PASS}}.
	envFromBlock := ""
	if strings.TrimSpace(envString(cfg, "PROXMOX_API_TOKEN_SECRET")) != "" {
		envFromBlock = "envFrom:\n  - secretRef:\n      name: homepage-proxmox\n"
	}
	tlsRejectBlock := ""
	if envBool(cfg, "PROXMOX_API_INSECURE_TLS", true) {
		tlsRejectBlock = "  - name: NODE_TLS_REJECT_UNAUTHORIZED\n    value: \"0\"\n"
	}

	return fmt.Sprintf(`enableRbac: true
serviceAccount:
  create: true
%senv:
  - name: HOMEPAGE_ALLOWED_HOSTS
    value: "%s"
%sconfig:
  bookmarks:
%s  services: []
  widgets:
    - greeting:
        text_size: 4xl
        text: "proxkube · %s"
    - datetime:
        text_size: xl
        format:
          dateStyle: long
          timeStyle: short
          hourCycle: h23
    - kubernetes:
        cluster:
          show: true
          cpu: true
          memory: true
          showLabel: true
          label: "%s"
        nodes:
          show: true
          cpu: true
          memory: true
          showLabel: true
  kubernetes:
    mode: cluster
  docker: null
  settingsString: |
    title: "proxkube · %s"
    description: "Homelab Kubernetes cluster dashboard"
    language: %s
    headerStyle: clean
    fullWidth: false
    useEqualHeights: true
    hideVersion: true
    theme: dark
    color: slate
    iconStyle: theme
    target: _self
    quicklaunch:
      searchDescriptions: true
      hideInternetSearch: false
      showSearchSuggestions: true
      hideVisitURL: false
    layout:
%singress:
  main:
    enabled: true
    annotations:
      external-dns.alpha.kubernetes.io/hostname: "%s"
%s%s    ingressClassName: %s
    hosts:
      - host: %s
        paths:
          - path: /
            pathType: Prefix
%s`, envFromBlock, allowedHosts, tlsRejectBlock, homepageBookmarks(deps, cfg),
		cfg.ClusterName, cfg.ClusterName, cfg.ClusterName, language, homepageLayout(), homeFQDN,
		homepageTargetAnnotation(deps, cfg), issuer,
		deps.AddonIngressClass(cfg, "homepage"),
		homeFQDN, tls)
}

// homepageTargetAnnotation returns the external-dns target annotation line
// for Homepage's Ingress. Without this annotation, external-dns silently
// skips the Ingress because the chart-rendered Ingress has an empty
// status.loadBalancer (proxkube's other addons all use SimpleIngress which
// embeds the target annotation directly).
//
// Target depends on the addon's exposure mode: tailnet → Tailscale MagicDNS
// hostname of traefik-internal; public → Proxmox public IP.
func homepageTargetAnnotation(deps *Deps, cfg core.Config) string {
	if deps.ResolveAddonExposure(cfg, "homepage") == addonpkg.ExposureTailnet {
		if target := deps.FetchTraefikInternalHostname(cfg); target != "" {
			return fmt.Sprintf("      external-dns.alpha.kubernetes.io/target: \"%s\"\n      external-dns.alpha.kubernetes.io/cloudflare-proxied: \"false\"\n", target)
		}
		return ""
	}
	target := addonPublicTarget(cfg)
	if target == "" {
		return ""
	}
	return fmt.Sprintf("      external-dns.alpha.kubernetes.io/target: \"%s\"\n", target)
}

// HarborValuesYAML is the exported ValuesYAML hook for harbor.
func HarborValuesYAML(deps *Deps, cfg core.Config) string { return harborValuesYAML(deps, cfg) }

// MetricsServerValuesYAML is the exported ValuesYAML hook for metrics-server.
func MetricsServerValuesYAML(cfg core.Config) string { return metricsServerValuesYAML(cfg) }

// FalcoValuesYAML is the exported ValuesYAML hook for falco.
func FalcoValuesYAML(cfg core.Config) string { return falcoValuesYAML(cfg) }

// MonitoringValuesYAML is the exported ValuesYAML hook for monitoring.
func MonitoringValuesYAML(cfg core.Config) string { return monitoringValuesYAML(cfg) }

// CertManagerSetArgs is the exported ExtraArgs hook for cert-manager.
func CertManagerSetArgs() []string { return certManagerSetArgs() }

// LonghornSetArgs is the exported ExtraArgs hook for longhorn.
func LonghornSetArgs(cfg core.Config) []string { return longhornSetArgs(cfg) }

// ExternalDNSSetArgs is the exported ExtraArgs hook for external-dns.
func ExternalDNSSetArgs(cfg core.Config) []string { return externalDNSSetArgs(cfg) }

// TraefikValuesYAML is the exported ValuesYAML hook for traefik.
func TraefikValuesYAML(deps *Deps, cfg core.Config) string { return traefikValuesYAML(deps, cfg) }

// GiteaValuesYAML is the exported ValuesYAML hook for gitea.
func GiteaValuesYAML(deps *Deps, cfg core.Config) string { return giteaValuesYAML(deps, cfg) }

// WoodpeckerValuesYAML is the exported ValuesYAML hook for woodpecker.
func WoodpeckerValuesYAML(deps *Deps, cfg core.Config) string {
	return woodpeckerValuesYAML(deps, cfg)
}

// HarborSetArgs is the exported ExtraArgs hook for harbor.
func HarborSetArgs(deps *Deps, cfg core.Config) []string { return harborSetArgs(deps, cfg) }

// VaultSetArgs is the exported ExtraArgs hook for vault.
func VaultSetArgs(deps *Deps, cfg core.Config) []string { return vaultSetArgs(deps, cfg) }

// AuthentikSetArgs is the exported ExtraArgs hook for authentik.
func AuthentikSetArgs(deps *Deps, cfg core.Config) []string { return authentikSetArgs(deps, cfg) }

// LokiValuesYAML is the exported ValuesYAML hook for loki.
func LokiValuesYAML(deps *Deps, cfg core.Config) string { return lokiValuesYAML(deps, cfg) }

// FalcoResponseMode is exported for use in post-install hooks.
func FalcoResponseMode(cfg core.Config) string { return falcoResponseMode(cfg) }
