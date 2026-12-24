package main

// cluster_diagram_arch.go — "Architecture" view for the cluster diagram TUI.
// Mirrors the layered topology from architecture.html using lipgloss boxes
// and arrows. Shows WHAT-talks-to-WHAT (static topology) as opposed to the
// "State" view which shows live counts and node readiness.

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// renderArchitectureSections returns the ordered blocks that make up the
// architecture view. Each block is a standalone lipgloss-rendered string.
func renderArchitectureSections(cfg runtimeConfig, d clusterDiagramData, w int) []string {
	out := make([]string, 0, 9)
	out = append(out, archExternalTier(w))
	out = append(out, centerLabel("↓", w, clrAccent))
	out = append(out, archHetznerTier(cfg, d, w))
	out = append(out, centerLabel("↓", w, clrAccent))
	out = append(out, archK8sIngressTier(w))
	out = append(out, archOIDCConsumers(w))
	out = append(out, archGitOpsLoop(w))
	out = append(out, archObservabilityAppsRow(w))
	out = append(out, archInfraRow(w))
	return out
}

// ── external tier ───────────────────────────────────────────────────────────

func archExternalTier(w int) string {
	cards := []string{
		archCard("👤 User / kubectl", "HTTPS · kubelogin", clrAccent, 26),
		archCard("☁️ Cloudflare DNS", "A records · external-dns", clrBlue, 26),
		archCard("🔒 Let's Encrypt", "Wildcard · DNS-01", clrGreen, 26),
	}
	return archTierBox("EXTERNAL", cards, w)
}

// ── hetzner tier ────────────────────────────────────────────────────────────

func archHetznerTier(cfg runtimeConfig, d clusterDiagramData, w int) string {
	// iptables box (left)
	ipt := dgSectionHdr.Render("HOST IPTABLES PREROUTING") + "\n" +
		dgBlue.Render(":80   ") + dgMuted.Render("→ Traefik NodePort") + "\n" +
		dgBlue.Render(":443  ") + dgMuted.Render("→ Traefik NodePort") + "\n" +
		dgBlue.Render(":6443 ") + dgMuted.Render("→ HAProxy VIP")
	ipBox := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(clrAccent).
		Padding(0, 1).Render(ipt)

	// vmbr1 box (right) — HAProxy + CPs + Workers
	var cpCards, workerCards []string
	cpCards = append(cpCards, archVMCard("haproxy+kaliv", "VIP", "L4 LB → :6443", clrAmber))
	for _, n := range d.Nodes {
		if n.Role == "control-plane" {
			cpCards = append(cpCards, archVMCard(n.Name, n.IP, "etcd · apiserver", clrAccent))
		} else {
			workerCards = append(workerCards, archVMCard(n.Name, n.IP, "workloads", clrGreen))
		}
	}
	// Fallback when state is not loaded
	if len(cpCards) == 1 {
		cpCards = append(cpCards, archVMCard("cp-1", "?", "control plane", clrAccent))
	}
	if len(workerCards) == 0 {
		workerCards = append(workerCards, archVMCard("worker-1", "?", "workloads", clrGreen))
	}

	cpRow := joinCardsHorizontal(cpCards, 1)
	wkRow := joinCardsHorizontal(workerCards, 1)

	vmContent := dgSectionHdr.Render("vmbr1  ·  10.10.10.0/24  ·  NAT/MASQUERADE") + "\n" +
		cpRow + "\n\n" + wkRow
	vmBox := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(clrGreen).
		Padding(0, 1).Render(vmContent)

	// Side by side
	combined := lipgloss.JoinHorizontal(lipgloss.Top, ipBox, "  ", vmBox)
	return archTierWrap("HETZNER BARE-METAL · PROXMOX VE", combined, w)
}

// ── k8s ingress / auth tier ─────────────────────────────────────────────────

func archK8sIngressTier(w int) string {
	cards := []string{
		archCard("🚦 Traefik (public)", "cert-manager TLS · external-dns", clrAccent, 36),
		archCard("🔐 Traefik-internal", "Tailscale · per-addon routing", clrAccent, 36),
		archCard("🛡 ForwardAuth", "Longhorn · Hubble UI", clrBorder, 34),
		archCard("🛡 Authentik OIDC IdP", "8 apps · k8s-admins group", clrBorder, 36),
	}
	return archTierBox("KUBERNETES · INGRESS & IDENTITY", cards, w)
}

// ── OIDC consumers grid ─────────────────────────────────────────────────────

type oidcCard struct {
	svc     string
	mapping string
	method  string
}

func archOIDCConsumers(w int) string {
	items := []oidcCard{
		{"kubectl", "→ cluster-admin", "kubelogin · CRB"},
		{"Vault", "→ full access", "bound_claims"},
		{"Headlamp", "→ cluster-admin", "externalSecret"},
		{"Grafana", "→ GrafanaAdmin", "envFromSecret"},
		{"ArgoCD", "→ role:admin", "$secret refs"},
		{"Gitea", "→ admin + Owners", "OAuth2 source"},
		{"Woodpecker", "→ via Gitea", "OAuth2 chain"},
		{"Harbor", "→ admin", "/api/v2 PUT"},
	}
	cards := make([]string, 0, len(items))
	for _, it := range items {
		content := dgAccent.Render(it.svc) + "\n" +
			dgGreen.Render(it.mapping) + "\n" +
			dgDim.Render(it.method)
		card := lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(clrBorder).
			Padding(0, 1).Width(20).Render(content)
		cards = append(cards, card)
	}
	// Wrap into 4 columns
	rows := chunkCards(cards, 4, 1)
	content := dgSectionHdr.Render("OIDC CONSUMERS  ·  single sign-on with k8s-admins group mapping") + "\n" +
		strings.Join(rows, "\n")
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(clrBorder).
		Padding(0, 1).Width(w).Render(content)
}

