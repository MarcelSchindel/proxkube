package apps

import (
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

func TestCatalogRendersAndValidates(t *testing.T) {
	for _, a := range Catalog() {
		if a.Addon {
			continue
		}
		out, err := Render(a, Options{StorageClass: "local-path", FQDN: a.Name + ".example.org"})
		if err != nil {
			t.Fatalf("%s: %v", a.Name, err)
		}
		if !strings.Contains(out, "kind: Namespace") || !strings.Contains(out, "kind: Deployment") {
			t.Errorf("%s: missing objects:\n%s", a.Name, out)
		}
		if a.Web == "" || a.WebPort == 0 || a.MemMiB == 0 {
			t.Errorf("%s: web/port/memory not set", a.Name)
		}
		if !exposesWebPort(a) {
			t.Errorf("%s: web port %d not exposed by %s", a.Name, a.WebPort, a.Web)
		}
	}
}

func exposesWebPort(a App) bool {
	for _, c := range a.Components {
		for _, p := range c.Ports {
			if c.Name == a.Web && p.Port == a.WebPort {
				return true
			}
		}
	}
	return false
}

func TestBundlesReferenceKnownItems(t *testing.T) {
	addons := map[string]bool{"homepage": true, "uptime-kuma": true, "gitea": true, "woodpecker": true, "harbor": true}
	for _, b := range Bundles() {
		for _, it := range b.Items {
			if _, ok := Find(it); !ok && !addons[it] {
				t.Errorf("bundle %s: unknown item %s", b.Name, it)
			}
		}
	}
}

func docs(t *testing.T, out string) []map[string]any {
	t.Helper()
	parts := strings.Split(out, "---\n")
	res := make([]map[string]any, 0, len(parts))
	for _, d := range parts {
		var m map[string]any
		if err := yaml.Unmarshal([]byte(d), &m); err != nil {
			t.Fatal(err)
		}
		res = append(res, m)
	}
	return res
}

func TestRenderSecretsDomainAndHostPorts(t *testing.T) {
	a, _ := Find("paperless-ngx")
	out, err := Render(a, Options{FQDN: "docs.example.org"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "name: paperless-ngx-secrets") || !strings.Contains(out, "key: ADMIN_PASSWORD") {
		t.Errorf("secret reference missing:\n%s", out)
	}
	if !strings.Contains(out, "value: https://docs.example.org") {
		t.Errorf("PAPERLESS_URL missing")
	}
	if strings.Contains(out, "storageClassName") {
		t.Errorf("no storage class requested, but rendered one")
	}
	for _, d := range docs(t, out) {
		if d["kind"] == "Namespace" {
			l := d["metadata"].(map[string]any)["labels"].(map[string]any)
			if l["pod-security.kubernetes.io/enforce"] != "baseline" {
				t.Errorf("paperless should be baseline, got %v", l)
			}
		}
	}

	ag, _ := Find("adguard-home")
	out, err = Render(ag, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "privileged") || !strings.Contains(out, "hostPort: 53") || !strings.Contains(out, "protocol: UDP") {
		t.Errorf("adguard DNS host port missing:\n%s", out)
	}
}

func TestNextcloudTrustedDomain(t *testing.T) {
	a, _ := Find("nextcloud")
	out, _ := Render(a, Options{FQDN: "cloud.example.org"})
	if !strings.Contains(out, "localhost 127.0.0.1 cloud.example.org") {
		t.Errorf("trusted domains not extended:\n%s", out)
	}
}

const compose = `
services:
  web:
    image: ghcr.io/example/web:1.2
    ports: ["8080:80", "127.0.0.1:9443:443/tcp"]
    environment:
      DB_HOST: db
      SECRET: ${SECRET}
    volumes:
      - ./data:/var/lib/web
      - ./config.yml:/etc/web/config.yml:ro
      - /var/run/docker.sock:/var/run/docker.sock
    depends_on: [db]
    deploy:
      resources:
        limits:
          memory: 512M
  db:
    image: postgres:16
    environment:
      - POSTGRES_PASSWORD=pw
    volumes:
      - dbdata:/var/lib/postgresql/data
    mem_limit: 1g
  dns:
    image: example/dns
    ports: ["53:53/udp"]
volumes:
  dbdata:
`

func TestFromCompose(t *testing.T) {
	a, warns, err := FromCompose("My Stack", []byte(compose), CustomOptions{VolumeSize: "2Gi"})
	if err != nil {
		t.Fatal(err)
	}
	if a.Name != "my-stack" || !a.Custom || len(a.Components) != 3 {
		t.Fatalf("unexpected app: %+v", a)
	}
	if a.Web != "web" || a.WebPort != 80 {
		t.Errorf("web = %s:%d, want web:80", a.Web, a.WebPort)
	}
	byName := map[string]Component{}
	for _, c := range a.Components {
		byName[c.Name] = c
	}
	if db := byName["db"]; db.MemMiB != 1024 || len(db.Volumes) != 1 || db.Volumes[0].Name != "dbdata" || db.Env[0].Value != "pw" {
		t.Errorf("db: %+v", db)
	}
	web := byName["web"]
	if web.MemMiB != 512 || len(web.Ports) != 2 || web.Ports[1].Port != 443 || len(web.Volumes) != 1 || web.Volumes[0].Size != "2Gi" {
		t.Errorf("web: %+v", web)
	}
	if byName["dns"].Ports[0].Protocol != "UDP" {
		t.Errorf("dns port should be UDP")
	}
	checkComposeWarnings(t, warns)
	checkComposeRender(t, a)
}

func checkComposeWarnings(t *testing.T, warns []string) {
	t.Helper()
	joined := strings.Join(warns, "\n")
	for _, want := range []string{"config.yml", "Docker socket", "${SECRET}", "empty volume"} {
		if !strings.Contains(joined, want) {
			t.Errorf("warning about %q missing in:\n%s", want, joined)
		}
	}
}

func checkComposeRender(t *testing.T, a App) {
	t.Helper()
	out, err := Render(a, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "proxkube.io/app-spec") {
		t.Errorf("custom app spec annotation missing")
	}
	for _, d := range docs(t, out) {
		b, _ := yaml.Marshal(d)
		switch d["kind"] {
		case "Deployment":
			var dep appsv1.Deployment
			if err := yaml.Unmarshal(b, &dep); err != nil {
				t.Fatal(err)
			}
			if dep.Spec.Strategy.Type != appsv1.RecreateDeploymentStrategyType {
				t.Errorf("%s: strategy %s", dep.Name, dep.Spec.Strategy.Type)
			}
		case "Service":
			var svc corev1.Service
			_ = yaml.Unmarshal(b, &svc)
			if svc.Name == "dns" && svc.Spec.Ports[0].Protocol != corev1.ProtocolUDP {
				t.Errorf("dns service not UDP")
			}
		}
	}
}

func TestFromComposeErrors(t *testing.T) {
	if _, _, err := FromCompose("x", []byte("services:\n  a:\n    build: .\n"), CustomOptions{}); err == nil || !strings.Contains(err.Error(), "build") {
		t.Errorf("build: should fail, got %v", err)
	}
	if _, _, err := FromCompose("x", []byte("version: '3'\n"), CustomOptions{}); err == nil {
		t.Errorf("empty compose should fail")
	}
}

func TestFromImage(t *testing.T) {
	a, err := FromImage("Whoami", "traefik/whoami", []int{80}, []string{"/data=1Gi", "/cache"}, []string{"A=1", "B=x=y"}, CustomOptions{})
	if err != nil {
		t.Fatal(err)
	}
	c := a.Components[0]
	if a.Name != "whoami" || a.WebPort != 80 || c.Volumes[0].Size != "1Gi" || c.Volumes[1].Size != "5Gi" || c.Env[1].Value != "x=y" {
		t.Errorf("unexpected: %+v", a)
	}
	if _, err := FromImage("bad", "img", nil, []string{"relative=1Gi"}, nil, CustomOptions{}); err == nil {
		t.Errorf("relative volume path should fail")
	}
	if _, err := FromImage("bad", "img", nil, []string{"/x=lots"}, nil, CustomOptions{}); err == nil {
		t.Errorf("bad size should fail")
	}
}

func TestParseMemAndNames(t *testing.T) {
	for in, want := range map[string]int64{"512m": 512, "1g": 1024, "1.5G": 1536, "256MB": 256, "": 0, "1048576": 1, "abc": 0} {
		if got := parseMemMiB(in); got != want {
			t.Errorf("parseMemMiB(%q) = %d, want %d", in, got, want)
		}
	}
	for in, want := range map[string]string{"My_App": "my-app", "Web.Server": "web-server", "1password": "c-1password", "--x--": "x"} {
		if got := SanitizeName(in); got != want {
			t.Errorf("SanitizeName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLoginText(t *testing.T) {
	a, _ := Find("nextcloud")
	if got := LoginText(a, map[string]string{"ADMIN_PASSWORD": "s3cret"}); !strings.Contains(got, "s3cret") {
		t.Errorf("login text: %s", got)
	}
}

func TestLoginIsNotInTheLog(t *testing.T) {
	secrets := map[string]string{"ADMIN_PASSWORD": "s3cret"}
	for _, a := range Catalog() {
		if strings.Contains(LoginHint(a), "{") {
			t.Errorf("%s: %s", a.Name, LoginHint(a))
		}
		// the app shows user and password in fields of their own
		if user, password := Credentials(a, secrets); strings.Contains(a.Login, "{ADMIN_PASSWORD}") && (user != "admin" || password != "s3cret") {
			t.Errorf("%s: user %q, password %q", a.Name, user, password)
		}
	}
}

// The Kyverno add-on rejects pods with :latest, and nobody could tell which
// version runs.
func TestNoLatestImages(t *testing.T) {
	for _, a := range Catalog() {
		for _, c := range a.Components {
			if strings.HasSuffix(c.Image, ":latest") || !strings.Contains(c.Image, ":") {
				t.Errorf("%s: %s has no version", a.Name, c.Image)
			}
		}
	}
}
