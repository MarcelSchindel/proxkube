package main

// cert_rotation.go — migration shim: delegates to internal/lifecycle/cert so
// that existing callers in the main package compile unchanged.

import (
	"github.com/MarcelSchindel/proxkube/internal/lifecycle/cert"
)

func waitControlPlane(cfg runtimeConfig, ip string) error {
	return cert.WaitControlPlane(cfg, ip)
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
