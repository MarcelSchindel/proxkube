package manifest

import (
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

func TestUptimeKumaStackRenders(t *testing.T) {
	out, err := Render(UptimeKumaStack, UptimeKumaVars{Version: "2-slim", Storage: "1Gi"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `echo '{\"type\":\"sqlite\"}'`) || !strings.Contains(out, "louislam/uptime-kuma:2-slim") {
		t.Fatalf("unexpected render:\n%s", out)
	}
	found := false
	for i, doc := range strings.Split(out, "\n---\n") {
		var v struct {
			Kind string `json:"kind"`
			Spec struct {
				Template struct {
					Spec struct {
						InitContainers []struct {
							Command []string `json:"command"`
						} `json:"initContainers"`
					} `json:"spec"`
				} `json:"template"`
			} `json:"spec"`
		}
		if err := yaml.Unmarshal([]byte(doc), &v); err != nil {
			t.Errorf("document %d is not valid YAML: %v", i, err)
		}
		if v.Kind == "Deployment" {
			ic := v.Spec.Template.Spec.InitContainers
			if len(ic) != 1 || len(ic[0].Command) != 3 || !strings.Contains(ic[0].Command[2], `echo '{"type":"sqlite"}' > /app/data/db-config.json`) {
				t.Errorf("init container command wrong: %+v", ic)
			}
			found = true
		}
	}
	if !found {
		t.Error("no Deployment in the stack")
	}
}
