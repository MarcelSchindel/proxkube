package main

// preflight.go — thin shim; all logic lives in internal/observability/preflight.

import (
	pf "github.com/MarcelSchindel/proxkube/internal/observability/preflight"
)

type pfResult = pf.Result

const (
	pfOK      = pf.StatusOK
	pfMissing = pf.StatusMissing
	pfInvalid = pf.StatusInvalid
	pfError   = pf.StatusError
)

func runPreflightChecks(cfg runtimeConfig, items []hlItem) []pfResult {
	pfItems := make([]pf.Item, 0, len(items))
	for _, it := range items {
		pfItems = append(pfItems, pf.Item{
			Name:      it.name,
			Selected:  it.selected,
			Installed: it.installed,
		})
	}
	return pf.RunChecks(cfg, pfItems)
}
