package main

// nautik_qr_cluster.go — thin shim re-exporting internal/nautik identifiers
// into the main package. All logic lives in internal/nautik; this file only
// provides the type aliases and func wrappers that the rest of cmd/proxkube
// expects under their original unexported names.

import (
	"context"

	"k8s.io/client-go/kubernetes"

	"github.com/MarcelSchindel/proxkube/internal/nautik"
)

// ── constants ─────────────────────────────────────────────────────────────────

const (
	tailnetReadyTimeout = nautik.TailnetReadyTimeout
	apiTailnetPort      = nautik.APITailnetPort
)

// ── errors ────────────────────────────────────────────────────────────────────

var errNoTailscaleOperator = nautik.ErrNoTailscaleOperator

// tailscaleTagNotPermittedError aliases the internal type so nautik_qr_ui.go
// can use it with errors.As.
type tailscaleTagNotPermittedError = nautik.TagNotPermittedError

// ── types ─────────────────────────────────────────────────────────────────────

// clusterPairing aliases the internal struct so nautik_qr_ui.go can hold a
// *clusterPairing and call Stop().
type clusterPairing = nautik.ClusterPairing

// ── func wrappers ─────────────────────────────────────────────────────────────

func startClusterPairing(cfg runtimeConfig, yamlBytes []byte, deeplink string) (*clusterPairing, error) {
	return nautik.StartClusterPairing(cfg, yamlBytes, deeplink)
}

func ensureAPITailnetService(ctx context.Context, client *kubernetes.Clientset, cfg runtimeConfig, backendIP string, backendPort int32) (string, error) {
	return nautik.EnsureAPITailnetService(ctx, client, cfg, backendIP, backendPort)
}

func waitForTailnetHostname(ctx context.Context, client *kubernetes.Clientset, ns, name string) (string, error) {
	return nautik.WaitForTailnetHostname(ctx, client, ns, name)
}
