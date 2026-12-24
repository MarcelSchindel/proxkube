package postinstall

import (
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestStorageNodeCountSkipsTaintedControlPlanes(t *testing.T) {
	cp := unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{
		"taints": []any{map[string]any{"key": "node-role.kubernetes.io/control-plane", "effect": "NoSchedule"}},
	}}}
	worker := unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{}}}
	soft := unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{
		"taints": []any{map[string]any{"key": "x", "effect": "PreferNoSchedule"}},
	}}}
	if got := storageNodeCount([]unstructured.Unstructured{cp, cp, cp, worker, worker, soft}); got != 3 {
		t.Errorf("storageNodeCount = %d, want 3", got)
	}
}
