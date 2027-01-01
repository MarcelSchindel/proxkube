// Package secrets collects and formats cluster secrets (passwords, tokens,
// access URLs) for all installed addons. It is shared between the CLI and
// TUI layers of proxkube.
package secrets

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/addon"
	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/install"
	"github.com/MarcelSchindel/proxkube/internal/kubectl"
	sshpkg "github.com/MarcelSchindel/proxkube/internal/ssh"
)

// ── injectable dependencies ───────────────────────────────────────────────────

// Secrets that only keep a login for display, no pod uses them.
const (
	TraefikLogin     = "traefik-admin-login"
	VaultwardenLogin = "vaultwarden-admin-login"
)

// Deps holds cmd-level helpers that cannot be imported directly into this
// package without creating an import cycle.
type Deps struct {
	// FetchAddonStatus returns the status of all known cluster addons.
	FetchAddonStatus func(cfg core.Config) ([]addon.Row, error)
	// Apps returns the installed apps that are no addons; may be nil.
	Apps func(cfg core.Config) []App
}

// ── exported types ────────────────────────────────────────────────────────────

// Section groups a set of secret rows under a single heading.
type Section struct {
	Title string
	Rows  []Row
	App   *App // set for apps that are no addons
}

// App is an installed app of the catalog or a container of the user.
type App struct {
	Name, Label    string
	User, Password string
	Login          string // how to log in, when there is no user and password
	Service        string // web service, empty without a web UI
	Port           int
}

// Row is a single key/value pair within a Section.
type Row struct {
	Key   string
	Value string
	IsCmd bool // rendered dimmer / monospace-style in TUI
}

// Built is the result returned by Build.
type Built struct {
	Sections  []Section
	Text      string
	SavedPath string
}

// ── builder ───────────────────────────────────────────────────────────────────

type builder struct {
	cfg         core.Config
	deps        Deps
	cp1         string
	domain      string
	installed   map[string]bool
	vaultActive bool
	vaultWrites map[string]map[string]string
	sections    []Section
	text        strings.Builder
	savedPath   string
}

func newBuilder(cfg core.Config, deps Deps) *builder {
	cp1 := core.IncrementIPv4(cfg.CPIPStart, 0)
	savedPath := filepath.Join(cfg.LogDir, fmt.Sprintf("%s-secrets.txt", cfg.ClusterName))
	domain := strings.TrimSpace(cfg.EnvString("CLOUDFLARE_DOMAIN"))
	if domain == "" {
		domain = strings.TrimSpace(cfg.EnvString("ADDON_TRAEFIK_ACME_DOMAIN"))
	}

	installed := map[string]bool{}
	if rows, err := deps.FetchAddonStatus(cfg); err == nil {
		for _, r := range rows {
			if r.Status == "installed" {
				installed[r.Name] = true
			}
		}
	}

	b := &builder{
		cfg:         cfg,
		deps:        deps,
		cp1:         cp1,
		domain:      domain,
		installed:   installed,
		vaultActive: installed["vault"],
		vaultWrites: map[string]map[string]string{},
		savedPath:   savedPath,
	}
	fmt.Fprintln(&b.text, "# ==============================================================")
	fmt.Fprintf(&b.text, "# Cluster: %s\n", cfg.ClusterName)
	fmt.Fprintf(&b.text, "# Created: %s\n", time.Now().Format(time.RFC1123))
	fmt.Fprintln(&b.text, "# CONFIDENTIAL -- do not share or commit!")
	fmt.Fprintln(&b.text, "# ==============================================================")
	fmt.Fprintln(&b.text)
	return b
}

// ── shared helpers ────────────────────────────────────────────────────────────

func (b *builder) kget(args ...string) string {
	out, _ := kubectl.Run(b.cfg, args...)
	return strings.TrimSpace(out)
}

func (b *builder) kb64(args ...string) string {
	raw := b.kget(args...)
	if raw == "" {
		return ""
	}
	decoded, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return raw
	}
	return strings.TrimSpace(string(decoded))
}

func (b *builder) mask(ref, plain string) string {
	if strings.TrimSpace(plain) == "" {
		return "<not available>"
	}
	if b.vaultActive {
		return fmt.Sprintf("<stored in Vault — vault kv get secret/proxkube/%s/%s>", b.cfg.ClusterName, ref)
	}
	return plain
}

