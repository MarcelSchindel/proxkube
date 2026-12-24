package main

// addon_exposure_traefik.go — thin shim; all logic lives in internal/addon/postinstall.

import (
	"context"

	pi "github.com/MarcelSchindel/proxkube/internal/addon/postinstall"
	"k8s.io/client-go/kubernetes"
)

func deployTraefikInternal(cfg runtimeConfig) error {
	return pi.DeployTraefikInternal(cfg)
}

func fetchTraefikInternalHostname(cfg runtimeConfig) string {
	return pi.FetchTraefikInternalHostname(cfg)
}

func storeTraefikInternalHostname(ctx context.Context, client *kubernetes.Clientset, hostname string) error {
	return pi.StoreTraefikInternalHostname(ctx, client, hostname)
}
