package postinstall

import (
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/addon"
	"github.com/MarcelSchindel/proxkube/internal/core"
	"sigs.k8s.io/yaml"
)

func TestHomepageShowsWhatIsInstalled(t *testing.T) {
	cfg := core.Config{ProxmoxNodes: "pve1,pve2", RawEnv: map[string]string{
		"ADDON_LONGHORN": "true", "PROXMOX_HOST": "192.0.2.1", "PROXMOX_API_TOKEN_ID": "a@pve!b", "PROXMOX_API_TOKEN_SECRET": "x", "PROXMOX_NODE": "pve1"}}
	rows := []addon.Row{{Name: "vaultwarden", Status: "installed"}, {Name: "longhorn", Status: "not installed"}}
	deps := &Deps{FetchAddonStatus: func(core.Config) ([]addon.Row, error) { return rows, nil }}
	out := buildHomepageServicesYAML(deps, cfg, "example.com")
	if !strings.Contains(out, "https://vaultwarden.example.com") || strings.Contains(out, "longhorn") {
		t.Errorf("not what is installed:\n%s", out)
	}
	if !strings.Contains(out, "pve1 · pve2") || strings.Contains(out, "node:") {
		t.Errorf("not all servers:\n%s", out)
	}
	deps.FetchAddonStatus = func(core.Config) ([]addon.Row, error) { return nil, errors.New("no cluster") }
	if out = buildHomepageServicesYAML(deps, cfg, "example.com"); !strings.Contains(out, "https://longhorn.example.com") {
		t.Errorf("without an answer the configuration counts:\n%s", out)
	}
}

// Nothing may slow the page down or be loaded from elsewhere.
func TestHomepageIsPlain(t *testing.T) {
	deps := &Deps{
		ResolveAddonExposure: func(core.Config, string) addon.ExposureMode { return addon.ExposurePublic },
		AddonIngressClass:    func(core.Config, string) string { return "traefik" },
	}
	out := homepageValuesYAML(deps, core.Config{RawEnv: map[string]string{"CLOUDFLARE_DOMAIN": "example.com"}})
	for _, bad := range []string{"blur", "Blur", "background", "unsplash"} {
		if strings.Contains(out, bad) {
			t.Errorf("%s is back", bad)
		}
	}
}

func TestForwardAuthScript(t *testing.T) {
	for _, hubble := range []bool{true, false} {
		script := authentikForwardAuthScript("example.com", true, hubble)
		want := `png/cilium.png", True)`
		if hubble {
			want = `png/cilium.png", False)`
		}
		if !strings.Contains(script, want) {
			t.Errorf("hubble %v: no %s", hubble, want)
		}
		if !strings.Contains(script, `name="k8s-admins"`) {
			t.Error("without the group the admin may only look at the apps")
		}
		py, err := exec.LookPath("python3")
		if err != nil {
			t.Skip("no python3")
		}
		cmd := exec.Command(py, "-c", "import ast,sys; ast.parse(sys.stdin.read())")
		cmd.Stdin = strings.NewReader(script)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%v: %s", err, out)
		}
	}
}

func TestHomepageInGerman(t *testing.T) {
	deps := &Deps{
		German: func() bool { return true },
		FetchAddonStatus: func(core.Config) ([]addon.Row, error) {
			return []addon.Row{{Name: "vaultwarden", Status: "installed"}}, nil
		},
		ResolveAddonExposure: func(core.Config, string) addon.ExposureMode { return addon.ExposurePublic },
		AddonIngressClass:    func(core.Config, string) string { return "traefik" },
	}
	cfg := core.Config{RawEnv: map[string]string{"CLOUDFLARE_DOMAIN": "example.com", "CLOUDFLARE_API_TOKEN": "x"}}
	if out := buildHomepageServicesYAML(deps, cfg, "example.com"); !strings.HasPrefix(out, "- Sicherheit:") || !strings.Contains(out, "Passwort-Manager") {
		t.Errorf("not in German:\n%s", out)
	}
	var v struct {
		Config struct {
			Bookmarks      []map[string][]map[string]any
			SettingsString string
		}
	}
	out := homepageValuesYAML(deps, cfg)
	if err := yaml.Unmarshal([]byte(out), &v); err != nil || len(v.Config.Bookmarks) != 2 {
		t.Fatalf("%v\n%s", err, out)
	}
	var s struct {
		Language string
		Layout   map[string]any
	}
	if err := yaml.Unmarshal([]byte(v.Config.SettingsString), &s); err != nil || s.Language != "de" || s.Layout["Sicherheit"] == nil || s.Layout["Security"] == nil {
		t.Errorf("%v %+v", err, s)
	}
	if strings.Contains(out, "tailscale") || strings.Contains(out, "hetzner") || !strings.Contains(out, "dash.cloudflare.com") {
		t.Errorf("links to what is not used:\n%s", out)
	}
}
