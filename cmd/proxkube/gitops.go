package main

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/clientcmd"
)

func runGitopsStatus(cfg runtimeConfig) error {
	fmt.Println("GitOps Status")

	restCfg, err := clientcmd.BuildConfigFromFlags("", cfg.KubeconfigPath)
	if err != nil {
		return err
	}
	dc, err := dynamic.NewForConfig(restCfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	gvr := schema.GroupVersionResource{
		Group:    "argoproj.io",
		Version:  "v1alpha1",
		Resource: "applications",
	}
	list, err := dc.Resource(gvr).Namespace("argocd").List(ctx, metav1.ListOptions{})
	if err != nil {
		fmt.Println("No ArgoCD applications found or ArgoCD unreachable.")
		return nil
	}
	if len(list.Items) == 0 {
		fmt.Println("No ArgoCD applications found or ArgoCD unreachable.")
		return nil
	}

	sort.Slice(list.Items, func(i, j int) bool {
		return list.Items[i].GetName() < list.Items[j].GetName()
	})

	fmt.Printf("%-32s %-12s %-12s\n", "APP", "SYNC", "HEALTH")
	for _, app := range list.Items {
		name := app.GetName()
		sync := nestedStringDefault(app.Object, "Unknown", "status", "sync", "status")
		health := nestedStringDefault(app.Object, "Unknown", "status", "health", "status")
		fmt.Printf("%-32s %-12s %-12s\n", name, sync, health)
	}
	return nil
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