func (b *builder) row(key, val string) Row    { return Row{Key: key, Value: val} }
func (b *builder) cmdRow(key, val string) Row { return Row{Key: key, Value: val, IsCmd: true} }

func (b *builder) add(title string, rows []Row) {
	if len(rows) == 0 {
		return
	}
	b.sections = append(b.sections, Section{Title: title, Rows: rows})
	fmt.Fprintf(&b.text, "## %s\n", title)
	for _, r := range rows {
		switch {
		case r.Key == "" && r.Value == "":
			fmt.Fprintln(&b.text)
		case r.Key == "":
			fmt.Fprintf(&b.text, "  %s\n", r.Value)
		default:
			fmt.Fprintf(&b.text, "  %s: %s\n", r.Key, r.Value)
		}
	}
	fmt.Fprintln(&b.text)
}

func (b *builder) storeVault(path string, fields map[string]string) {
	b.vaultWrites[path] = fields
}

// ── per-addon section builders ────────────────────────────────────────────────

func (b *builder) addHetznerSSH() {
	if !strings.EqualFold(strings.TrimSpace(b.cfg.EnvString("DEPLOY_TARGET")), "hetzner") {
		return
	}
	pub := firstNonEmpty(strings.TrimSpace(b.cfg.EnvString("HETZNER_PUBLIC_IP")), b.cfg.ProxmoxHost)
	basePort := core.IntDefault(strings.TrimSpace(b.cfg.EnvString("HETZNER_SSH_PORT_BASE")), 2200)
	rows := make([]Row, 0, b.cfg.CPCount+b.cfg.WorkerCount+1)
	for i := 0; i < b.cfg.CPCount; i++ {
		rows = append(rows, b.row(fmt.Sprintf("CP-%d", i+1), fmt.Sprintf("ssh -p %d %s@%s", basePort+i+1, b.cfg.TemplateUser, pub)))
	}
	for i := 0; i < b.cfg.WorkerCount; i++ {
		rows = append(rows, b.row(fmt.Sprintf("Worker-%d", i+1), fmt.Sprintf("ssh -p %d %s@%s", basePort+10+i, b.cfg.TemplateUser, pub)))
	}
	rows = append(rows, b.row("K8s API", fmt.Sprintf("https://%s:6443", pub)))
	b.add("SSH Access (Hetzner)", rows)
}

func (b *builder) addKubectl() {
	b.add("kubectl", []Row{
		b.cmdRow("KUBECONFIG", core.KubeconfigCommand(runtime.GOOS, core.ExpandHome(b.cfg.KubeconfigPath))),
		b.cmdRow("Context", fmt.Sprintf("kubectl config use-context %s", b.cfg.ClusterName)),
	})
}

func (b *builder) addTailscale() {
	if !b.installed["tailscale"] {
		return
	}
	tsIP := remoteValue(b.cfg, b.cp1, "command -v tailscale >/dev/null 2>&1 && tailscale ip -4 2>/dev/null | head -1 || true")
	if tsIP == "" {
		return
	}
	b.add("kubectl via Tailscale", []Row{
		b.row("Tailscale IP", tsIP),
		b.cmdRow("kubectl", fmt.Sprintf("kubectl --server=https://%s:6443 get nodes", tsIP)),
		b.cmdRow("Set cluster", fmt.Sprintf("kubectl config set-cluster %s --server=https://%s:6443", b.cfg.ClusterName, tsIP)),
	})
}

func (b *builder) addAuthentik() {
	if !b.installed["authentik"] {
		return
	}
	pw := firstNonEmpty(
		strings.TrimSpace(b.cfg.EnvString("_AUTHENTIK_ADMIN_PASSWORD_OUT")),
		strings.TrimSpace(b.cfg.EnvString("AUTHENTIK_BOOTSTRAP_PASSWORD")),
		b.kb64("get", "secret", "authentik", "-n", "authentik", "-o", "jsonpath={.data.AUTHENTIK_BOOTSTRAP_PASSWORD}"),
		b.kb64("get", "secret", "authentik-bootstrap-credentials", "-n", "authentik", "-o", "jsonpath={.data.password}"),
	)
	if pw != "" {
		b.storeVault("authentik", map[string]string{"username": "akadmin", "password": pw})
	}
	var rows []Row
	if b.domain != "" {
		rows = append(rows, b.row("URL", "https://auth."+b.domain), b.row("Admin", "https://auth."+b.domain+"/if/admin/"))
	}
	rows = append(rows, b.row("User", "akadmin"), b.row("Password", b.mask("authentik", pw)))
	b.add("Authentik (SSO)", rows)
}

