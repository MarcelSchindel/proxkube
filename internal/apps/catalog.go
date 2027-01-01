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
	// Majors are the tags of all major versions in their order, for a program
	// that must not skip one. MajorCmd prints the number of the running one.
	Majors   []string `json:"-"`
	MajorCmd []string `json:"-"`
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
		{Name: "vaultwarden", Label: "Vaultwarden", Category: "Security", MemMiB: 100, Addon: true,
			Description: "Password manager (Bitwarden-compatible) – installed as a proxkube add-on.",
			Login:       "Create an account in the web UI; admin page /admin with the token from “proxkube secrets”."},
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
		{Name: "homelab-basis", Label: "Homelab basics", Items: []string{"homepage", "uptime-kuma", "vaultwarden"},
			Description: "Start page with all services, monitoring with notifications and a password manager."},
		{Name: "medien", Label: "Media", Items: []string{"jellyfin", "immich"},
			Description: "Stream movies, shows and music (Jellyfin) and back up photos from the phone (Immich)."},
		{Name: "haushalt", Label: "Household", Items: []string{"paperless-ngx", "mealie", "nextcloud"},
			Description: "Scan and search documents, collect recipes, share files and calendars."},
		{Name: "netzwerk", Label: "Network", Items: []string{"adguard-home", "uptime-kuma"},
			Description: "Block ads and trackers in the whole home network and monitor everything."},
		{Name: "entwickler", Label: "Developer", Items: []string{"gitea", "woodpecker", "harbor"},
			Description: "Git server, CI pipelines and your own container registry."},
	}
}

func jellyfin() App {
	return App{
		Name: "jellyfin", Label: "Jellyfin", Category: "Media", MemMiB: 500,
		Description: "Media server for movies, shows and music – in the browser, on the TV and on the phone.",
		Web:         "jellyfin", WebPort: 8096,
		Components: []Component{{
			Name: "jellyfin", Image: "jellyfin/jellyfin:10.11.11", MemMiB: 2048,
			Ports: []Port{{Port: 8096}},
			Volumes: []Volume{
				{Name: "config", Path: "/config", Size: "5Gi"},
				{Name: "cache", Path: "/cache", Size: "5Gi"},
				{Name: "media", Path: "/media", Size: "50Gi"},
			},
		}},
		Login: "On first open Jellyfin guides you through the setup and creates the admin account there. Media go into the volume /media.",
		Note:  "Transcoding needs a lot of CPU – on small hosts choose “Original” in the player.",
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
		Name: "immich", Label: "Immich", Category: "Media", MemMiB: 900,
		Description: "Back up photos and videos from the phone automatically – like Google Photos, but at home.",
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
		Login: "Create the admin account on first open. Then connect the Immich app on the phone to this address.",
		Note:  "Without face and object recognition (machine learning), so Immich fits on 8 GB hosts. After setup, turn off Administration → Settings → Machine Learning, otherwise error messages appear there.",
	}
}

func paperless() App {
	return App{
		Name: "paperless-ngx", Label: "Paperless-ngx", Category: "Household", MemMiB: 700,
		Description: "Scan paperwork, make it searchable via OCR automatically and file it.",
		Web:         "paperless-ngx", WebPort: 8000, DomainEnv: "PAPERLESS_URL",
		Secrets: []string{"ADMIN_PASSWORD", "SECRET_KEY"},
		Components: []Component{
			{
				Name: "paperless-ngx", Image: "ghcr.io/paperless-ngx/paperless-ngx:3.6", MemMiB: 1536,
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
		Login: "User admin, password {ADMIN_PASSWORD}",
	}
}

func nextcloud() App {
	return App{
		Name: "nextcloud", Label: "Nextcloud", Category: "Household", MemMiB: 400,
		Description: "Your own cloud for files, calendars and contacts – with apps for phone and PC.",
		Web:         "nextcloud", WebPort: 80,
		Secrets: []string{"ADMIN_PASSWORD"},
		Components: []Component{{
			Name: "nextcloud", Image: "docker.io/library/nextcloud:35-apache", MemMiB: 1024,
			Majors:   []string{"28-apache", "29-apache", "30-apache", "31-apache", "32-apache", "33-apache", "34-apache", "35-apache"},
			MajorCmd: []string{"php", "-r", `require "/var/www/html/version.php"; echo $OC_Version[0];`},
			Ports:    []Port{{Port: 80}},
			Env: []Env{
				{Name: "SQLITE_DATABASE", Value: "nextcloud"},
				{Name: "NEXTCLOUD_ADMIN_USER", Value: "admin"},
				{Name: "NEXTCLOUD_ADMIN_PASSWORD", Secret: "ADMIN_PASSWORD"},
				{Name: "NEXTCLOUD_TRUSTED_DOMAINS", Value: "localhost 127.0.0.1"},
			},
			Volumes: []Volume{{Name: "html", Path: "/var/www/html", Size: "20Gi"}},
		}},
		Login: "User admin, password {ADMIN_PASSWORD}",
		Note:  "With SQLite – perfectly fine for a few users and saves a database.",
	}
}

func adguard() App {
	return App{
		Name: "adguard-home", Label: "AdGuard Home", Category: "Network", MemMiB: 150,
		Description: "Blocks ads and trackers for all devices in the home network (DNS server).",
		Web:         "adguard-home", WebPort: 3000,
		Components: []Component{{
			Name: "adguard-home", Image: "docker.io/adguard/adguardhome:v1.0.3", MemMiB: 512,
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
		Login: "The setup runs on first open: set the admin UI port to 3000 there (important!) and create the admin account. DNS then answers on port 53 of the node IP – enter it as DNS server in your router.",
	}
}

func mealie() App {
	return App{
		Name: "mealie", Label: "Mealie", Category: "Household", MemMiB: 300,
		Description: "Collect recipes (import via link), weekly plan and shopping list.",
		Web:         "mealie", WebPort: 9000, DomainEnv: "BASE_URL",
		Components: []Component{{
			Name: "mealie", Image: "ghcr.io/mealie-recipes/mealie:v3.33.0", MemMiB: 1024,
			Ports: []Port{{Port: 9000}},
			Env: []Env{
				{Name: "ALLOW_SIGNUP", Value: "false"},
				{Name: "TZ", Value: "Europe/Berlin"},
				{Name: "UVICORN_WORKERS", Value: "1"},
			},
			Volumes: []Volume{{Name: "data", Path: "/app/data", Size: "2Gi"}},
		}},
		Login: "First login: changeme@example.com / MyPassword – change it right away.",
	}
}
