package postinstall

import (
	"strings"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/addon"
	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/manifest"
	"sigs.k8s.io/yaml"
)

// The apps are on the internet. Nobody may make an account there by themselves.
func TestNobodySignsUp(t *testing.T) {
	deps := &Deps{FetchAddonStatus: func(core.Config) ([]addon.Row, error) { return nil, nil }}
	for authentik, want := range map[string]string{"false": "DISABLE_REGISTRATION", "true": "ALLOW_ONLY_EXTERNAL_REGISTRATION"} {
		out := giteaValuesYAML(deps, core.Config{RawEnv: map[string]string{"CLOUDFLARE_DOMAIN": "example.com", "ADDON_AUTHENTIK": authentik, "GITEA_ADMIN_PASSWORD": "x", "GITEA_STORAGE_CLASS": "s"}})
		var v struct {
			Gitea struct {
				Config struct{ Service map[string]bool }
			}
		}
		if err := yaml.Unmarshal([]byte(out), &v); err != nil || !v.Gitea.Config.Service[want] {
			t.Errorf("authentik %s: %v %+v", authentik, err, v)
		}
		if strings.Count(out, "networkPolicy:") != 2 {
			t.Errorf("the databases let everybody in:\n%s", out)
		}
	}
	out, err := manifest.Render(manifest.VaultwardenDeploy, manifest.VaultwardenDeployVars{Version: "1"})
	if err != nil || !strings.Contains(out, "name: SIGNUPS_ALLOWED\n          value: \"false\"") {
		t.Errorf("%v\n%s", err, out)
	}
}