func (b *builder) addTraefik() {
	if !b.installed["traefik"] {
		return
	}
	pw := strings.TrimSpace(b.cfg.EnvString("_ADMIN_UI_PASSWORD_OUT"))
	if pw == "" {
		pw = b.kb64("get", "secret", TraefikLogin, "-n", "traefik", "-o", "jsonpath={.data.password}")
	}
	if pw == "" { // installed before 1.6.47
		pw = b.kb64("get", "secret", "traefik-basic-auth", "-n", "traefik", "-o", "jsonpath={.data.password}")
	}
	if pw != "" {
		b.storeVault("traefik-basicauth", map[string]string{"username": "admin", "password": pw})
	}
	var rows []Row
	if b.domain != "" {
		rows = append(rows, b.row("Traefik", "https://traefik."+b.domain+"/dashboard/"))
		if b.installed["longhorn"] {
			rows = append(rows, b.row("Longhorn", "https://longhorn."+b.domain+"/"))
		}
	}
	rows = append(rows, b.row("User", "admin"), b.row("Password", b.mask("traefik-basicauth", pw)))
	b.add("Admin UI (Traefik + Longhorn)", rows)
}

func (b *builder) addHeadlamp() {
	if !b.installed["headlamp"] {
		return
	}
	token := b.kget("create", "token", "headlamp", "-n", "headlamp", "--duration=8760h")
	if token != "" {
		b.storeVault("headlamp", map[string]string{"token": token})
	}
	var rows []Row
	if b.domain != "" {
		rows = append(rows, b.row("URL", "https://headlamp."+b.domain))
	}
	rows = append(rows, b.row("Token", b.mask("headlamp", token)))
	b.add("Headlamp (Kubernetes Web-UI)", rows)
}

func (b *builder) addArgoCD() {
	if !b.installed["argocd"] {
		return
	}
	pw := b.kb64("get", "secret", "argocd-initial-admin-secret", "-n", "argocd", "-o", "jsonpath={.data.password}")
	if pw != "" {
		b.storeVault("argocd", map[string]string{"username": "admin", "password": pw})
	}
	var rows []Row
	if b.domain != "" {
		rows = append(rows, b.row("URL", "https://argocd."+b.domain))
	}
	rows = append(rows, b.row("User", "admin"), b.row("Password", b.mask("argocd", pw)))
	b.add("ArgoCD", rows)
}

func (b *builder) addVaultwarden() {
	if !b.installed["vaultwarden"] {
		return
	}
	token := b.kb64("get", "secret", VaultwardenLogin, "-n", "vaultwarden", "-o", "jsonpath={.data.admin_token}")
	if token == "" { // installed before 1.6.47, or the user set a hash
		token = b.kb64("get", "secret", "vaultwarden-secret", "-n", "vaultwarden", "-o", "jsonpath={.data.ADMIN_TOKEN}")
	}
	if token != "" {
		b.storeVault("vaultwarden", map[string]string{"admin_token": token})
	}
	var rows []Row
	if b.domain != "" {
		rows = append(rows, b.row("URL", "https://vaultwarden."+b.domain), b.row("Admin-Panel", "https://vaultwarden."+b.domain+"/admin"))
	}
	rows = append(rows, b.row("Admin-Token", b.mask("vaultwarden", token)))
	b.add("Vaultwarden", rows)
}

func (b *builder) addGrafana() {
	if !b.installed["monitoring"] {
		return
	}
	pw := b.kb64("get", "secret", "kube-prometheus-stack-grafana", "-n", "monitoring", "-o", "jsonpath={.data.admin-password}")
	if pw == "" { // with GitOps it has its own Secret
		pw = b.kb64("get", "secret", "grafana-admin", "-n", "monitoring", "-o", "jsonpath={.data.admin-password}")
	}
	if pw != "" {
		b.storeVault("grafana", map[string]string{"username": "admin", "password": pw})
	}
	var rows []Row
	if b.domain != "" {
		rows = append(rows, b.row("URL", "https://grafana."+b.domain))
	}
	rows = append(rows, b.row("User", "admin"), b.row("Password", b.mask("grafana", pw)))
	b.add("Grafana", rows)
}

