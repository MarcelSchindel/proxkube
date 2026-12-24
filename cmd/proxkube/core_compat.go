package main

// core_compat.go — aliases keeping the historical unexported identifiers in
// the main package working while the real implementations live in
// internal/core.  New code should import and use core directly; existing
// callers see no behavioral change.

import "github.com/MarcelSchindel/proxkube/internal/core"

// Type alias — runtimeConfig and core.Config are literally the same type.
type runtimeConfig = core.Config

// Function value aliases — callable exactly like the originals were.
var (
	loadRuntimeConfig   = core.Load
	autoDetectConfig    = core.AutoDetect
	parseEnvFile        = core.ParseEnvFile
	intWithDefault      = core.IntDefault
	expandHome          = core.ExpandHome
	incrementIPv4       = core.IncrementIPv4
	newKubernetesClient = core.NewK8sClient
)
