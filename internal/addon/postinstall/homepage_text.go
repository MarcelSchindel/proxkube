package postinstall

// homepage_text.go – the words on the start page, in the language of the user.

import (
	"strings"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

var homepageGerman = map[string]string{
	"Hypervisor": "Server", "Infrastructure": "Grundlage", "GitOps": "Code und Ausrollen", "Observability": "Überwachung", "Security": "Sicherheit", "Apps": "Programme",
	"Ingress controller dashboard":      "Verteilt die Zugriffe auf die Apps",
	"Distributed block storage":         "Speicher, verteilt auf die Server",
	"Self-hosted Git server":            "Eigener Git-Server",
	"GitOps continuous delivery":        "Rollt aus, was in Git steht",
	"CI/CD pipelines":                   "Baut und prüft automatisch",
	"Dashboards & metrics":              "Messwerte und Auswertungen",
	"Status page & uptime monitoring":   "Prüft, ob alles erreichbar ist",
	"Cilium network flow visualization": "Zeigt, wer mit wem spricht",
	"SSO / Identity provider":           "Eine Anmeldung für alle Apps",
	"Secrets management":                "Verwahrt Schlüssel und Passwörter",
	"Password manager":                  "Passwort-Manager",
	"Container registry":                "Ablage für Container-Images",
	"Kubernetes web UI":                 "Oberfläche für Kubernetes",
}

func homepageText(deps *Deps, s string) string {
	if de := homepageGerman[s]; de != "" && deps.German != nil && deps.German() {
		return de
	}
	return s
}

// homepageGroups are the groups in the order of the page, in both languages:
// somebody may use proxkube in another language than who installed it.
func homepageGroups() []string {
	groups := []string{"Hypervisor", "Infrastructure", "GitOps", "Observability", "Security", "Apps"}
	out := make([]string, 0, 2*len(groups))
	for _, g := range groups {
		out = append(out, g, homepageGerman[g])
	}
	return out
}

func homepageLayout() string {
	var b strings.Builder
	for _, g := range homepageGroups() {
		b.WriteString("      " + g + ":\n        style: row\n        columns: 3\n")
	}
	return b.String()
}

// homepageBookmarks are links to what this cluster uses.
func homepageBookmarks(deps *Deps, cfg core.Config) string {
	var b strings.Builder
	group := func(en, de string) {
		if deps.German != nil && deps.German() {
			en = de
		}
		b.WriteString("    - " + en + ":\n")
	}
	link := func(name, icon, url string) {
		b.WriteString("        - " + name + ":\n            - icon: " + icon + ".png\n              href: " + url + "\n")
	}
	group("Accounts", "Konten")
	link("proxkube", "github-light", "https://github.com/MarcelSchindel/proxkube")
	if len(cfg.HetznerHosts()) > 0 || strings.TrimSpace(envString(cfg, "HETZNER_PUBLIC_IP")) != "" {
		link("Hetzner Robot", "hetzner", "https://robot.hetzner.com")
	}
	if strings.TrimSpace(envString(cfg, "CLOUDFLARE_API_TOKEN")) != "" {
		link("Cloudflare", "cloudflare", "https://dash.cloudflare.com")
	}
	if envBool(cfg, "ADDON_TAILSCALE", false) {
		link("Tailscale", "tailscale-light", "https://login.tailscale.com/admin")
	}
	group("Help", "Hilfe")
	link("proxkube", "kubernetes", "https://proxkube.dev")
	link("Kubernetes", "kubernetes", "https://kubernetes.io/docs/")
	return b.String()
}
