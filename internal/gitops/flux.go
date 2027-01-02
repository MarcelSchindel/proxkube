package gitops

// flux.go – GitOps with Flux: a Kustomization for every app that follows Git. An
// add-on with a chart has a HelmRelease in its directory.
//
// Flux knows no "compare only". What the cluster stands on therefore gets no
// object at all, and proxkube compares it.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/yaml"
)

const (
	fluxNS      = "flux-system"
	fluxSource  = "proxkube-cluster"
	releaseFile = "release.yaml"
	// comparedNote lists the add-ons that are compared only.
	comparedNote = "proxkube.dev/compared"
)

var (
	sourcesGVR  = schema.GroupVersionResource{Group: "source.toolkit.fluxcd.io", Version: "v1", Resource: "gitrepositories"}
	kustomizGVR = schema.GroupVersionResource{Group: "kustomize.toolkit.fluxcd.io", Version: "v1", Resource: "kustomizations"}
	releasesGVR = schema.GroupVersionResource{Group: "helm.toolkit.fluxcd.io", Version: "v2", Resource: "helmreleases"}
)

type fluxTool struct{ e *engine }

func (*fluxTool) addon() string { return "flux" }
func (*fluxTool) ns() string    { return fluxNS }
func (*fluxTool) title() string { return "Flux" }

func (*fluxTool) access(token string) (ns string, data, labels map[string]string) {
	return fluxNS, map[string]string{"username": reader, "password": token}, nil
}

func fluxObject(gvr schema.GroupVersionResource, kind, name string, spec map[string]any) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": gvr.Group + "/" + gvr.Version, "kind": kind,
		"metadata": map[string]any{"name": name, "namespace": fluxNS, "labels": map[string]any{managedBy: ours}},
		"spec":     spec,
	}}
}

// files: the chart as Flux wants it, with version and values in one file.
func (t *fluxTool) files(it Item) (map[string]string, error) {
	ignored := t.e.d.Ignore(it.Addon)
	if it.chart == nil {
		out := map[string]string{}
		for name, text := range it.objects {
			cut, err := without(text, ignored)
			if err != nil {
				return nil, err
			}
			out[name] = cut
		}
		return out, nil
	}
	c, name := it.chart, objName(it.Addon)
	repoSpec := map[string]any{"interval": "12h", "url": c.source}
	if strings.HasPrefix(c.source, "oci://") {
		repoSpec["type"] = "oci"
	}
	source := fluxObject(schema.GroupVersionResource{Group: sourcesGVR.Group, Version: "v1"}, "HelmRepository", name, repoSpec)
	drift := map[string]any{"mode": "enabled"}
	rules := make([]any, len(ignored))
	for i, g := range ignored {
		target := map[string]any{"kind": g.Kind}
		if g.Group != "" {
			target["group"] = g.Group
		}
		rules[i] = map[string]any{"paths": []any{g.Path}, "target": target}
	}
	if len(rules) > 0 {
		drift["ignore"] = rules
	}
	release := fluxObject(releasesGVR, "HelmRelease", name, map[string]any{
		"interval": "5m", "timeout": "10m", "releaseName": it.Release, "targetNamespace": it.Namespace, "storageNamespace": it.Namespace,
		"chart": map[string]any{"spec": map[string]any{"chart": c.chart, "version": c.version,
			"sourceRef": map[string]any{"kind": "HelmRepository", "name": name}}},
		"driftDetection": drift,
		"values":         c.values,
	})
	release.SetAnnotations(map[string]string{stampNote: c.stamp})
	a, err := yaml.Marshal(source.Object)
	if err != nil {
		return nil, err
	}
	b, err := yaml.Marshal(release.Object)
	return map[string]string{releaseFile: string(a) + "---\n" + string(b)}, err
}

