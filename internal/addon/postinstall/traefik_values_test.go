package postinstall

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/addon"
	"github.com/MarcelSchindel/proxkube/internal/core"
)

// Chart 43 refuses service.type; everything below service must be a key of the
// chart's schema. PROXKUBE_DUMP_VALUES=<dir> writes the variants for helm template.
func TestTraefikServiceType(t *testing.T) {
	deps := &Deps{FetchAddonStatus: func(cfg core.Config) ([]addon.Row, error) { return nil, errors.New("no cluster") }}
	for name, env := range map[string]map[string]string{
		"base":      {},
		"ha":        {"TRAEFIK_REPLICAS": "3"},
		"dashboard": {"ADDON_TRAEFIK_DASHBOARD": "true"},
		"acme":      {"ADDON_TRAEFIK_LETS_ENCRYPT": "true", "ADDON_TRAEFIK_ACME_EMAIL": "a@example.net"},
	} {
		v := traefikValuesYAML(deps, core.Config{RawEnv: env})
		if !strings.HasPrefix(v, "service:\n  spec:\n    type: NodePort\nports:\n") {
			t.Errorf("%s:\n%s", name, v)
		}
		if dir := os.Getenv("PROXKUBE_DUMP_VALUES"); dir != "" {
			if err := os.WriteFile(filepath.Join(dir, name+".yaml"), []byte(v), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
}