func (b *builder) addLonghorn() {
	if !b.installed["longhorn"] {
		return
	}
	var rows []Row
	if b.domain != "" {
		rows = append(rows, b.row("URL", "https://longhorn."+b.domain))
	}
	authRow := b.row("Auth", "Traefik Basic Auth (admin)")
	if b.installed["authentik"] {
		authRow = b.row("Auth", "Authentik ForwardAuth (akadmin)")
	}
	rows = append(rows, authRow)
	b.add("Longhorn", rows)
}

func (b *builder) addGitea() {
	if !b.installed["gitea"] {
		return
	}
	giteaDomain := strings.TrimSpace(b.cfg.EnvString("GITEA_DOMAIN"))
	if giteaDomain == "" && b.domain != "" {
		giteaDomain = "git." + b.domain
	}
	pw := firstNonEmpty(
		strings.TrimSpace(b.cfg.EnvString("GITEA_ADMIN_PASSWORD_OUT")),
		strings.TrimSpace(b.cfg.EnvString("GITEA_ADMIN_PASSWORD")),
		b.kb64("get", "secret", "gitea-admin-secret", "-n", "gitea", "-o", "jsonpath={.data.password}"),
	)
	if pw != "" {
		b.storeVault("gitea", map[string]string{"username": "gitea_admin", "password": pw})
	}
	var rows []Row
	if giteaDomain != "" {
		rows = append(rows, b.row("URL", "https://"+giteaDomain))
	}
	rows = append(rows, b.row("User", "gitea_admin"), b.row("Password", b.mask("gitea", pw)))
	if giteaDomain != "" {
		rows = append(rows, b.row("SSH", "git@"+giteaDomain))
	}
	b.add("Gitea", rows)
}

func (b *builder) addWoodpecker() {
	if !b.installed["woodpecker"] {
		return
	}
	wpDomain := strings.TrimSpace(b.cfg.EnvString("WOODPECKER_DOMAIN"))
	if wpDomain == "" && b.domain != "" {
		wpDomain = "ci." + b.domain
	}
	var rows []Row
	if wpDomain != "" {
		rows = append(rows, b.row("URL", "https://"+wpDomain))
	}
	rows = append(rows, b.row("Login", "via Gitea OAuth2 (gitea_admin)"))
	b.add("Woodpecker CI", rows)
}

func (b *builder) addHarbor() {
	if !b.installed["harbor"] {
		return
	}
	harborDomain := strings.TrimSpace(b.cfg.EnvString("HARBOR_DOMAIN"))
	if harborDomain == "" && b.domain != "" {
		harborDomain = "harbor." + b.domain
	}
	pw := firstNonEmpty(
		strings.TrimSpace(b.cfg.EnvString("_HARBOR_ADMIN_PASSWORD_OUT")),
		strings.TrimSpace(b.cfg.EnvString("HARBOR_ADMIN_PASSWORD")),
		b.kb64("get", "secret", "harbor-core", "-n", "harbor", "-o", "jsonpath={.data.HARBOR_ADMIN_PASSWORD}"),
	)
	if pw != "" {
		b.storeVault("harbor", map[string]string{"username": "admin", "password": pw})
	}
	var rows []Row
	if harborDomain != "" {
		rows = append(rows, b.row("URL", "https://"+harborDomain))
	}
	rows = append(rows, b.row("User", "admin"), b.row("Password", b.mask("harbor", pw)))
	if harborDomain != "" {
		rows = append(rows, b.cmdRow("Docker", "docker login "+harborDomain+" -u admin"))
	}
	b.add("Harbor (Container Registry)", rows)
}

func (b *builder) addVault() {
	if !b.installed["vault"] {
		return
	}
	initJSON := b.kb64("get", "secret", "vault-init-keys", "-n", "vault", "-o", "jsonpath={.data.init\\.json}")
	rootToken := jsonStringField(initJSON, "root_token")
	if rootToken != "" {
		b.storeVault("vault", map[string]string{"root_token": rootToken})
	}
	var rows []Row
	if b.domain != "" {
		rows = append(rows, b.row("URL", "https://vault."+b.domain))
	}
	rows = append(rows, b.row("Root token", b.mask("vault-root-token", rootToken)))
	rows = append(rows, b.row("Secrets path", fmt.Sprintf("secret/proxkube/%s/", b.cfg.ClusterName)))
	b.add("Vault", rows)
}

