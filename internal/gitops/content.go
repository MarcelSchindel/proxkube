package gitops

// content.go – what stands in Git for an add-on: its chart with version and
// values, or the objects proxkube has applied.

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/yaml"

	"github.com/MarcelSchindel/proxkube/internal/addon"
)

// Item is an add-on and what would be written for it.
type Item struct {
	Addon     string            `json:"addon"`
	Group     Group             `json:"group"`
	Why       string            `json:"why,omitempty"` // why it is outside
	Files     map[string]string `json:"-"`
	Release   string            `json:"-"`
	Namespace string            `json:"-"`
	Changes   int               `json:"changes"` // files that differ from Git
	refs      []secretRef
}

// secretRef is a password that leaves the values: it goes into a Secret, and
// the values name that.
type secretRef struct {
	namespace, secret string
	data              map[string]string
}

// takeOut replaces the passwords of charts that can read them from a Secret.
func takeOut(name string, v map[string]any) []secretRef {
	if name != "monitoring" {
		return nil
	}
	g, _ := v["grafana"].(map[string]any)
	pw, _ := g["adminPassword"].(string)
	if pw == "" {
		return nil
	}
	user, _ := g["adminUser"].(string)
	if user == "" {
		user = "admin"
	}
	delete(g, "adminPassword")
	delete(g, "adminUser")
	g["admin"] = map[string]any{"existingSecret": "grafana-admin", "userKey": "admin-user", "passwordKey": "admin-password"}
	return []secretRef{{namespace: "monitoring", secret: "grafana-admin", data: map[string]string{"admin-user": user, "admin-password": pw}}}
}

// chartFiles are the files of an add-on with a chart: a chart of our own that
// needs the real one, so that the version stands in Git too.
func chartFiles(d *addon.Def, info HelmReleaseInfo, repos map[string]string) (map[string]string, []secretRef, error) {
	chart, source := chartSource(d.HelmChart, repos)
	if source == "" || info.Version == "" {
		return nil, nil, fmt.Errorf("its chart has no known address")
	}
	if info.Chart != "" {
		chart = info.Chart
	}
	vals := deepCopy(info.Config)
	refs := takeOut(d.Name, vals)
	if bad := findSecrets(vals); len(bad) > 0 {
		return nil, nil, fmt.Errorf("its chart wants passwords in the values (%s)", short(bad))
	}
	meta, err := yaml.Marshal(map[string]any{
		"apiVersion": "v2", "name": d.Name, "version": "1.0.0", "description": "Written by proxkube. The version of the chart stands below.",
		"dependencies": []any{map[string]any{"name": chart, "version": info.Version, "repository": source}},
	})
	if err != nil {
		return nil, nil, err
	}
	body, err := yaml.Marshal(map[string]any{chart: vals})
	if err != nil {
		return nil, nil, err
	}
	return map[string]string{"Chart.yaml": string(meta), "values.yaml": string(body)}, refs, nil
}

func short(list []string) string {
	if len(list) > 2 {
		return strings.Join(list[:2], ", ") + ", …"
	}
	return strings.Join(list, ", ")
}

func chartSource(ref string, repos map[string]string) (chart, source string) {
	i := strings.LastIndex(ref, "/")
	if i < 0 {
		return ref, ""
	}
	if strings.HasPrefix(ref, "oci://") {
		return ref[i+1:], ref[:i]
	}
	return ref[i+1:], repos[ref[:i]]
}

func deepCopy(m map[string]any) map[string]any {
	b, err := json.Marshal(m)
	out := map[string]any{}
	if err == nil {
		err = json.Unmarshal(b, &out)
	}
	if err != nil || out == nil {
		return map[string]any{}
	}
	return out
}

// ── add-ons without a chart ───────────────────────────────────────────────────

const lastApplied = "kubectl.kubernetes.io/last-applied-configuration"

// applied are the kinds proxkube applies. Not among them: Secret, Namespace and
// the network rules, they are none of Argo CD's business.
var applied = []schema.GroupVersionResource{
	{Version: "v1", Resource: "persistentvolumeclaims"}, {Version: "v1", Resource: "services"}, {Version: "v1", Resource: "configmaps"},
	{Group: "apps", Version: "v1", Resource: "deployments"}, {Group: "apps", Version: "v1", Resource: "statefulsets"}, {Group: "apps", Version: "v1", Resource: "daemonsets"},
	{Group: "batch", Version: "v1", Resource: "cronjobs"}, {Group: "networking.k8s.io", Version: "v1", Resource: "ingresses"},
}

