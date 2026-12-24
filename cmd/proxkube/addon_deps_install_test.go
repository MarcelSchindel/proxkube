package main

import (
	"strings"
	"testing"
)

func TestStorageDepSatisfiedByLocalPath(t *testing.T) {
	longhorn := addonDep{Addon: "longhorn", Reason: "storage", Severity: depWarn}
	if storageDepSatisfied(longhorn, map[string]bool{}) {
		t.Error("nothing installed: dependency must not be satisfied")
	}
	if !storageDepSatisfied(longhorn, map[string]bool{"local-path": true}) {
		t.Error("local-path installed: storage dependency should be satisfied")
	}
	if storageDepSatisfied(addonDep{Addon: "gitea"}, map[string]bool{"local-path": true}) {
		t.Error("local-path must not satisfy non-storage dependencies")
	}
}

func TestDepsError(t *testing.T) {
	if err := depsError("woodpecker", nil); err != nil {
		t.Fatalf("no violations: err = %v", err)
	}
	err := depsError("woodpecker", []depViolation{{Label: "addon: gitea", Reason: "OAuth2 provider", Severity: depHard}})
	if err == nil || !strings.Contains(err.Error(), "addon: gitea") || !strings.Contains(err.Error(), "woodpecker") {
		t.Fatalf("err = %v, want violation listed", err)
	}
}
