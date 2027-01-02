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
		"auth":          map[string]any{"token": "abc", "existingSecret": "my-secret", "secretName": "tls", "envFromSecret": "grafana-oidc", "userKey": "admin-user", "passwordKey": "admin-password"},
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

func TestChart(t *testing.T) {
	repos := map[string]string{"prometheus-community": "https://charts.example"}
	d := &addon.Def{Name: "monitoring", HelmChart: "prometheus-community/kube-prometheus-stack"}
	config := map[string]any{"grafana": map[string]any{"adminPassword": "geheim-geheim", "replicas": 1}}
	c, refs, err := chartOf(d, HelmReleaseInfo{Chart: "kube-prometheus-stack", Version: "90.1.0", Config: config, Stamp: "3-99"}, repos)
	if err != nil {
		t.Fatal(err)
	}
	files, err := (&argoTool{}).files(Item{Addon: "monitoring", chart: c})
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
	_, _, err = chartOf(&addon.Def{Name: "x", HelmChart: "prometheus-community/x"}, HelmReleaseInfo{Version: "1", Config: map[string]any{"db": map[string]any{"password": "p"}}}, repos)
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
	got, err := appliedFile(o, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := "kind: Deployment\nmetadata:\n  name: a\nspec:\n  replicas: 1\n  template:\n    spec:\n      containers:\n      - image: a:2\n        name: a\n"; got != want {
		t.Errorf("%s", got)
	}
	o.SetAnnotations(nil) // as Argo CD leaves it
	if again, err := appliedFile(o, got); err != nil || again != got {
		t.Errorf("%v %s", err, again)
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

// What one tool has written down, the other one can take over.
func TestBothToolsReadEachOther(t *testing.T) {
	c := &chartState{chart: "homepage", version: "2.1.0", source: "https://charts.example", stamp: "3-99", values: map[string]any{"title": "Zuhause", "replicas": int64(1)}}
	it := Item{Addon: "homepage", Namespace: "homepage", Release: "homepage", chart: c}
	e := &engine{d: Deps{Ignore: func(string) []Ignored { return []Ignored{{Kind: "ConfigMap", Path: "/data/services.yaml"}} }}}
	for _, tl := range []tool{&argoTool{e}, &fluxTool{e}} {
		files, err := tl.files(it)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := readChart(files)
		if !ok || got.chart != c.chart || got.version != c.version || got.source != c.source || got.stamp != c.stamp || !equal(got.values, c.values) {
			t.Errorf("%s: %+v", tl.title(), got)
		}
		if tl.addon() == "flux" && !strings.Contains(files[releaseFile], "/data/services.yaml") {
			t.Error(files[releaseFile])
		}
	}
}

func TestFluxLeavesReplicasAlone(t *testing.T) {
	in := "kind: Deployment\nspec:\n  paused: false\n  replicas: 1\n"
	rules := []Ignored{{Group: "apps", Kind: "Deployment", Path: "/spec/replicas"}}
	if got, err := without(in, rules); err != nil || got != "kind: Deployment\nspec:\n  paused: false\n" {
		t.Error(got, err)
	}
	in = "kind: Service # a comment\n"
	if got, _ := without(in, rules); got != in {
		t.Error(got)
	}
}

func TestFluxState(t *testing.T) {
	app := func(rev, ready string, paused bool) unstructured.Unstructured {
		k := kustomization(Item{Addon: "homepage"}, paused)
		if k.Object["spec"].(map[string]any)["prune"] != false {
			t.Error("Flux would delete something")
		}
		k.Object["status"] = map[string]any{"lastAppliedRevision": rev, "conditions": []any{map[string]any{"type": "Ready", "status": ready, "message": "why"}}}
		return *k
	}
	for _, c := range []struct {
		rev, ready string
		paused     bool
		want       AppState
	}{
		{"b", "True", false, AppState{Sync: "Synced", Health: "Healthy", Auto: true}},
		{"a", "Unknown", false, AppState{Sync: "OutOfSync", Health: "Progressing", Auto: true}},
		{"", "False", true, AppState{Sync: "Unknown", Health: "Degraded", Message: "why"}},
	} {
		c.want.Addon, c.want.Group, c.want.MayFollow = "homepage", Apps, true
		if got := fluxState("homepage", app(c.rev, c.ready, c.paused), "b"); fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("got %+v, want %+v", got, c.want)
		}
	}
}

// An update may renew what proxkube wrote, and nothing that somebody changed.
func TestSplit(t *testing.T) {
	was := map[string]any{"title": "a", "links": []any{"x"}, "web": map[string]any{"host": "h", "tls": true}, "gone": 1}
	now := map[string]any{"title": "mine", "links": []any{"x"}, "web": map[string]any{"host": "h", "tls": false}, "new": 2}
	same, changed := split(was, now)
	if got, want := fmt.Sprint(same, changed), "map[links:[x] web:map[host:h]] map[new:2 title:mine web:map[tls:false]]"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
