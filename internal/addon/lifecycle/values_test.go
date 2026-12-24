package lifecycle

import (
	"path/filepath"
	"strings"
	"testing"

	addonpkg "github.com/MarcelSchindel/proxkube/internal/addon"
	"github.com/MarcelSchindel/proxkube/internal/addon/values"
	"github.com/MarcelSchindel/proxkube/internal/core"
)

func TestGeneratedValues_SetArgsBecomeYAML(t *testing.T) {
	d := addonpkg.ByName("harbor")
	oldV, oldA := d.ValuesYAML, d.ExtraArgs
	defer func() { d.ValuesYAML, d.ExtraArgs = oldV, oldA }()
	d.ValuesYAML = func(core.Config) string { return "core:\n  replicas: 1\nnotary:\n  enabled: true\n" }
	d.ExtraArgs = func(core.Config) []string {
		return []string{"--set", "notary.enabled=false", "--set", "harborAdminPassword=geheim", "--version", "1.0.0"}
	}
	dir := t.TempDir()
	values.SetConfigPath(filepath.Join(dir, "c.env"))
	defer values.SetConfigPath("")
	if err := values.SaveOverride("harbor", "core:\n  replicas: 3\n"); err != nil {
		t.Fatal(err)
	}

	g, err := GeneratedValues(core.Config{}, "harbor")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(g.OtherArgs, " ") != "--version 1.0.0" {
		t.Errorf("other args = %v", g.OtherArgs)
	}
	if !strings.Contains(g.SetYAML, "harborAdminPassword: geheim") || strings.Contains(g.SetYAML, "--set") {
		t.Errorf("set yaml = %q", g.SetYAML)
	}
	if g.OverrideFile != values.OverridePath("harbor") {
		t.Errorf("override = %q", g.OverrideFile)
	}
	m, err := g.Combined()
	if err != nil {
		t.Fatal(err)
	}
	// --set wins over the generated YAML, as it did with helm --set
	if m["notary"].(map[string]any)["enabled"] != false {
		t.Errorf("combined = %v", m)
	}
}