// ── GitOps loop ─────────────────────────────────────────────────────────────

func archGitOpsLoop(w int) string {
	gitea := archCard("🐙 Gitea", "org: proxkube · addon-* repos", clrGreen, 28)
	argo := archCard("♻️ ArgoCD", "proxkube-* apps · 3min sync", clrGreen, 28)
	reno := archCard("🔧 Renovate", "cron · Gitea API · dep PRs", clrGreen, 28)

	arrow := dgGreen.Render("──pull→")
	arrow2 := dgGreen.Render("──PR──→")

	flow := lipgloss.JoinHorizontal(lipgloss.Center,
		gitea, "  "+arrow+"  ", argo, "  "+arrow2+"  ", reno)
	return archTierWrap("GITOPS LOOP", flow, w)
}

// ── observability + apps row ────────────────────────────────────────────────

func archObservabilityAppsRow(w int) string {
	obs := []string{
		archCard("📊 Prometheus", "metrics · 7d retention", clrBlue, 24),
		archCard("📈 Grafana", "dashboards · OIDC", clrBlue, 24),
		archCard("📝 Loki + Alloy", "log aggregation", clrBlue, 24),
		archCard("🔔 Alertmanager", "discord_configs", clrBlue, 24),
		archCard("⏱ Uptime Kuma", "status page", clrBlue, 24),
	}
	apps := []string{
		archCard("📦 Harbor", "registry · OIDC", clrAmber, 24),
		archCard("🔑 Vaultwarden", "password manager", clrAmber, 24),
		archCard("🖥 Headlamp", "K8s web UI · OIDC", clrAmber, 24),
	}

	obsBox := boxedGroup("OBSERVABILITY", obs, clrBlue, w/2-1)
	appsBox := boxedGroup("APPS & REGISTRY", apps, clrAmber, w/2-1)

	return lipgloss.JoinHorizontal(lipgloss.Top, obsBox, " ", appsBox)
}

// ── infra (secrets / policy / mesh) row ─────────────────────────────────────

func archInfraRow(w int) string {
	cards := []string{
		archCard("🔐 Vault", "KV-v2 · auto-unseal", clrAccent, 22),
		archCard("🔑 ExternalSecrets", "vault-eso-token", clrAccent, 22),
		archCard("📜 Kyverno", "policy engine", clrMuted, 22),
		archCard("🛡 Falco", "eBPF runtime", clrMuted, 22),
		archCard("💾 Velero", "etcd + PV backups", clrMuted, 22),
		archCard("🔗 Tailscale", "tag:k8s-operator", clrBorder, 22),
	}
	return archTierBox("SECRETS · POLICY · BACKUP · MESH", cards, w)
}

// ── helpers ─────────────────────────────────────────────────────────────────

// archCard renders a small rounded-border card with a title and one
// description line.
func archCard(title, desc string, borderColor lipgloss.Color, cardW int) string {
	content := dgAccent.Render(title) + "\n" + dgDim.Render(desc)
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(borderColor).
		Padding(0, 1).Width(cardW).Render(content)
}

// archVMCard renders a VM card (name + IP + role).
func archVMCard(name, ip, role string, borderColor lipgloss.Color) string {
	content := dgAccent.Render(strTrunc(name, 14)) + "\n" +
		dgBlue.Render(ip) + "\n" +
		dgDim.Render(strTrunc(role, 14))
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(borderColor).
		Padding(0, 1).Width(16).Render(content)
}

// archTierBox wraps a list of cards into a titled rounded frame.
func archTierBox(title string, cards []string, w int) string {
	row := joinCardsHorizontal(cards, 2)
	content := dgSectionHdr.Render(title) + "\n" + row
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(clrDim).
		Padding(0, 1).Width(w).Render(content)
}

// archTierWrap wraps an already-rendered block in a titled frame.
func archTierWrap(title, block string, w int) string {
	content := dgSectionHdr.Render(title) + "\n" + block
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(clrDim).
		Padding(0, 1).Width(w).Render(content)
}

// boxedGroup creates a labelled group of cards arranged in a vertical stack
// — used for observability / apps columns.
func boxedGroup(title string, cards []string, borderColor lipgloss.Color, w int) string {
	// Arrange as 2 columns inside the group.
	rows := chunkCards(cards, 2, 1)
	content := dgSectionHdr.Render(title) + "\n" + strings.Join(rows, "\n")
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(borderColor).
		Padding(0, 1).Width(w).Render(content)
}

// joinCardsHorizontal joins a slice of rendered cards into one row with a
// space gap between each.
func joinCardsHorizontal(cards []string, gap int) string {
	if len(cards) == 0 {
		return ""
	}
	sep := strings.Repeat(" ", gap)
	parts := make([]string, 0, 2*len(cards)-1)
	for i, c := range cards {
		if i > 0 {
			parts = append(parts, sep)
		}
		parts = append(parts, c)
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, parts...)
}

// chunkCards chunks cards into `perRow` columns and returns each row as a
// joined string.
func chunkCards(cards []string, perRow, gap int) []string {
	if perRow < 1 {
		perRow = 1
	}
	var rows []string
	for i := 0; i < len(cards); i += perRow {
		end := i + perRow
		if end > len(cards) {
			end = len(cards)
		}
		rows = append(rows, joinCardsHorizontal(cards[i:end], gap))
	}
	return rows
}

// centerLabel renders a single-line label centered within w columns.
func centerLabel(s string, w int, color lipgloss.Color) string {
	style := lipgloss.NewStyle().Foreground(color).Bold(true)
	return lipgloss.PlaceHorizontal(w, lipgloss.Center, style.Render(s))
}