func (b *builder) addHubbleUI() {
	if !b.installed["hubble-ui"] {
		return
	}
	var rows []Row
	if b.domain != "" {
		rows = append(rows, b.row("URL", "https://hubble."+b.domain))
	}
	authRow := b.row("Auth", "Traefik Basic Auth (admin)")
	if b.installed["authentik"] {
		authRow = b.row("Auth", "Authentik ForwardAuth (akadmin)")
	}
	rows = append(rows, authRow)
	b.add("Hubble UI", rows)
}

func (b *builder) addMobile() {
	if !b.installed["mobile"] {
		return
	}
	code := b.kb64("get", "secret", "mobile-access", "-n", "proxkube-mobile", "-o", "jsonpath={.data.ACCESS_CODE}")
	if code != "" {
		b.storeVault("mobile", map[string]string{"access_code": code})
	}
	url := b.kget("get", "ingress", "proxkube-mobile-tailnet", "-n", "proxkube-mobile", "--ignore-not-found", "-o", "jsonpath={.status.loadBalancer.ingress[0].hostname}")
	if url == "" {
		url = b.kget("get", "ingress", "proxkube-mobile", "-n", "proxkube-mobile", "--ignore-not-found", "-o", "jsonpath={.spec.rules[0].host}")
	}
	var rows []Row
	if url != "" {
		rows = append(rows, b.row("URL", "https://"+url))
	}
	rows = append(rows, b.row("Access code", b.mask("mobile", code)))
	b.add("proxkube Mobile (iPhone)", rows)
}

func (b *builder) addUptimeKuma() {
	if !b.installed["uptime-kuma"] {
		return
	}
	pw := firstNonEmpty(
		strings.TrimSpace(b.cfg.EnvString("UPTIME_KUMA_ADMIN_PASS")),
		b.kb64("get", "secret", "uptime-kuma-credentials", "-n", "uptime-kuma", "-o", "jsonpath={.data.password}"),
	)
	if pw != "" {
		b.storeVault("uptime-kuma", map[string]string{"username": "admin", "password": pw})
	}
	var rows []Row
	if b.domain != "" {
		rows = append(rows, b.row("URL", "https://uptime."+b.domain))
	}
	rows = append(rows, b.row("User", "admin"), b.row("Password", b.mask("uptime-kuma", pw)))
	b.add("Uptime Kuma", rows)
}

func (b *builder) persist() (Built, error) {
	if err := os.MkdirAll(b.cfg.LogDir, 0o700); err != nil {
		return Built{}, err
	}
	txt := b.text.String()
	if err := os.WriteFile(b.savedPath, []byte(txt), 0o600); err != nil {
		return Built{}, err
	}
	if b.vaultActive {
		if err := syncToVault(b.cfg, b.cp1, b.vaultWrites); err != nil {
			fmt.Printf("Warning: Vault sync failed: %v\n", err)
		}
	}
	return Built{Sections: b.sections, Text: txt, SavedPath: b.savedPath}, nil
}

// addApps lists the apps of the catalog and the user's own containers.
func (b *builder) addApps() {
	if b.deps.Apps == nil {
		return
	}
	for _, a := range b.deps.Apps(b.cfg) {
		var rows []Row
		if b.domain != "" && a.Service != "" {
			rows = append(rows, b.row("URL", "https://"+a.Name+"."+b.domain))
		}
		switch {
		case a.Password != "":
			b.storeVault(a.Name, map[string]string{"user": a.User, "password": a.Password})
			rows = append(rows, b.row("User", a.User), b.row("Password", b.mask(a.Name, a.Password)))
		case a.Login != "":
			rows = append(rows, b.row("Login", a.Login))
		}
		if len(rows) == 0 && a.Service != "" {
			rows = append(rows, b.row("Login", "The app manages its accounts itself."))
		}
		before := len(b.sections)
		b.add(a.Label, rows)
		if len(b.sections) > before {
			b.sections[before].App = &a
		}
	}
}

// ── orchestrator ──────────────────────────────────────────────────────────────

func (b *builder) collect() {
	b.addHetznerSSH()
	b.addKubectl()
	b.addTailscale()
	b.addAuthentik()
	b.addTraefik()
	b.addHeadlamp()
	b.addArgoCD()
	b.addVaultwarden()
	b.addGrafana()
	b.addLonghorn()
	b.addGitea()
	b.addWoodpecker()
	b.addHarbor()
	b.addVault()
	b.addHubbleUI()
	b.addUptimeKuma()
	b.addMobile()
	b.addApps()
}

