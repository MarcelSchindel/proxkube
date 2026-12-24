package values

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSetArgsToMap(t *testing.T) {
	m, rest, err := SetArgsToMap([]string{
		"--set", "defaultSettings.defaultReplicaCount=2",
		"--set", "notary.enabled=false",
		"--set", "server.affinity=",
		"--set", "env[0].name=CF_API_TOKEN",
		"--set", "env[0].valueFrom.secretKeyRef.key=cloudflare_api_token",
		"--set", "sources[1]=service",
		"--set", "extraArgs[0]=--default-targets=10.0.0.5",
		"--set", "pass=a,b",
		"--set", "zip=0123",
		"--set-string", "ver=10",
		"--set-json", `global.env=[{"name":"A","value":"b"}]`,
		"--version", "1.2.3",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rest, []string{"--version", "1.2.3"}) {
		t.Errorf("rest = %v", rest)
	}
	want := map[string]any{
		"defaultSettings": map[string]any{"defaultReplicaCount": int64(2)},
		"notary":          map[string]any{"enabled": false},
		"server":          map[string]any{"affinity": ""},
		"env": []any{map[string]any{
			"name":      "CF_API_TOKEN",
			"valueFrom": map[string]any{"secretKeyRef": map[string]any{"key": "cloudflare_api_token"}},
		}},
		"sources":   []any{nil, "service"},
		"extraArgs": []any{"--default-targets=10.0.0.5"},
		"pass":      "a,b",
		"zip":       "0123",
		"ver":       "10",
		"global":    map[string]any{"env": []any{map[string]any{"name": "A", "value": "b"}}},
	}
	if !reflect.DeepEqual(m, want) {
		t.Errorf("got  %#v\nwant %#v", m, want)
	}
}

func TestSetArgsToMap_Errors(t *testing.T) {
	for _, args := range [][]string{{"--set"}, {"--set", "novalue"}, {"--set", "a[0][1]=x"}, {"--set-json", "a={"}} {
		if _, _, err := SetArgsToMap(args); err == nil {
			t.Errorf("%v: expected error", args)
		}
	}
}

func TestMerge(t *testing.T) {
	dst := map[string]any{"a": map[string]any{"b": 1, "c": 2}, "l": []any{1, 2}}
	src := map[string]any{"a": map[string]any{"c": 3}, "l": []any{9}}
	got := Merge(dst, src)
	want := map[string]any{"a": map[string]any{"b": 1, "c": 3}, "l": []any{9}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
}

func TestMask(t *testing.T) {
	in := `harborAdminPassword: geheim1
authentik:
  secret_key: abc
  domain: auth.example.org
env:
- name: CF_API_TOKEN
  valueFrom:
    secretKeyRef:
      name: cloudflare-api-token
      key: cloudflare_api_token
- name: AUTHENTIK_HOST
  value: https://auth.example.org
- name: DB_PASSWORD
  value: geheim2
existingSecret: my-secret
grafana:
  grafana.ini: |
    [auth.generic_oauth]
    client_id = grafana
    client_secret = geheim3
`
	out := MaskYAML(in)
	for _, leak := range []string{"geheim1", "geheim2", "geheim3", "abc"} {
		if strings.Contains(out, leak) {
			t.Errorf("secret %q not masked:\n%s", leak, out)
		}
	}
	for _, keep := range []string{"auth.example.org", "cloudflare-api-token", "cloudflare_api_token", "my-secret", "client_id = grafana"} {
		if !strings.Contains(out, keep) {
			t.Errorf("%q should stay visible:\n%s", keep, out)
		}
	}
}

func TestOverrideRoundTrip(t *testing.T) {
	dir := t.TempDir()
	SetConfigPath(filepath.Join(dir, "homelab.env"))
	defer SetConfigPath("")
	if p := OverridePath("harbor"); p != filepath.Join(dir, "homelab.addon-values", "harbor.yaml") {
		t.Fatalf("path = %s", p)
	}
	if OverridePath("../x") != "" {
		t.Error("path traversal must be rejected")
	}
	if f, err := OverrideFile("harbor"); f != "" || err != nil {
		t.Fatalf("no override yet: %q %v", f, err)
	}
	if err := SaveOverride("harbor", "- a\n- b\n"); err == nil {
		t.Error("list at top level must be rejected")
	}
	if err := SaveOverride("harbor", "core:\n  replicas: 2\n"); err != nil {
		t.Fatal(err)
	}
	if f, err := OverrideFile("harbor"); err != nil || f == "" {
		t.Fatalf("override missing: %q %v", f, err)
	}
	if err := SaveOverride("harbor", "# nur Kommentar\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(OverridePath("harbor")); !os.IsNotExist(err) {
		t.Error("empty override must remove the file")
	}
	// a broken file on disk is an error, not silently ignored
	os.WriteFile(OverridePath("harbor"), []byte("a: [\n"), 0o600)
	if _, err := OverrideFile("harbor"); err == nil {
		t.Error("broken override must be an error")
	}
}
