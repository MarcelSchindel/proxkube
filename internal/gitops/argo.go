package gitops

// argo.go – what Argo CD gets: one application for every add-on, in one of two
// projects, and an access to the repository that can only read.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/yaml"
)

const (
	argoNS     = "argocd"
	projApps   = "proxkube-apps"
	projBase   = "proxkube-base"
	repoSecret = "proxkube-gitops-repo"
	managedBy  = "app.kubernetes.io/managed-by"
	ours       = "proxkube-gitops"
	inCluster  = "https://kubernetes.default.svc"
)

var (
	appsGVR     = schema.GroupVersionResource{Group: "argoproj.io", Version: "v1alpha1", Resource: "applications"}
	projectsGVR = schema.GroupVersionResource{Group: "argoproj.io", Version: "v1alpha1", Resource: "appprojects"}
)

func objName(addon string) string { return "proxkube-" + addon }

func object(kind, name string, spec map[string]any) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "argoproj.io/v1alpha1", "kind": kind,
		"metadata": map[string]any{"name": name, "namespace": argoNS, "labels": map[string]any{managedBy: ours}},
		"spec":     spec,
	}}
}

// projects separate what follows Git from what is compared only. In the second
// one a window that never opens keeps everybody from changing something, also
// with the button in Argo CD.
func projects(items []Item) []*unstructured.Unstructured {
	where := map[string]bool{"kube-system": true} // monitoring watches the system from there
	for _, it := range items {
		if it.Group == Apps {
			where[it.Namespace] = true
		}
	}
	names := make([]string, 0, len(where))
	for ns := range where {
		names = append(names, ns)
	}
	sort.Strings(names)
	dest := make([]any, len(names))
	for i, ns := range names {
		dest[i] = map[string]any{"server": inCluster, "namespace": ns}
	}
	all := []any{map[string]any{"group": "*", "kind": "*"}}
	return []*unstructured.Unstructured{
		object("AppProject", projApps, map[string]any{
			"description": "Apps that follow Git by themselves", "sourceRepos": []any{RepoURL}, "destinations": dest, "clusterResourceWhitelist": all,
		}),
		object("AppProject", projBase, map[string]any{
			"description": "What the cluster stands on: compared with Git, never changed by Argo CD", "sourceRepos": []any{RepoURL},
			"destinations": []any{map[string]any{"server": inCluster, "namespace": "*"}}, "clusterResourceWhitelist": all,
			"syncWindows": []any{map[string]any{"kind": "deny", "schedule": "* * * * *", "duration": "24h", "applications": []any{"*"}, "manualSync": false}},
		}),
	}
}

// automated: what differs is set right again, but nothing is ever deleted.
func automated() map[string]any { return map[string]any{"prune": false, "selfHeal": true} }

func application(it Item, ignore []any) *unstructured.Unstructured {
	source := map[string]any{"repoURL": RepoURL, "targetRevision": branch, "path": it.Addon}
	if it.Release != "" {
		source["helm"] = map[string]any{"releaseName": it.Release}
	}
	project, sync := projBase, map[string]any{"syncOptions": []any{"ServerSideApply=true", "RespectIgnoreDifferences=true"}}
	if it.Group == Apps {
		project = projApps
		sync["automated"] = automated()
		sync["retry"] = map[string]any{"limit": int64(3)}
	}
	return object("Application", objName(it.Addon), map[string]any{
		"project": project, "source": source,
		"destination":       map[string]any{"server": inCluster, "namespace": it.Namespace},
		"syncPolicy":        sync,
		"ignoreDifferences": ignore,
	})
}

// leaveAlone are differences that do not count: passwords, which are not in
// Git, volumes, whose size cannot be taken back, and the mark of Argo CD, which
// what is compared only never gets.
func leaveAlone(more []Ignored) []any {
	out := make([]any, 0, 3+len(more))
	out = append(out,
		map[string]any{"group": "*", "kind": "*", "jqPathExpressions": []any{`.metadata.annotations["argocd.argoproj.io/tracking-id"]`}},
		map[string]any{"group": "", "kind": "Secret", "jqPathExpressions": []any{".data", ".stringData"}},
		map[string]any{"group": "", "kind": "PersistentVolumeClaim", "jqPathExpressions": []any{".spec"}},
	)
	for _, i := range more {
		out = append(out, map[string]any{"group": i.Group, "kind": i.Kind, "jsonPointers": []any{i.Path}})
	}
	return out
}

// argoTool is GitOps with Argo CD.
type argoTool struct{ e *engine }

func (*argoTool) addon() string { return "argocd" }
func (*argoTool) ns() string    { return argoNS }
func (*argoTool) title() string { return "Argo CD" }

func (*argoTool) access(token string) (ns string, data, labels map[string]string) {
	return argoNS, map[string]string{"type": "git", "url": RepoURL, "username": reader, "password": token, "forceHttpBasicAuth": "true"},
		map[string]string{"argocd.argoproj.io/secret-type": "repository"}
}

