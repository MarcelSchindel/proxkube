package main

// argocd_gitops.go — thin shim; all logic lives in internal/gitops.

import (
	gitopspkg "github.com/MarcelSchindel/proxkube/internal/gitops"
)

// Type alias so the rest of cmd/proxkube sees the original unexported name.
type argoHistory = gitopspkg.ArgoHistory

var (
	triggerArgoSync     = gitopspkg.TriggerArgoSync
	triggerArgoSyncAll  = gitopspkg.TriggerArgoSyncAll
	getArgoHistory      = gitopspkg.GetArgoHistory
	triggerArgoRollback = gitopspkg.TriggerArgoRollback
	shortRevStr         = gitopspkg.ShortRevStr
)
