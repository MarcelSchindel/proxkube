package main

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/clientcmd"
)

func runGitopsStatus(cfg runtimeConfig, asJSON bool) error {
	apps, err := gatherGitopsApps(cfg)
	if k8serrors.IsNotFound(err) && !asJSON {
		return errors.New("argo CD is not installed – run: proxkube addon install argocd")
	}
	if asJSON {
		if err != nil { // Argo CD is not installed
			apps = []gitopsApp{}
		}
		return printJSON(apps)
	}
	if err != nil {
		return err
	}
	fmt.Println("GitOps Status")
	if len(apps) == 0 {
		fmt.Println("No ArgoCD applications found.")
		return nil
	}
	fmt.Printf("%-32s %-12s %-12s\n", "APP", "SYNC", "HEALTH")
	for _, a := range apps {
		fmt.Printf("%-32s %-12s %-12s\n", a.Name, a.Sync, a.Health)
	}
	return nil
}

func gatherGitopsApps(cfg runtimeConfig) ([]gitopsApp, error) {
	restCfg, err := clientcmd.BuildConfigFromFlags("", cfg.KubeconfigPath)
	if err != nil {
		return nil, err
	}
	dc, err := dynamic.NewForConfig(restCfg)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	gvr := schema.GroupVersionResource{Group: "argoproj.io", Version: "v1alpha1", Resource: "applications"}
	list, err := dc.Resource(gvr).Namespace("argocd").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	out := []gitopsApp{}
	for _, app := range list.Items {
		_, auto, _ := unstructured.NestedMap(app.Object, "spec", "syncPolicy", "automated")
		out = append(out, gitopsApp{Name: app.GetName(), Auto: auto,
			Sync:   nestedStringDefault(app.Object, "Unknown", "status", "sync", "status"),
			Health: nestedStringDefault(app.Object, "Unknown", "status", "health", "status")})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func nestedStringDefault(obj map[string]any, def string, fields ...string) string {
	v, found, err := unstructured.NestedString(obj, fields...)
	if err != nil || !found {
		return def
	}
	v = strings.TrimSpace(v)
	if v == "" {
		return def
	}
	return v
}
