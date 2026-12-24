package main

// cert_rotation.go — migration shim: delegates to internal/lifecycle/cert so
// that existing callers in the main package compile unchanged.

import (
	"time"

	"github.com/MarcelSchindel/proxkube/internal/lifecycle/cert"
)

func waitAPIServerHealthy(cfg runtimeConfig, timeout time.Duration) error {
	return cert.WaitAPIServerHealthy(cfg, timeout)
}

type certExpirySnapshot = cert.ExpirySnapshot

func gatherCertExpirySnapshot(cfg runtimeConfig) ([]cert.ExpirySnapshot, error) {
	return cert.GatherExpirySnapshot(cfg)
}

func rotateKubeadmCerts(cfg runtimeConfig, onLine func(string)) error {
	return cert.Rotate(cfg, onLine)
}

func runCertRotationCLI(cfg runtimeConfig, confirmed bool) error {
	return cert.RunCLI(cfg, confirmed)
}
