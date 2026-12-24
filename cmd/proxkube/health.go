package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	healthpkg "github.com/MarcelSchindel/proxkube/internal/observability/health"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

func runHealth(cfg runtimeConfig) error {
	client, err := newKubernetesClient(cfg)
	if err != nil {
		return err
	}
	restCfg, err := clientcmd.BuildConfigFromFlags("", cfg.KubeconfigPath)
	if err != nil {
		return err
	}
	restCfg.QPS = 50
	restCfg.Burst = 100
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	ok := true

	fmt.Printf("Cluster Health  %s\n", cfg.ClusterName)
	fmt.Println(strings.Repeat("─", 60))

	if !runHealthAPIServer(ctx, restCfg.Host) {
		ok = false
	}

	nodes, nodesErr := runHealthNodes(ctx, client, &ok)
	runHealthPods(ctx, client, &ok)
	runHealthEtcd(ctx, cfg, client, &ok)
	runHealthCerts(cfg, &ok)
	runHealthDisk(nodes, nodesErr)

	if kyvernoInstalledNative(ctx, client) {
		runHealthKyverno(ctx, restCfg)
	}

	if fail, total := runAddonURLHealth(cfg, client); total > 0 && fail > 0 {
		ok = false
	}

	fmt.Println("\n" + strings.Repeat("─", 60))
	if ok {
		fmt.Printf("✓  Cluster %s: core checks passed.\n\n", cfg.ClusterName)
		return nil
	}
	fmt.Printf("✗  Cluster %s: some core checks failed.\n\n", cfg.ClusterName)
	return errors.New("health checks failed")
}

func runHealthAPIServer(ctx context.Context, host string) bool {
	fmt.Println("\nAPI Server")
	if apiServerHealthy(ctx, host) {
		fmt.Println("  ✓ healthy")
		return true
	}
	fmt.Println("  ✗ NOT healthy")
	return false
}

// runHealthNodes delegates to the internal health package.
func runHealthNodes(ctx context.Context, client *kubernetes.Clientset, ok *bool) (*corev1.NodeList, error) {
	return healthpkg.RunHealthNodes(ctx, client, ok)
}

// runHealthPods delegates to the internal health package.
func runHealthPods(ctx context.Context, client *kubernetes.Clientset, ok *bool) {
	healthpkg.RunHealthPods(ctx, client, ok)
}

// runHealthEtcd delegates to the internal health package.
func runHealthEtcd(ctx context.Context, cfg runtimeConfig, client *kubernetes.Clientset, ok *bool) {
	healthpkg.RunHealthEtcd(ctx, cfg, client, ok)
}

// runHealthCerts delegates to the internal health package.
func runHealthCerts(cfg runtimeConfig, ok *bool) {
	healthpkg.RunHealthCerts(cfg, ok)
}

// runHealthDisk delegates to the internal health package.
func runHealthDisk(nodes *corev1.NodeList, nodesErr error) {
	healthpkg.RunHealthDisk(nodes, nodesErr)
}

func runHealthKyverno(ctx context.Context, restCfg *rest.Config) {
	fmt.Println("\nKyverno Policies")
	if p, f, w, rc, err := kyvernoSummary(ctx, restCfg); err == nil {
		fmt.Println(" ", healthpkg.KyvernoSummaryLine(p, f, w, rc))
	}
}

// apiServerHealthy delegates to the internal health package.
func apiServerHealthy(ctx context.Context, host string) bool {
	return healthpkg.APIServerHealthy(ctx, host, healthpkg.InsecureTransport())
}

// kyvernoSummary delegates to the internal health package.
func kyvernoSummary(ctx context.Context, restCfg *rest.Config) (pass, fail, warn, reports int, err error) {
	return healthpkg.KyvernoSummary(ctx, restCfg)
}

// kyvernoInstalledNative delegates to the internal health package.
func kyvernoInstalledNative(ctx context.Context, client *kubernetes.Clientset) bool {
	return healthpkg.KyvernoInstalled(ctx, client)
}
