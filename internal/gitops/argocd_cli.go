package gitops

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

// argoAppsGVR is the GroupVersionResource for ArgoCD Application CRs.
var argoAppsGVR = schema.GroupVersionResource{
	Group:    "argoproj.io",
	Version:  "v1alpha1",
	Resource: "applications",
}

// ArgoHistory is a single entry from an ArgoCD Application's status.history.
type ArgoHistory struct {
	ID         int64
	Revision   string
	DeployedAt time.Time
	Source     string
}

func argoDynamicClient(cfg core.Config) (dynamic.Interface, error) {
	restCfg, err := clientcmd.BuildConfigFromFlags("", cfg.KubeconfigPath)
	if err != nil {
		return nil, err
	}
	return dynamic.NewForConfig(restCfg)
}

// TriggerArgoSync triggers an immediate sync for the named ArgoCD Application
// by patching the .operation field — ArgoCD's controller picks it up within
// seconds without waiting for the normal 3-minute poll cycle.
func TriggerArgoSync(cfg core.Config, appName string) error {
	dc, err := argoDynamicClient(cfg)
	if err != nil {
		return err
	}
	patch := []byte(`{"operation":{"initiatedBy":{"username":"proxkube"},"sync":{"revision":"HEAD","prune":true,"syncOptions":["CreateNamespace=true","ServerSideApply=true","RespectIgnoreDifferences=true"]}}}`)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_, err = dc.Resource(argoAppsGVR).Namespace("argocd").
		Patch(ctx, appName, types.MergePatchType, patch, metav1.PatchOptions{})
	return err
}

// TriggerArgoSyncAll syncs all applications labelled managed-by=proxkube-gitops.
// Returns the number successfully triggered.
func TriggerArgoSyncAll(cfg core.Config) (int, error) {
	dc, err := argoDynamicClient(cfg)
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	list, err := dc.Resource(argoAppsGVR).Namespace("argocd").List(ctx, metav1.ListOptions{
		LabelSelector: "app.kubernetes.io/managed-by=proxkube-gitops",
	})
	cancel()
	if err != nil {
		return 0, err
	}
	count := 0
	for _, app := range list.Items {
		name := app.GetName()
		if err := TriggerArgoSync(cfg, name); err != nil {
			fmt.Printf("  warn: sync %s: %v\n", name, err)
			continue
		}
		count++
	}
	return count, nil
}

// argoAppStatusJSON is the minimal JSON shape for parsing ArgoCD Application status.
type argoAppStatusJSON struct {
	Status struct {
		History []struct {
			ID         json.Number `json:"id"`
			Revision   string      `json:"revision"`
			Revisions  []string    `json:"revisions"`
			DeployedAt string      `json:"deployedAt"`
			Source     struct {
				Chart          string `json:"chart"`
				TargetRevision string `json:"targetRevision"`
				Path           string `json:"path"`
			} `json:"source"`
		} `json:"history"`
	} `json:"status"`
}