// files: a chart of our own that needs the real one, so that the version stands
// in Git too.
func (*argoTool) files(it Item) (map[string]string, error) {
	if it.chart == nil {
		return it.objects, nil
	}
	c := it.chart
	meta, err := yaml.Marshal(map[string]any{
		"apiVersion": "v2", "name": it.Addon, "version": "1.0.0", "description": "Written by proxkube. The version of the chart stands below.",
		"annotations":  map[string]any{stampNote: c.stamp},
		"dependencies": []any{map[string]any{"name": c.chart, "version": c.version, "repository": c.source}},
	})
	if err != nil {
		return nil, err
	}
	body, err := yaml.Marshal(map[string]any{c.chart: c.values})
	return map[string]string{"Chart.yaml": string(meta), "values.yaml": string(body)}, err
}

func (t *argoTool) prepare(ctx context.Context, items []Item) error {
	for _, p := range projects(items) {
		if err := t.e.upsert(ctx, projectsGVR, p); err != nil {
			return err
		}
	}
	return nil
}

func (t *argoTool) put(ctx context.Context, it Item, paused bool) error {
	app := application(it, leaveAlone(t.e.d.Ignore(it.Addon)))
	if paused {
		unstructured.RemoveNestedField(app.Object, "spec", "syncPolicy", "automated")
	}
	return t.e.upsert(ctx, appsGVR, app)
}

func (t *argoTool) list(ctx context.Context) (map[string]AppState, error) {
	apps, err := t.e.ourObjects(ctx, appsGVR, argoNS)
	out := map[string]AppState{}
	for name, app := range apps {
		out[name] = argoState(name, app)
	}
	return out, err
}

func argoState(name string, app unstructured.Unstructured) AppState {
	s := AppState{Addon: name, Group: groupOf(app), Auto: isAuto(app), MayFollow: MayFollow(name),
		Sync: text(app.Object, "status", "sync", "status"), Health: text(app.Object, "status", "health", "status")}
	conds, _, _ := unstructured.NestedSlice(app.Object, "status", "conditions")
	for _, c := range conds {
		if m, ok := c.(map[string]any); ok && strings.HasSuffix(fmt.Sprint(m["type"]), "Error") {
			s.Message = fmt.Sprint(m["message"])
		}
	}
	if s.Message == "" && s.Group == Apps {
		if p := text(app.Object, "status", "operationState", "phase"); p == "Failed" || p == "Error" {
			s.Message = text(app.Object, "status", "operationState", "message")
		}
	}
	res, _, _ := unstructured.NestedSlice(app.Object, "status", "resources")
	for _, r := range res {
		if m, ok := r.(map[string]any); ok && m["status"] == "OutOfSync" {
			s.Differs = append(s.Differs, fmt.Sprint(m["kind"], "/", m["name"]))
		}
	}
	return s
}

func (t *argoTool) pause(ctx context.Context, name string, on bool) error {
	var auto any = automated()
	if on {
		auto = nil // null removes a field in a merge patch
	}
	return t.e.patch(ctx, appsGVR, argoNS, name, map[string]any{"spec": map[string]any{"syncPolicy": map[string]any{"automated": auto}}})
}

// look makes Argo CD compare at once instead of within three minutes.
func (t *argoTool) look(ctx context.Context, name string) error {
	return t.e.patch(ctx, appsGVR, argoNS, name, map[string]any{"metadata": map[string]any{"annotations": map[string]any{"argocd.argoproj.io/refresh": "hard"}}})
}

func (t *argoTool) drop(ctx context.Context, name string) error {
	// a finalizer would delete the app itself
	if err := t.e.patch(ctx, appsGVR, argoNS, name, map[string]any{"metadata": map[string]any{"finalizers": nil}}); err != nil {
		return err
	}
	return t.e.remove(ctx, appsGVR, argoNS, objName(name))
}

func (t *argoTool) end(ctx context.Context) error {
	return errors.Join(t.e.remove(ctx, projectsGVR, argoNS, projApps), t.e.remove(ctx, projectsGVR, argoNS, projBase))
}

func groupOf(app unstructured.Unstructured) Group {
	if p, _, _ := unstructured.NestedString(app.Object, "spec", "project"); p == projApps {
		return Apps
	}
	return Base
}

func isAuto(app unstructured.Unstructured) bool {
	_, on, _ := unstructured.NestedMap(app.Object, "spec", "syncPolicy", "automated")
	return on
}

// patch changes an object of an add-on.
func (e *engine) patch(ctx context.Context, gvr schema.GroupVersionResource, ns, name string, patch map[string]any) error {
	b, err := json.Marshal(patch)
	if err != nil {
		return err
	}
	_, err = e.dyn.Resource(gvr).Namespace(ns).Patch(ctx, objName(name), types.MergePatchType, b, metav1.PatchOptions{})
	return err
}
