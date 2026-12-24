package postinstall

import (
	"strings"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/addon"
	"github.com/MarcelSchindel/proxkube/internal/core"
)

func setArgValue(args []string, key string) (string, bool) {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--set" && strings.HasPrefix(args[i+1], key+"=") {
			return strings.TrimPrefix(args[i+1], key+"="), true
		}
	}
	return "", false
}

// Without a domain Harbor must not ask for a TLS commonName (install failed
// with "expose.tls.auto.commonName is required").
func TestHarborSetArgsWithoutDomainDisablesTLS(t *testing.T) {
	deps := &Deps{FetchAddonStatus: func(core.Config) ([]addon.Row, error) { return nil, nil }}
	cfg := core.Config{ClusterName: "test", RawEnv: map[string]string{"HARBOR_ADMIN_PASSWORD": "x"}}
	args := harborSetArgs(deps, cfg)
	if v, _ := setArgValue(args, "expose.type"); v != "clusterIP" {
		t.Errorf("expose.type = %q, want clusterIP", v)
	}
	if v, _ := setArgValue(args, "expose.tls.enabled"); v != "false" {
		t.Errorf("expose.tls.enabled = %q, want false", v)
	}
	if v, _ := setArgValue(args, "externalURL"); !strings.HasPrefix(v, "http://localhost") {
		t.Errorf("externalURL = %q, want http://localhost…", v)
	}
}

// The chart's 1s exec-probe timeout on harbor-database makes postgres
// restart every backend on slow disks (orphaned probe child exits 141).
func TestHarborValuesRaiseDatabaseProbeTimeout(t *testing.T) {
	deps := &Deps{FetchAddonStatus: func(core.Config) ([]addon.Row, error) { return nil, nil }}
	cfg := core.Config{ClusterName: "test", RawEnv: map[string]string{}}
	out := harborValuesYAML(deps, cfg)
	for _, want := range []string{"database:\n  internal:\n    livenessProbe:\n      timeoutSeconds: 10", "readinessProbe:\n      timeoutSeconds: 10"} {
		if !strings.Contains(out, want) {
			t.Errorf("harborValuesYAML missing %q:\n%s", want, out)
		}
	}
}
