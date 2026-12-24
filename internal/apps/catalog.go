// Package apps is the homelab app catalog of proxkube: Jellyfin, Immich,
// Paperless-ngx, … installed as plain Deployments with persistent volumes,
// a generated login and an optional Ingress. Custom containers (an image or a
// docker-compose.yml) use the same model, so every app is rendered the same way.
package apps

import "sort"

// LabelApp marks every object of an app; its value is the app name. The
// namespace carries it too, which is how installed apps are found.
const LabelApp = "proxkube.io/app"

// AnnotationCustom is set on the namespace of a custom (non-catalog) app and
// holds the app as JSON so it can be listed and removed later.
const AnnotationCustom = "proxkube.io/app-spec"

// Volume is a persistent volume claim mounted into a component.
type Volume struct {
	Name string `json:"name"` // claim name suffix, unique within the app
	Path string `json:"path"`
	Size string `json:"size"`
}

// Env is one environment variable. Secret names a key of the app secret
// (the value is then generated or taken from the existing secret).
type Env struct {
	Name   string `json:"name"`
	Value  string `json:"value,omitempty"`
	Secret string `json:"secret,omitempty"`
}

// Port is a container port that becomes a port of the component Service.
type Port struct {
	Port     int    `json:"port"`
	Protocol string `json:"protocol,omitempty"` // TCP (default) or UDP
	HostPort int    `json:"hostPort,omitempty"` // published on the node IP (DNS for AdGuard Home)
	Name     string `json:"name,omitempty"`
}

// Component is one Deployment (+ Service when it has ports).
type Component struct {
	Name    string   `json:"name"`
	Image   string   `json:"image"`
	Command []string `json:"command,omitempty"`
	Args    []string `json:"args,omitempty"`
	Ports   []Port   `json:"ports,omitempty"`
	Env     []Env    `json:"env,omitempty"`
	Volumes []Volume `json:"volumes,omitempty"`
	MemMiB  int64    `json:"memMiB,omitempty"` // memory limit; 0 = none
}

// App is a catalog entry or a custom app.
type App struct {
	Name        string      `json:"name"`
	Label       string      `json:"label"`
	Description string      `json:"description"`
	Category    string      `json:"category"`
	MemMiB      int64       `json:"memMiB"` // typical memory of all components together
	Components  []Component `json:"components"`
	// Web is the component and port the browser opens (Ingress, port-forward, monitor).
	Web     string `json:"web,omitempty"`
	WebPort int    `json:"webPort,omitempty"`
	// Secrets are generated once (random) and kept on reinstall.
	Secrets []string `json:"secrets,omitempty"`
	// Login explains how to sign in; {KEY} is replaced by the secret value.
	Login string `json:"login,omitempty"`
	// Note is shown before the install (limitations, first steps).
	Note string `json:"note,omitempty"`
	// DomainEnv is set to https://<fqdn> on the web component when a domain is configured.
	DomainEnv string `json:"domainEnv,omitempty"`
	// Addon is set for catalog entries that are proxkube addons (installed via `addon install`).
	Addon  bool `json:"addon,omitempty"`
	Custom bool `json:"custom,omitempty"`
}

// Bundle is a ready-made set of addons and apps, installed in order.
type Bundle struct {
	Name        string   `json:"name"`
	Label       string   `json:"label"`
	Description string   `json:"description"`
	Items       []string `json:"items"`
}