// appliedFiles are the objects in a namespace as proxkube applied them, with
// the values they have now.
func appliedFiles(ctx context.Context, dc dynamic.Interface, d *addon.Def) (map[string]string, error) {
	out := map[string]string{}
	for _, gvr := range applied {
		list, err := dc.Resource(gvr).Namespace(d.Namespace).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil, err
		}
		for _, o := range list.Items {
			if d.Namespace == "kube-system" && o.GetName() != d.Name { // shared with others
				continue
			}
			text, err := appliedFile(o)
			if err != nil {
				return nil, err
			}
			if text != "" {
				out[strings.ToLower(o.GetKind())+"-"+o.GetName()+".yaml"] = text
			}
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("proxkube has nothing to compare for it")
	}
	return out, nil
}

func appliedFile(o unstructured.Unstructured) (string, error) {
	note := o.GetAnnotations()[lastApplied]
	if note == "" {
		return "", nil
	}
	was := map[string]any{}
	if err := json.Unmarshal([]byte(note), &was); err != nil {
		return "", err
	}
	now, _ := overlay(was, o.Object).(map[string]any)
	if meta, ok := now["metadata"].(map[string]any); ok {
		if a, ok := meta["annotations"].(map[string]any); ok && len(a) == 0 {
			delete(meta, "annotations")
		}
	}
	b, err := yaml.Marshal(now)
	return string(b), err
}

// overlay returns what stands in was, with the values from now: something may
// have been changed in the cluster since, such as the version of an app.
func overlay(was, now any) any {
	switch w := was.(type) {
	case map[string]any:
		n, ok := now.(map[string]any)
		if !ok {
			return was
		}
		out := make(map[string]any, len(w))
		for k, v := range w {
			if cur, ok := n[k]; ok {
				v = overlay(v, cur)
			}
			out[k] = v
		}
		return out
	case []any:
		n, ok := now.([]any)
		if !ok {
			return was
		}
		return overlayList(w, n)
	}
	return now
}

func overlayList(was, now []any) []any {
	out := make([]any, len(was))
	byName := map[any]any{}
	for _, c := range now {
		if m, ok := c.(map[string]any); ok && m["name"] != nil {
			byName[m["name"]] = c
		}
	}
	for i, c := range was {
		out[i] = c
		if m, ok := c.(map[string]any); ok && m["name"] != nil {
			if cur, ok := byName[m["name"]]; ok {
				out[i] = overlay(c, cur)
			}
		} else if len(was) == len(now) {
			out[i] = overlay(c, now[i])
		}
	}
	return out
}

// ── all of them ───────────────────────────────────────────────────────────────

func passwords(ctx context.Context, c kubernetes.Interface) (known, error) {
	list, err := c.CoreV1().Secrets("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	k := known{}
	for _, s := range list.Items {
		if s.Type == corev1.SecretTypeTLS || strings.HasPrefix(string(s.Type), "helm.sh/") || s.Type == corev1.SecretTypeServiceAccountToken {
			continue
		}
		for key, v := range s.Data {
			k.add(s.Namespace+"/"+s.Name, key, v)
		}
	}
	return k, nil
}

func outside(name, why string) Item { return Item{Addon: name, Group: Outside, Why: why} }

// collect finds out what every installed add-on would have in Git.
func (e *engine) collect(ctx context.Context) ([]Item, error) {
	rows, err := e.d.Installed(e.cfg)
	if err != nil {
		return nil, err
	}
	helm, err := LoadLatestHelmReleaseInfo(ctx, e.kube)
	if err != nil {
		return nil, err
	}
	pw, err := passwords(ctx, e.kube)
	if err != nil {
		return nil, err
	}
	var out []Item
	for _, r := range rows {
		if r.Status != "installed" {
			continue
		}
		out = append(out, e.item(ctx, r.Name, helm, pw))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Addon < out[j].Addon })
	return out, nil
}

func (e *engine) item(ctx context.Context, name string, helm map[string]HelmReleaseInfo, pw known) Item {
	d := addon.ByName(name)
	if why := notInGit[name]; why != "" || d == nil {
		return outside(name, why)
	}
	it := Item{Addon: name, Group: startGroup(name), Namespace: d.Namespace}
	var err error
	if d.HelmRelease != "" {
		it.Release, it.Namespace = d.HelmRelease, d.HelmNamespace
		info, ok := helm[d.HelmRelease+"|"+d.HelmNamespace]
		if !ok {
			return outside(name, "was not installed with its chart")
		}
		it.Files, it.refs, err = chartFiles(d, info, e.d.HelmRepos)
	} else {
		it.Files, err = appliedFiles(ctx, e.dyn, d)
	}
	if err != nil {
		return outside(name, err.Error())
	}
	for f, text := range it.Files {
		if where := pw.in(text); where != "" {
			return outside(name, fmt.Sprintf("a password would stand in %s (the one in %s)", f, where))
		}
	}
	return it
}
