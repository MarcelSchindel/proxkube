package gitops

// tool.go – what Argo CD and Flux have in common for proxkube. Both use the same
// repository and the same rules, they differ in their files and objects.

import (
	"context"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/yaml"
)

type tool interface {
	addon() string
	ns() string
	title() string
	// files are what an add-on has in Git for this tool.
	files(it Item) (map[string]string, error)
	// access is the Secret for the repository.
	access(token string) (ns string, data, labels map[string]string)
	// prepare makes what all add-ons share.
	prepare(ctx context.Context, items []Item) error
	put(ctx context.Context, it Item, paused bool) error
	list(ctx context.Context) (map[string]AppState, error)
	pause(ctx context.Context, name string, on bool) error
	look(ctx context.Context, name string) error
	// drop lets go of an add-on, which keeps running. end removes the rest.
	drop(ctx context.Context, name string) error
	end(ctx context.Context) error
}

// Ignored is a difference that is wanted: a field that others may change.
type Ignored struct {
	Group, Kind string
	Path        string // a JSON pointer
}

// chartState is an add-on with a chart, no matter which tool wrote it down.
type chartState struct {
	chart, version, source, stamp string
	values                        map[string]any
}

// stampNote says which state of Helm the files were written from. As long as Helm
// has done nothing since, what stands in Git is newer.
const stampNote = "proxkube.dev/release"

// readChart understands the files of both tools.
func readChart(files map[string]string) (c chartState, ok bool) {
	if text := files[releaseFile]; text != "" {
		return readRelease(text)
	}
	var meta struct {
		Annotations  map[string]string
		Dependencies []struct{ Name, Version, Repository string }
	}
	if yaml.Unmarshal([]byte(files["Chart.yaml"]), &meta) != nil || len(meta.Dependencies) != 1 {
		return c, false
	}
	d := meta.Dependencies[0]
	all := map[string]any{}
	if yaml.Unmarshal([]byte(files["values.yaml"]), &all) != nil {
		return c, false
	}
	c = chartState{chart: d.Name, version: d.Version, source: d.Repository, stamp: meta.Annotations[stampNote]}
	c.values, _ = all[d.Name].(map[string]any)
	return c, true
}

// pick finds the tool that is at work. If none is, it is the wanted one or the
// one that is installed.
func (e *engine) pick(ctx context.Context, want string) (on bool, err error) {
	argo, flux := &argoTool{e}, &fluxTool{e}
	var there []tool
	for _, t := range []tool{argo, flux} {
		apps, err := t.list(ctx)
		if err != nil {
			return false, err
		}
		if len(apps) > 0 {
			e.tool = t
			if want != "" && want != t.addon() {
				return true, fmt.Errorf("GitOps works with %s already. To change that, switch it off first: proxkube gitops off", t.title())
			}
			return true, nil
		}
		if _, err := e.kube.CoreV1().Namespaces().Get(ctx, t.ns(), metav1.GetOptions{}); err == nil {
			there = append(there, t)
		} else if !apierrors.IsNotFound(err) {
			return false, err
		}
	}
	for _, t := range there {
		if want == "" || want == t.addon() {
			e.tool = t
			return false, nil
		}
	}
	if want == "" {
		want = "argocd"
	}
	e.tool = map[string]tool{"argocd": argo, "flux": flux}[want]
	if e.tool == nil {
		return false, fmt.Errorf("%q is not one of argocd, flux", want)
	}
	return false, errMissing{e.tool}
}

type errMissing struct{ tool }

func (m errMissing) Error() string {
	return fmt.Sprintf("%s is not installed: proxkube addon install %s", m.title(), m.addon())
}

// upsert writes an object of ours, and never one that somebody else has made.
func (e *engine) upsert(ctx context.Context, gvr schema.GroupVersionResource, o *unstructured.Unstructured) error {
	c := e.dyn.Resource(gvr).Namespace(o.GetNamespace())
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
	o.SetFinalizers(have.GetFinalizers())
	_, err = c.Update(ctx, o, metav1.UpdateOptions{})
	return err
}

// ourObjects are the objects of a kind that are from proxkube, by add-on.
func (e *engine) ourObjects(ctx context.Context, gvr schema.GroupVersionResource, ns string) (map[string]unstructured.Unstructured, error) {
	list, err := e.dyn.Resource(gvr).Namespace(ns).List(ctx, metav1.ListOptions{LabelSelector: managedBy + "=" + ours})
	if apierrors.IsNotFound(err) { // the tool is not installed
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

func (e *engine) remove(ctx context.Context, gvr schema.GroupVersionResource, ns, name string) error {
	err := e.dyn.Resource(gvr).Namespace(ns).Delete(ctx, name, metav1.DeleteOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}