// GetArgoHistory returns the sync history for an ArgoCD Application,
// newest entry first.
func GetArgoHistory(cfg core.Config, appName string) ([]ArgoHistory, error) {
	dc, err := argoDynamicClient(cfg)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	obj, err := dc.Resource(argoAppsGVR).Namespace("argocd").Get(ctx, appName, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(obj.UnstructuredContent())
	if err != nil {
		return nil, fmt.Errorf("marshal argocd app %s: %w", appName, err)
	}
	var app argoAppStatusJSON
	if err := json.Unmarshal(raw, &app); err != nil {
		return nil, fmt.Errorf("parse argocd app %s: %w", appName, err)
	}
	var result []ArgoHistory
	for _, h := range app.Status.History {
		id, _ := h.ID.Int64()
		rev := h.Revision
		if rev == "" && len(h.Revisions) > 0 {
			rev = h.Revisions[0]
		}
		t, _ := time.Parse(time.RFC3339, h.DeployedAt)
		src := ""
		if h.Source.Chart != "" {
			src = h.Source.Chart + "@" + h.Source.TargetRevision
		} else if h.Source.Path != "" {
			src = h.Source.Path
		}
		result = append(result, ArgoHistory{
			ID:         id,
			Revision:   ShortRevStr(rev),
			DeployedAt: t,
			Source:     src,
		})
	}
	// Reverse: newest first.
	for i, j := 0, len(result)-1; i < j; i, j = i+1, j-1 {
		result[i], result[j] = result[j], result[i]
	}
	return result, nil
}

// autoSyncAnnotation keeps the automated sync policy of an app while it is paused.
const autoSyncAnnotation = "proxkube.dev/automated-sync"

// TriggerArgoRollback deploys an earlier history entry again. ArgoCD refuses
// that while automated sync is on (it would undo it), so the sync is paused
// first; SetArgoAutoSync turns it on again.
func TriggerArgoRollback(cfg core.Config, appName string, historyID int64) error {
	dc, err := argoDynamicClient(cfg)
	if err != nil {
		return err
	}
	return argoRollback(dc.Resource(argoAppsGVR).Namespace("argocd"), appName, historyID)
}

func argoRollback(apps dynamic.ResourceInterface, appName string, historyID int64) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	app, err := apps.Get(ctx, appName, metav1.GetOptions{})
	if err != nil {
		return err
	}
	sync, err := rollbackSync(app.Object, historyID)
	if err != nil {
		return err
	}
	if err := argoAutoSync(ctx, apps, app, false); err != nil {
		return fmt.Errorf("pause automated sync: %w", err)
	}
	patch, err := json.Marshal(map[string]any{"operation": map[string]any{"initiatedBy": map[string]any{"username": "proxkube"}, "sync": sync}})
	if err != nil {
		return err
	}
	_, err = apps.Patch(ctx, appName, types.MergePatchType, patch, metav1.PatchOptions{})
	return err
}

// rollbackSync builds the sync operation the way ArgoCD's own rollback does:
// the revision and the source of the history entry.
func rollbackSync(app map[string]any, historyID int64) (map[string]any, error) {
	history, _, _ := unstructured.NestedSlice(app, "status", "history")
	for _, h := range history {
		entry, ok := h.(map[string]any)
		if !ok || fmt.Sprint(entry["id"]) != fmt.Sprint(historyID) {
			continue
		}
		sync := map[string]any{"prune": false, "syncStrategy": map[string]any{"apply": map[string]any{}}}
		for _, k := range []string{"revision", "revisions", "source", "sources"} {
			if v, ok := entry[k]; ok {
				sync[k] = v
			}
		}
		if sync["source"] == nil && sync["sources"] == nil {
			return nil, fmt.Errorf("history entry %d has no source", historyID)
		}
		if opts, ok, _ := unstructured.NestedSlice(app, "spec", "syncPolicy", "syncOptions"); ok {
			sync["syncOptions"] = opts
		}
		return sync, nil
	}
	return nil, fmt.Errorf("no history entry %d", historyID)
}

// SetArgoAutoSync pauses the automated sync of an app or turns it on again.
func SetArgoAutoSync(cfg core.Config, appName string, on bool) error {
	dc, err := argoDynamicClient(cfg)
	if err != nil {
		return err
	}
	apps := dc.Resource(argoAppsGVR).Namespace("argocd")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	app, err := apps.Get(ctx, appName, metav1.GetOptions{})
	if err != nil {
		return err
	}
	return argoAutoSync(ctx, apps, app, on)
}

func argoAutoSync(ctx context.Context, apps dynamic.ResourceInterface, app *unstructured.Unstructured, on bool) error {
	cur, active, _ := unstructured.NestedMap(app.Object, "spec", "syncPolicy", "automated")
	if active == on {
		return nil
	}
	var automated, note any // null removes a field in a merge patch
	if on {
		restored := map[string]any{}
		if saved := app.GetAnnotations()[autoSyncAnnotation]; saved == "" || json.Unmarshal([]byte(saved), &restored) != nil {
			restored = map[string]any{"prune": true, "selfHeal": false}
		}
		automated = restored
	} else {
		b, err := json.Marshal(cur)
		if err != nil {
			return err
		}
		note = string(b)
	}
	patch, err := json.Marshal(map[string]any{
		"metadata": map[string]any{"annotations": map[string]any{autoSyncAnnotation: note}},
		"spec":     map[string]any{"syncPolicy": map[string]any{"automated": automated}},
	})
	if err != nil {
		return err
	}
	_, err = apps.Patch(ctx, app.GetName(), types.MergePatchType, patch, metav1.PatchOptions{})
	return err
}

// ShortRevStr truncates a git revision string to 8 characters.
func ShortRevStr(rev string) string {
	if len(rev) > 8 {
		return rev[:8]
	}
	return rev
}
