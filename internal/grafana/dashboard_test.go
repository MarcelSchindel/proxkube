package grafana

import (
	"encoding/json"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

func TestDashboard(t *testing.T) {
	titles := map[bool]string{}
	for _, german := range []bool{false, true} {
		text, err := Dashboard(german)
		if err != nil {
			t.Fatal(err)
		}
		var d struct {
			UID    string
			Panels []struct {
				ID      int
				Type    string
				Title   string
				Targets []struct{ Expr string }
				GridPos struct{ X, W int }
			}
		}
		if err := json.Unmarshal([]byte(text), &d); err != nil {
			t.Fatal(err)
		}
		ids := map[int]bool{}
		for _, p := range d.Panels {
			if ids[p.ID] || p.GridPos.X+p.GridPos.W > 24 {
				t.Errorf("%s: id %d twice or wider than the page", p.Title, p.ID)
			}
			ids[p.ID] = true
			titles[german] += p.Title + "\n"
			for _, q := range p.Targets {
				if strings.Count(q.Expr, "(") != strings.Count(q.Expr, ")") || strings.Contains(q.Expr, "%") {
					t.Errorf("%s: %s", p.Title, q.Expr)
				}
			}
			if p.Type != "row" && len(p.Targets) == 0 {
				t.Errorf("%s shows nothing", p.Title)
			}
		}
		if d.UID != "proxkube" || len(ids) < 15 {
			t.Errorf("uid %q, %d panels", d.UID, len(ids))
		}
	}
	if titles[false] == titles[true] {
		t.Error("the German dashboard is in English")
	}
}

// Prometheus only takes monitors with the label of its own release.
func TestMonitorsAreFound(t *testing.T) {
	docs := strings.Split(Monitors, "---\n")
	if len(docs) != 3 {
		t.Fatalf("%d monitors", len(docs))
	}
	for _, doc := range docs {
		var m struct {
			Kind     string
			Metadata struct {
				Name, Namespace string
				Labels          map[string]string
			}
			Spec struct {
				PodMetricsEndpoints []struct{ Port string }
			}
		}
		if err := yaml.Unmarshal([]byte(doc), &m); err != nil {
			t.Fatal(err)
		}
		if m.Kind != "PodMonitor" || m.Metadata.Namespace != "monitoring" || m.Metadata.Labels["release"] != "kube-prometheus-stack" || len(m.Spec.PodMetricsEndpoints) != 1 {
			t.Errorf("%+v", m)
		}
	}
}
