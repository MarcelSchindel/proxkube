package main

// cert_rotation.go — migration shim: delegates to internal/lifecycle/cert so
// that existing callers in the main package compile unchanged.

import (
	"github.com/MarcelSchindel/proxkube/internal/lifecycle/cert"
)

func runCertRotationCLI(cfg runtimeConfig, confirmed bool) error {
	return cert.RunCLI(cfg, confirmed)
}
