package gitops

// argo.go – what Argo CD gets: one application for every add-on, in one of two
// projects, and an access to the repository that can only read.

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
)

const (
	argoNS     = "argocd"
	projApps   = "proxkube-apps"
	projBase   = "proxkube-base"
	repoSecret = "proxkube-gitops-repo"
	managedBy  = "app.kubernetes.io/managed-by"
	ours       = "proxkube-gitops"
	inCluster  = "https://kubernetes.default.svc"
	// pausedNote is on an app that follows Git but waits at the moment.
	pausedNote = "proxkube.dev/paused"
)

var (
	appsGVR     = schema.GroupVersionResource{Group: "argoproj.io", Version: "v1alpha1", Resource: "applications"}
	projectsGVR = schema.GroupVersionResource{Group: "argoproj.io", Version: "v1alpha1", Resource: "appprojects"}
)

func appName(addon string) string { return "proxkube-" + addon }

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
	return object("Application", appName(it.Addon), map[string]any{
		"project": project, "source": source,
		"destination":       map[string]any{"server": inCluster, "namespace": it.Namespace},
		"syncPolicy":        sync,
		"ignoreDifferences": ignore,
	})
}

// leaveAlone are differences that do not count: passwords, which are not in
// Git, and volumes, whose size cannot be taken back.
func leaveAlone(more []any) []any {
	return append([]any{
		map[string]any{"group": "", "kind": "Secret", "jqPathExpressions": []any{".data", ".stringData"}},
		map[string]any{"group": "", "kind": "PersistentVolumeClaim", "jqPathExpressions": []any{".spec"}},
	}, more...)
}

func (e *engine) upsert(ctx context.Context, gvr schema.GroupVersionResource, o *unstructured.Unstructured) error {
	c := e.dyn.Resource(gvr).Namespace(argoNS)
	have, err := c.Get(ctx, o.GetName(), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = c.Create(ctx, o, metav1.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	if have.GetLabels()[managedBy] != ours {
		return fmt.Errorf("there is a %s %s already that is not from proxkube", o.GetKind(), o.GetName())
	}
	o.SetResourceVersion(have.GetResourceVersion())
	_, err = c.Update(ctx, o, metav1.UpdateOptions{})
	return err
}

func (e *engine) ourApps(ctx context.Context) (map[string]unstructured.Unstructured, error) {
	list, err := e.dyn.Resource(appsGVR).Namespace(argoNS).List(ctx, metav1.ListOptions{LabelSelector: managedBy + "=" + ours})
	if apierrors.IsNotFound(err) { // Argo CD is not installed
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string]unstructured.Unstructured{}
	for _, o := range list.Items {
		if name := o.GetName(); len(name) > len("proxkube-") {
			out[name[len("proxkube-"):]] = o
		}
	}
	return out, nil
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

func (e *engine) patchApp(ctx context.Context, addon string, patch map[string]any) error {
	b, err := json.Marshal(patch)
	if err != nil {
		return err
	}
	_, err = e.dyn.Resource(appsGVR).Namespace(argoNS).Patch(ctx, appName(addon), types.MergePatchType, b, metav1.PatchOptions{})
	return err
}

// setAuto pauses an app or lets it follow Git again.
func (e *engine) setAuto(ctx context.Context, addon string, on bool) error {
	var auto, note any = nil, "true" // null removes a field in a merge patch
	if on {
		auto, note = automated(), nil
	}
	return e.patchApp(ctx, addon, map[string]any{
		"metadata": map[string]any{"annotations": map[string]any{pausedNote: note}},
		"spec":     map[string]any{"syncPolicy": map[string]any{"automated": auto}},
	})
}

// look makes Argo CD compare at once instead of within three minutes.
func (e *engine) look(ctx context.Context, addon string) error {
	return e.patchApp(ctx, addon, map[string]any{"metadata": map[string]any{"annotations": map[string]any{"argocd.argoproj.io/refresh": "hard"}}})
}