// Catalog returns all catalog apps, sorted by category and name.
func Catalog() []App {
	out := []App{jellyfin(), immich(), paperless(), nextcloud(), adguard(), mealie(),
		{Name: "vaultwarden", Label: "Vaultwarden", Category: "Sicherheit", MemMiB: 100, Addon: true,
			Description: "Passwort-Manager (Bitwarden-kompatibel) – als proxkube-Add-on installiert.",
			Login:       "Konto in der Weboberfläche anlegen; Admin-Seite /admin mit dem Token aus „proxkube secrets“."},
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Category != out[j].Category {
			return out[i].Category < out[j].Category
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// Find returns the catalog app with that name.
func Find(name string) (App, bool) {
	for _, a := range Catalog() {
		if a.Name == name {
			return a, true
		}
	}
	return App{}, false
}

// Bundles returns the ready-made sets. Items name addons or catalog apps.
func Bundles() []Bundle {
	return []Bundle{
		{Name: "homelab-basis", Label: "Homelab-Basis", Items: []string{"homepage", "uptime-kuma", "vaultwarden"},
			Description: "Startseite mit allen Diensten, Überwachung mit Benachrichtigung und ein Passwort-Manager."},
		{Name: "medien", Label: "Medien", Items: []string{"jellyfin", "immich"},
			Description: "Filme, Serien und Musik streamen (Jellyfin) und Fotos vom Handy sichern (Immich)."},
		{Name: "haushalt", Label: "Haushalt", Items: []string{"paperless-ngx", "mealie", "nextcloud"},
			Description: "Dokumente scannen und durchsuchen, Rezepte sammeln, Dateien und Kalender teilen."},
		{Name: "netzwerk", Label: "Netzwerk", Items: []string{"adguard-home", "uptime-kuma"},
			Description: "Werbung und Tracker im ganzen Heimnetz blocken und alles überwachen."},
		{Name: "entwickler", Label: "Entwickler", Items: []string{"gitea", "woodpecker", "harbor"},
			Description: "Git-Server, CI-Pipelines und eine eigene Container-Registry."},
	}
}

func jellyfin() App {
	return App{
		Name: "jellyfin", Label: "Jellyfin", Category: "Medien", MemMiB: 500,
		Description: "Medienserver für Filme, Serien und Musik – im Browser, auf dem Fernseher und am Handy.",
		Web:         "jellyfin", WebPort: 8096,
		Components: []Component{{
			Name: "jellyfin", Image: "jellyfin/jellyfin:latest", MemMiB: 2048,
			Ports: []Port{{Port: 8096}},
			Volumes: []Volume{
				{Name: "config", Path: "/config", Size: "5Gi"},
				{Name: "cache", Path: "/cache", Size: "5Gi"},
				{Name: "media", Path: "/media", Size: "50Gi"},
			},
		}},
		Login: "Beim ersten Öffnen führt Jellyfin durch die Einrichtung und legt dort das Admin-Konto an. Medien liegen im Volume /media.",
		Note:  "Umwandeln (Transcoding) braucht viel CPU – auf kleinen Hosts im Player „Original“ wählen.",
	}
}

func immich() App {
	db := make([]Env, 0, 5)
	db = append(db, []Env{
		{Name: "DB_HOSTNAME", Value: "immich-postgres"},
		{Name: "DB_USERNAME", Value: "immich"},
		{Name: "DB_DATABASE_NAME", Value: "immich"},
		{Name: "DB_PASSWORD", Secret: "DB_PASSWORD"},
	}...)
	return App{
		Name: "immich", Label: "Immich", Category: "Medien", MemMiB: 900,
		Description: "Fotos und Videos vom Handy automatisch sichern – wie Google Fotos, aber zuhause.",
		Web:         "immich-server", WebPort: 2283,
		Secrets: []string{"DB_PASSWORD"},
		Components: []Component{
			{
				Name: "immich-server", Image: "ghcr.io/immich-app/immich-server:v3", MemMiB: 1536,
				Ports:   []Port{{Port: 2283}},
				Env:     append(db, Env{Name: "REDIS_HOSTNAME", Value: "immich-valkey"}),
				Volumes: []Volume{{Name: "library", Path: "/data", Size: "50Gi"}},
			},
			{
				Name: "immich-postgres", Image: "ghcr.io/immich-app/postgres:14-vectorchord0.4.3-pgvectors0.2.0", MemMiB: 1024,
				Ports: []Port{{Port: 5432}},
				Env: []Env{
					{Name: "POSTGRES_USER", Value: "immich"},
					{Name: "POSTGRES_DB", Value: "immich"},
					{Name: "POSTGRES_PASSWORD", Secret: "DB_PASSWORD"},
					{Name: "POSTGRES_INITDB_ARGS", Value: "--data-checksums"},
					{Name: "PGDATA", Value: "/var/lib/postgresql/data/pgdata"},
				},
				Volumes: []Volume{{Name: "postgres", Path: "/var/lib/postgresql/data", Size: "10Gi"}},
			},
			{Name: "immich-valkey", Image: "docker.io/valkey/valkey:9", MemMiB: 256, Ports: []Port{{Port: 6379}}},
		},
		Login: "Beim ersten Öffnen das Admin-Konto anlegen. Danach die Immich-App auf dem Handy mit dieser Adresse verbinden.",
		Note: "Ohne Gesichts- und Objekterkennung (Machine Learning), damit Immich auf 8-GB-Hosts passt. " +
			"Nach der Einrichtung unter Verwaltung → Einstellungen → Maschinelles Lernen ausschalten, sonst stehen dort Fehlermeldungen.",
	}
}

func paperless() App {
	return App{
		Name: "paperless-ngx", Label: "Paperless-ngx", Category: "Haushalt", MemMiB: 700,
		Description: "Papierkram scannen, automatisch per Texterkennung durchsuchbar machen und ablegen.",
		Web:         "paperless-ngx", WebPort: 8000, DomainEnv: "PAPERLESS_URL",
		Secrets: []string{"ADMIN_PASSWORD", "SECRET_KEY"},
		Components: []Component{
			{
				Name: "paperless-ngx", Image: "ghcr.io/paperless-ngx/paperless-ngx:latest", MemMiB: 1536,
				Ports: []Port{{Port: 8000}},
				Env: []Env{
					{Name: "PAPERLESS_REDIS", Value: "redis://paperless-redis:6379"},
					{Name: "PAPERLESS_ADMIN_USER", Value: "admin"},
					{Name: "PAPERLESS_ADMIN_PASSWORD", Secret: "ADMIN_PASSWORD"},
					{Name: "PAPERLESS_SECRET_KEY", Secret: "SECRET_KEY"},
					{Name: "PAPERLESS_OCR_LANGUAGE", Value: "deu+eng"},
					{Name: "PAPERLESS_TIME_ZONE", Value: "Europe/Berlin"},
					{Name: "PAPERLESS_TASK_WORKERS", Value: "1"},
					{Name: "PAPERLESS_THREADS_PER_WORKER", Value: "1"},
					{Name: "PAPERLESS_WEBSERVER_WORKERS", Value: "1"},
				},
				Volumes: []Volume{
					{Name: "data", Path: "/usr/src/paperless/data", Size: "2Gi"},
					{Name: "media", Path: "/usr/src/paperless/media", Size: "20Gi"},
					{Name: "consume", Path: "/usr/src/paperless/consume", Size: "2Gi"},
				},
			},
			{Name: "paperless-redis", Image: "docker.io/library/redis:8", MemMiB: 256, Ports: []Port{{Port: 6379}}},
		},
		Login: "Benutzer admin, Passwort {ADMIN_PASSWORD}",
	}
}

func nextcloud() App {
	return App{
		Name: "nextcloud", Label: "Nextcloud", Category: "Haushalt", MemMiB: 400,
		Description: "Eigene Cloud für Dateien, Kalender und Kontakte – mit Apps für Handy und PC.",
		Web:         "nextcloud", WebPort: 80,
		Secrets: []string{"ADMIN_PASSWORD"},
		Components: []Component{{
			Name: "nextcloud", Image: "docker.io/library/nextcloud:apache", MemMiB: 1024,
			Ports: []Port{{Port: 80}},
			Env: []Env{
				{Name: "SQLITE_DATABASE", Value: "nextcloud"},
				{Name: "NEXTCLOUD_ADMIN_USER", Value: "admin"},
				{Name: "NEXTCLOUD_ADMIN_PASSWORD", Secret: "ADMIN_PASSWORD"},
				{Name: "NEXTCLOUD_TRUSTED_DOMAINS", Value: "localhost 127.0.0.1"},
			},
			Volumes: []Volume{{Name: "html", Path: "/var/www/html", Size: "20Gi"}},
		}},
		Login: "Benutzer admin, Passwort {ADMIN_PASSWORD}",
		Note:  "Mit SQLite – für wenige Nutzer völlig ausreichend und spart eine Datenbank.",
	}
}

func adguard() App {
	return App{
		Name: "adguard-home", Label: "AdGuard Home", Category: "Netzwerk", MemMiB: 150,
		Description: "Blockt Werbung und Tracker für alle Geräte im Heimnetz (DNS-Server).",
		Web:         "adguard-home", WebPort: 3000,
		Components: []Component{{
			Name: "adguard-home", Image: "docker.io/adguard/adguardhome:latest", MemMiB: 512,
			Ports: []Port{
				{Port: 3000, Name: "http"},
				{Port: 80, Name: "web"}, // if the admin port was left at 80 in the setup
				{Port: 53, Protocol: "UDP", HostPort: 53, Name: "dns-udp"},
				{Port: 53, Protocol: "TCP", HostPort: 53, Name: "dns-tcp"},
			},
			Volumes: []Volume{
				{Name: "work", Path: "/opt/adguardhome/work", Size: "2Gi"},
				{Name: "conf", Path: "/opt/adguardhome/conf", Size: "100Mi"},
			},
		}},
		Login: "Beim ersten Öffnen läuft die Einrichtung: dort den Port der Admin-Oberfläche auf 3000 stellen (wichtig!) und das Admin-Konto anlegen. " +
			"DNS antwortet danach auf Port 53 der Node-IP – diese im Router als DNS-Server eintragen.",
	}
}

func mealie() App {
	return App{
		Name: "mealie", Label: "Mealie", Category: "Haushalt", MemMiB: 300,
		Description: "Rezepte sammeln (Import per Link), Wochenplan und Einkaufsliste.",
		Web:         "mealie", WebPort: 9000, DomainEnv: "BASE_URL",
		Components: []Component{{
			Name: "mealie", Image: "ghcr.io/mealie-recipes/mealie:latest", MemMiB: 1024,
			Ports: []Port{{Port: 9000}},
			Env: []Env{
				{Name: "ALLOW_SIGNUP", Value: "false"},
				{Name: "TZ", Value: "Europe/Berlin"},
				{Name: "UVICORN_WORKERS", Value: "1"},
			},
			Volumes: []Volume{{Name: "data", Path: "/app/data", Size: "2Gi"}},
		}},
		Login: "Erste Anmeldung: changeme@example.com / MyPassword – danach sofort ändern.",
	}
}
