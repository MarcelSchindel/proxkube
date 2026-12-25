package secrets

import (
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/addon"
	"github.com/MarcelSchindel/proxkube/internal/core"
)

func TestAppsAreListed(t *testing.T) {
	b := newBuilder(core.Config{CPIPStart: "10.0.0.1"}, Deps{
		FetchAddonStatus: func(core.Config) ([]addon.Row, error) { return nil, nil },
		Apps: func(core.Config) []App {
			return []App{
				{Name: "paperless-ngx", Label: "Paperless-ngx", User: "admin", Password: "s3cret", Service: "paperless-ngx", Port: 8000},
				{Name: "jellyfin", Label: "Jellyfin", Login: "On first open", Service: "jellyfin", Port: 8096},
				{Name: "worker", Label: "worker"}, // nothing to log in to
			}
		},
	})
	b.addApps()
	if len(b.sections) != 2 {
		t.Fatalf("sections = %+v", b.sections)
	}
	p := b.sections[0]
	if p.Title != "Paperless-ngx" || p.App == nil || p.App.Port != 8000 || len(p.Rows) != 2 || p.Rows[1] != (Row{Key: "Password", Value: "s3cret"}) {
		t.Errorf("paperless = %+v", p)
	}
	if j := b.sections[1]; j.App.Name != "jellyfin" || j.Rows[0].Value != "On first open" {
		t.Errorf("jellyfin = %+v", j)
	}
}

func TestKubeconfigCommand(t *testing.T) {
	if got := kubeconfigCommand("windows", `C:\Users\me/.kube/config`); got != `$env:KUBECONFIG = "C:\Users\me\.kube\config"` {
		t.Error(got)
	}
	if got := kubeconfigCommand("linux", "/home/me/.kube/config"); got != "export KUBECONFIG=/home/me/.kube/config" {
		t.Error(got)
	}
}
