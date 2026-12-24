package main

import (
	k8shelpers "github.com/MarcelSchindel/proxkube/internal/k8s"
)

// Migration shims — delegates to internal/k8s. Callers will be updated to
// import internal/k8s directly; these wrappers will be removed afterward.

func k8sServerVersion(cfg runtimeConfig) (string, error) {
	return k8shelpers.ServerVersion(cfg)
}

func k8sAPIServerCertExpiry(cfg runtimeConfig) (days int, subject string, ok bool) {
	return k8shelpers.APIServerCertExpiry(cfg)
}
