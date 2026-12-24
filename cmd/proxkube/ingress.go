package main

// ingress.go — thin shim; real implementation lives in
// internal/cluster/ingress.

import ingress "github.com/MarcelSchindel/proxkube/internal/cluster/ingress"

type ingressData = ingress.Data

func gatherIngresses(cfg runtimeConfig) (ingressData, error) {
	return ingress.GatherIngresses(cfg)
}
