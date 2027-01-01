package gitops

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/MarcelSchindel/proxkube/internal/addon"
)

func TestFindSecrets(t *testing.T) {
	v := map[string]any{
		"adminPassword": "hunter2",
		"auth":          map[string]any{"token": "abc", "existingSecret": "my-secret", "secretName": "tls", "userKey": "admin-user", "passwordKey": "admin-password"},
		"env":           []any{map[string]any{"name": "DB_PASSWORD", "value": "x"}, map[string]any{"name": "DB_HOST", "value": "db"}},
		"apiKey":        "k", "client_secret": "s", "empty": map[string]any{"password": ""},
		"tmpl": map[string]any{"password": "{{HOMEPAGE_VAR_X}}"}, "secretKeyRef": map[string]any{"name": "a", "key": "b"},
		"topologyKey": "kubernetes.io/hostname", "automountServiceAccountToken": "true",
	}
	got := strings.Join(findSecrets(v), " ")
	if want := "adminPassword apiKey auth.token client_secret env[0].DB_PASSWORD"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestKnownPasswords(t *testing.T) {
	k := known{}
	k.add("a/b", "password", []byte("correct-horse"))
	k.add("a/b", "username", []byte("administrator"))
	k.add("a/c", "password", []byte("short"))
	if k.in("x: correct-horse") != "a/b/password" || k.in("x: Y29ycmVjdC1ob3JzZQ==") == "" {
		t.Error("a password of the cluster was not found")
	}
	if k.in("user: administrator, short") != "" {
		t.Error("a false alarm")
	}
	if err := clean("a: 1\n---\nb:\n  password: x\n", k); err == nil {
		t.Error("a password was accepted")
	}
	if err := clean("a: [1\n", k); err == nil {
		t.Error("a broken file was accepted")
	}
	if err := clean("a: 1\n---\nb: 2\n", k); err != nil {
		t.Error(err)
	}
}

func TestChartFiles(t *testing.T) {
	repos := map[string]string{"prometheus-community": "https://charts.example"}
	d := &addon.Def{Name: "monitoring", HelmChart: "prometheus-community/kube-prometheus-stack"}
	config := map[string]any{"grafana": map[string]any{"adminPassword": "geheim-geheim", "replicas": 1}}
	files, refs, err := chartFiles(d, HelmReleaseInfo{Chart: "kube-prometheus-stack", Version: "90.1.0", Config: config}, repos)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(files["Chart.yaml"], "version: 90.1.0") || !strings.Contains(files["Chart.yaml"], "https://charts.example") {
		t.Error(files["Chart.yaml"])
	}
	if strings.Contains(files["values.yaml"], "geheim") || !strings.Contains(files["values.yaml"], "existingSecret: grafana-admin") {
		t.Error(files["values.yaml"])
	}
	if len(refs) != 1 || refs[0].data["admin-password"] != "geheim-geheim" {
		t.Errorf("%+v", refs)
	}
	if config["grafana"].(map[string]any)["adminPassword"] == nil {
		t.Error("the values of Helm were changed")
	}
	_, _, err = chartFiles(&addon.Def{Name: "x", HelmChart: "prometheus-community/x"}, HelmReleaseInfo{Version: "1", Config: map[string]any{"db": map[string]any{"password": "p"}}}, repos)
	if err == nil || !strings.Contains(err.Error(), "db.password") {
		t.Errorf("a chart with a password was taken in: %v", err)
	}
	if c, s := chartSource("oci://ghcr.io/org/chart", nil); c != "chart" || s != "oci://ghcr.io/org" {
		t.Error(c, s)
	}
}

func TestAppliedFile(t *testing.T) {
	o := unstructured.Unstructured{Object: map[string]any{
		"kind": "Deployment", "metadata": map[string]any{"name": "a", "uid": "1", "annotations": map[string]any{
			lastApplied: `{"kind":"Deployment","metadata":{"annotations":{},"name":"a"},"spec":{"replicas":1,"template":{"spec":{"containers":[{"name":"a","image":"a:1"}]}}}}`}},
		"spec": map[string]any{"replicas": int64(1), "paused": false, "template": map[string]any{"spec": map[string]any{"containers": []any{map[string]any{"name": "a", "image": "a:2", "imagePullPolicy": "Always"}}}}},
	}}
	got, err := appliedFile(o)
	if err != nil {
		t.Fatal(err)
	}
	if want := "kind: Deployment\nmetadata:\n  name: a\nspec:\n  replicas: 1\n  template:\n    spec:\n      containers:\n      - image: a:2\n        name: a\n"; got != want {
		t.Errorf("%s", got)
	}
}

// The promises: nothing is deleted, and what the cluster stands on never changes.
func TestApplications(t *testing.T) {
	items := []Item{{Addon: "homepage", Group: Apps, Namespace: "homepage", Release: "homepage"}, {Addon: "traefik", Group: Base, Namespace: "traefik", Release: "traefik"}}
	app := application(items[0], leaveAlone(nil))
	auto, _, _ := unstructured.NestedMap(app.Object, "spec", "syncPolicy", "automated")
	if auto["prune"] != false || auto["selfHeal"] != true || len(app.GetFinalizers()) != 0 {
		t.Errorf("%v", app.Object)
	}
	base := application(items[1], leaveAlone(nil))
	if isAuto(*base) || groupOf(*base) != Base || groupOf(*app) != Apps {
		t.Errorf("%v", base.Object)
	}
	p := projects(items)
	if s := fmt.Sprint(p[1].Object["spec"]); !strings.Contains(s, "kind:deny") || !strings.Contains(s, "manualSync:false") {
		t.Error(s)
	}
	if s := fmt.Sprint(p[0].Object["spec"]); strings.Contains(s, "namespace:traefik") || !strings.Contains(s, "namespace:homepage") || strings.Contains(s, "syncWindows") {
		t.Error(s)
	}
	for _, name := range []string{"longhorn", "gitea", "argocd", "authentik", "traefik"} {
		if MayFollow(name) || startGroup(name) != Base {
			t.Errorf("%s may follow Git", name)
		}
	}
	for _, name := range followers {
		if !MayFollow(name) {
			t.Errorf("%s may not follow Git", name)
		}
	}
}

func TestDiff(t *testing.T) {
	if blobSHA("hello\n") != "ce013625030ba8dba906f756967f9e9ca394464a" { // git hash-object
		t.Error(blobSHA("hello\n"))
	}
	have := map[string]string{"a/same.yaml": blobSHA("1"), "a/old.yaml": "x", "a/gone.yaml": "y", "ab/other.yaml": "z"}
	got := ""
	for _, c := range diff(have, "a", map[string]string{"same.yaml": "1", "old.yaml": "2", "new.yaml": "3"}) {
		got += fmt.Sprintf("%s %v %s;", c.path, c.text == nil, c.sha)
	}
	if got != "a/gone.yaml true y;a/new.yaml false ;a/old.yaml false x;" {
		t.Error(got)
	}
}

func TestCall(t *testing.T) {
	var in string
	var args []string
	answer := "{\"message\":\"no\"}\n403"
	r := &repo{token: "tok", exec: func(_ context.Context, stdin io.Reader, argv ...string) (string, error) {
		b, err := io.ReadAll(stdin)
		in, args = string(b), argv
		return answer, err
	}}
	if err := r.call(t.Context(), "POST", "/x", map[string]int{"a": 1}, nil); err == nil || !strings.Contains(err.Error(), "403 no") {
		t.Error(err)
	}
	if in != "Authorization: token tok\n{\"a\":1}" || strings.Contains(strings.Join(args, " "), "tok ") {
		t.Errorf("%q %v", in, args)
	}
	answer = "\n404"
	if err := r.call(t.Context(), "GET", "/x", nil, nil); err != errNotFound { //nolint:errorlint // it is returned as is
		t.Error(err)
	}
	answer = "{\"n\":2}\n200"
	var v struct{ N int }
	if err := r.call(t.Context(), "GET", "/x", nil, &v); err != nil || v.N != 2 {
		t.Error(err, v)
	}
}