func readRelease(content string) (c chartState, ok bool) {
	for _, doc := range bytes.Split([]byte(content), []byte("\n---\n")) {
		o := map[string]any{}
		if yaml.Unmarshal(doc, &o) != nil {
			return c, false
		}
		switch o["kind"] {
		case "HelmRepository":
			c.source = text(o, "spec", "url")
		case "HelmRelease":
			c.chart, c.version = text(o, "spec", "chart", "spec", "chart"), text(o, "spec", "chart", "spec", "version")
			c.stamp = text(o, "metadata", "annotations", stampNote)
			c.values, _, _ = unstructured.NestedMap(o, "spec", "values")
			ok = true
		}
	}
	return c, ok
}

// without takes fields out that others may change. Flux would write them back.
func without(content string, ignored []Ignored) (string, error) {
	o := map[string]any{}
	if err := yaml.Unmarshal([]byte(content), &o); err != nil {
		return "", err
	}
	cut := false
	for _, i := range ignored {
		if o["kind"] == i.Kind {
			unstructured.RemoveNestedField(o, strings.Split(strings.TrimPrefix(i.Path, "/"), "/")...)
			cut = true
		}
	}
	if !cut {
		return content, nil
	}
	b, err := yaml.Marshal(o)
	return string(b), err
}

func (t *fluxTool) prepare(ctx context.Context, items []Item) error {
	o := fluxObject(sourcesGVR, "GitRepository", fluxSource, map[string]any{
		"interval": "1m", "url": RepoURL, "ref": map[string]any{"branch": branch}, "secretRef": map[string]any{"name": repoSecret},
	})
	var compared []string
	for _, it := range items {
		if it.Group == Base {
			compared = append(compared, it.Addon)
		}
	}
	o.SetAnnotations(map[string]string{comparedNote: strings.Join(compared, ",")})
	return t.e.upsert(ctx, sourcesGVR, o)
}

func kustomization(it Item, paused bool) *unstructured.Unstructured {
	return fluxObject(kustomizGVR, "Kustomization", objName(it.Addon), map[string]any{
		"interval": "3m", "timeout": "5m", "retryInterval": "1m", "path": "./" + it.Addon, "wait": true, "suspend": paused,
		"prune": false, "deletionPolicy": "Orphan", // nothing is ever deleted
		"sourceRef": map[string]any{"kind": "GitRepository", "name": fluxSource},
	})
}

func (t *fluxTool) put(ctx context.Context, it Item, paused bool) error {
	if it.Group == Base {
		return t.letGo(ctx, it.Addon)
	}
	if err := t.e.upsert(ctx, kustomizGVR, kustomization(it, paused)); err != nil {
		return err
	}
	return t.suspendRelease(ctx, it.Addon, paused)
}

func (t *fluxTool) suspendRelease(ctx context.Context, name string, on bool) error {
	err := t.e.patch(ctx, releasesGVR, fluxNS, name, map[string]any{"spec": map[string]any{"suspend": on}})
	if apierrors.IsNotFound(err) { // no chart, or not there yet
		return nil
	}
	return err
}

