package main

// argocd_gitops.go — thin shim; all logic lives in internal/gitops.

import (
	gitopspkg "github.com/MarcelSchindel/proxkube/internal/gitops"
)

var shortRevStr = gitopspkg.ShortRevStr