// Build collects secrets for all installed addons and persists them to disk.
func Build(cfg core.Config, deps Deps) (Built, error) {
	b := newBuilder(cfg, deps)
	b.collect()
	return b.persist()
}

// BuildPlain collects the same sections as Build but with plaintext values
// (no Vault masking), without writing the local file or syncing to Vault.
// Used by `proxkube secrets --json` for proxkube Desktop.
func BuildPlain(cfg core.Config, deps Deps) []Section {
	b := newBuilder(cfg, deps)
	b.vaultActive = false
	b.collect()
	return b.sections
}

// Run executes the CLI secrets command, printing results to stdout.
func Run(cfg core.Config, deps Deps) error {
	result, err := Build(cfg, deps)
	if err != nil {
		return err
	}
	vaultActive := false
	if rows, e := deps.FetchAddonStatus(cfg); e == nil {
		for _, r := range rows {
			if r.Name == "vault" && r.Status == "installed" {
				vaultActive = true
			}
		}
	}
	if vaultActive {
		domain := strings.TrimSpace(cfg.EnvString("CLOUDFLARE_DOMAIN"))
		fmt.Println("Secrets are managed by Vault; plaintext is masked in local output.")
		if domain != "" {
			fmt.Printf("Vault UI: https://vault.%s -> secret/proxkube/%s/\n", domain, cfg.ClusterName)
		}
		fmt.Printf("Local backup (masked): %s\n", result.SavedPath)
		return nil
	}
	fmt.Println(result.Text)
	fmt.Printf("Secrets saved: %s\n", result.SavedPath)
	return nil
}

// ── helpers ───────────────────────────────────────────────────────────────────

// RemoteValue runs cmd on the remote host via SSH and returns trimmed stdout,
// or the empty string if the command fails.
func RemoteValue(cfg core.Config, cp1IP, cmd string) string {
	out, err := sshpkg.VM(cfg, cp1IP, cmd)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func remoteValue(cfg core.Config, cp1IP, cmd string) string { return RemoteValue(cfg, cp1IP, cmd) }

// FirstNonEmpty returns the first non-blank string from values.
func FirstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func firstNonEmpty(values ...string) string { return FirstNonEmpty(values...) }

func jsonStringField(jsonStr, key string) string {
	needle := `"` + key + `": "`
	idx := strings.Index(jsonStr, needle)
	if idx < 0 {
		needle = `"` + key + `":"`
		idx = strings.Index(jsonStr, needle)
	}
	if idx < 0 {
		return ""
	}
	rest := jsonStr[idx+len(needle):]
	end := strings.IndexByte(rest, '"')
	if end < 0 {
		return ""
	}
	return rest[:end]
}

func syncToVault(cfg core.Config, cp1IP string, data map[string]map[string]string) error {
	if len(data) == 0 {
		return nil
	}
	token := remoteValue(cfg, cp1IP, "kubectl get secret vault-init-keys -n vault -o jsonpath='{.data.init\\.json}' 2>/dev/null | base64 -d | python3 -c \"import sys,json; d=json.load(sys.stdin); print(d.get('root_token',''))\" 2>/dev/null")
	if token == "" {
		return fmt.Errorf("vault root token not found")
	}
	base := fmt.Sprintf("secret/proxkube/%s", cfg.ClusterName)
	wrote := 0
	for path, fields := range data {
		args := make([]string, 0, len(fields))
		for k, v := range fields {
			if strings.TrimSpace(v) == "" {
				continue
			}
			args = append(args, install.ShellEscape(fmt.Sprintf("%s=%s", k, v)))
		}
		if len(args) == 0 {
			continue
		}
		sshCmd := fmt.Sprintf(
			"kubectl exec -n vault vault-0 -- env %s vault kv put %s %s >/dev/null 2>&1",
			install.ShellEscape("VAULT_TOKEN="+token),
			install.ShellEscape(base+"/"+path),
			strings.Join(args, " "),
		)
		if _, err := sshpkg.VM(cfg, cp1IP, sshCmd); err != nil {
			return fmt.Errorf("write %s: %w", path, err)
		}
		wrote++
	}
	if wrote > 0 {
		fmt.Printf("Vault sync complete: wrote %d entries to %s/\n", wrote, base)
	}
	return nil
}
