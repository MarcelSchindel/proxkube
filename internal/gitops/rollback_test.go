package gitops

import (
	"context"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"
)

func TestArgoRollbackAndBack(t *testing.T) {
	app := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "argoproj.io/v1alpha1", "kind": "Application",
		"metadata": map[string]any{"name": "addon-traefik", "namespace": "argocd"},
		"spec":     map[string]any{"syncPolicy": map[string]any{"automated": map[string]any{"prune": true, "selfHeal": true}, "syncOptions": []any{"ServerSideApply=true"}}},
		"status": map[string]any{"history": []any{
			map[string]any{"id": int64(3), "revision": "aaa", "source": map[string]any{"chart": "traefik", "targetRevision": "43.0.0"}},
			map[string]any{"id": int64(4), "revision": "bbb", "source": map[string]any{"chart": "traefik", "targetRevision": "43.4.0"}},
		}},
	}}
	dc := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{argoAppsGVR: "ApplicationList"}, app)
	apps := dc.Resource(argoAppsGVR).Namespace("argocd")
	get := func() map[string]any {
		o, err := apps.Get(context.Background(), "addon-traefik", metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return o.Object
	}
	if err := argoRollback(apps, "addon-traefik", 9); err == nil {
		t.Error("an unknown entry was accepted")
	}
	if _, on, _ := unstructured.NestedMap(get(), "spec", "syncPolicy", "automated"); !on {
		t.Error("automated sync was paused although nothing was rolled back")
	}
	if err := argoRollback(apps, "addon-traefik", 3); err != nil {
		t.Fatal(err)
	}
	o := get()
	version, _, _ := unstructured.NestedString(o, "operation", "sync", "source", "targetRevision")
	revision, _, _ := unstructured.NestedString(o, "operation", "sync", "revision")
	if version != "43.0.0" || revision != "aaa" {
		t.Errorf("operation = %v", o["operation"])
	}
	if _, on, _ := unstructured.NestedMap(o, "spec", "syncPolicy", "automated"); on {
		t.Error("automated sync is still on and would undo the rollback")
	}
	if opts, _, _ := unstructured.NestedSlice(o, "spec", "syncPolicy", "syncOptions"); len(opts) != 1 {
		t.Error("the other sync settings got lost")
	}
	if err := argoAutoSync(context.Background(), apps, &unstructured.Unstructured{Object: o}, true); err != nil {
		t.Fatal(err)
	}
	if heal, _, _ := unstructured.NestedBool(get(), "spec", "syncPolicy", "automated", "selfHeal"); !heal {
		t.Error("the original sync policy was not restored")
	}
}