func (t *fluxTool) source(ctx context.Context) (*unstructured.Unstructured, error) {
	o, err := t.e.dyn.Resource(sourcesGVR).Namespace(fluxNS).Get(ctx, fluxSource, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	return o, err
}

func comparedOnly(source *unstructured.Unstructured) []string {
	return strings.FieldsFunc(source.GetAnnotations()[comparedNote], func(r rune) bool { return r == ',' })
}

func (t *fluxTool) list(ctx context.Context) (map[string]AppState, error) {
	out := map[string]AppState{}
	source, err := t.source(ctx)
	if err != nil || source == nil {
		return out, err
	}
	apps, err := t.e.ourObjects(ctx, kustomizGVR, fluxNS)
	if err != nil {
		return nil, err
	}
	for _, name := range comparedOnly(source) {
		out[name] = AppState{Addon: name, Group: Base, MayFollow: MayFollow(name)}
	}
	head := text(source.Object, "status", "artifact", "revision")
	broken := ""
	if status, msg := ready(source.Object); status == "False" {
		broken = msg
	}
	for name, app := range apps {
		s := fluxState(name, app, head)
		if s.Message == "" {
			s.Message = broken
		}
		out[name] = s
	}
	return out, nil
}

func ready(o map[string]any) (status, message string) {
	conds, _, _ := unstructured.NestedSlice(o, "status", "conditions")
	for _, c := range conds {
		if m, ok := c.(map[string]any); ok && m["type"] == "Ready" {
			return fmt.Sprint(m["status"]), fmt.Sprint(m["message"])
		}
	}
	return "", ""
}

func fluxState(name string, app unstructured.Unstructured, head string) AppState {
	paused, _, _ := unstructured.NestedBool(app.Object, "spec", "suspend")
	s := AppState{Addon: name, Group: Apps, Auto: !paused, MayFollow: true}
	done := text(app.Object, "status", "lastAppliedRevision")
	switch {
	case done == "":
	case done == head:
		s.Sync = "Synced"
	default:
		s.Sync = "OutOfSync"
	}
	status, msg := ready(app.Object)
	switch status {
	case "True":
		s.Health = "Healthy"
	case "False":
		s.Health, s.Message = "Degraded", msg
		if s.Sync == "" {
			s.Sync = "Unknown"
		}
	case "Unknown":
		s.Health = "Progressing"
	}
	return s
}

func (t *fluxTool) pause(ctx context.Context, name string, on bool) error {
	if err := t.e.patch(ctx, kustomizGVR, fluxNS, name, map[string]any{"spec": map[string]any{"suspend": on}}); err != nil {
		return err
	}
	return t.suspendRelease(ctx, name, on)
}

func (t *fluxTool) look(ctx context.Context, name string) error {
	now := map[string]any{"metadata": map[string]any{"annotations": map[string]any{"reconcile.fluxcd.io/requestedAt": time.Now().Format(time.RFC3339Nano)}}}
	b, err := json.Marshal(now)
	if err != nil {
		return err
	}
	_, err = t.e.dyn.Resource(sourcesGVR).Namespace(fluxNS).Patch(ctx, fluxSource, "application/merge-patch+json", b, metav1.PatchOptions{})
	for _, gvr := range []schema.GroupVersionResource{kustomizGVR, releasesGVR} {
		if bad := t.e.patch(ctx, gvr, fluxNS, name, now); !apierrors.IsNotFound(bad) {
			err = errors.Join(err, bad)
		}
	}
	return err
}

// letGo deletes the objects of Flux for an app. A HelmRelease would take the app
// with it, unless it is suspended.
func (t *fluxTool) letGo(ctx context.Context, name string) error {
	if err := t.pause(ctx, name, true); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	if err := t.e.remove(ctx, kustomizGVR, fluxNS, objName(name)); err != nil {
		return err
	}
	if err := t.suspendRelease(ctx, name, true); err != nil {
		return err
	}
	o, err := t.e.dyn.Resource(releasesGVR).Namespace(fluxNS).Get(ctx, objName(name), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if off, _, _ := unstructured.NestedBool(o.Object, "spec", "suspend"); !off {
		return fmt.Errorf("the HelmRelease of %s is active again, so it was not deleted: that would remove the app", name)
	}
	if err := t.e.remove(ctx, releasesGVR, fluxNS, objName(name)); err != nil {
		return err
	}
	return t.e.remove(ctx, schema.GroupVersionResource{Group: sourcesGVR.Group, Version: "v1", Resource: "helmrepositories"}, fluxNS, objName(name))
}

func (t *fluxTool) drop(ctx context.Context, name string) error {
	if err := t.letGo(ctx, name); err != nil {
		return err
	}
	source, err := t.source(ctx)
	if err != nil || source == nil {
		return err
	}
	rest := slices.DeleteFunc(comparedOnly(source), func(s string) bool { return s == name })
	b, err := json.Marshal(map[string]any{"metadata": map[string]any{"annotations": map[string]any{comparedNote: strings.Join(rest, ",")}}})
	if err != nil {
		return err
	}
	_, err = t.e.dyn.Resource(sourcesGVR).Namespace(fluxNS).Patch(ctx, fluxSource, "application/merge-patch+json", b, metav1.PatchOptions{})
	return err
}

func (t *fluxTool) end(ctx context.Context) error {
	return t.e.remove(ctx, sourcesGVR, fluxNS, fluxSource)
}
