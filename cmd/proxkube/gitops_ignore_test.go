package main

import (
	"fmt"
	"strings"
	"testing"
)

// The nightly backup stops an app for a moment. Argo CD must not undo that.
func TestArgoLeavesTheBackupAlone(t *testing.T) {
	for _, a := range addonsWithData {
		if n := strings.Count(fmt.Sprint(argoAppIgnoreDiffs(a, nil)), ".spec.replicas"); n != 2 {
			t.Errorf("%s: %d kinds of apps", a, n)
		}
	}
	if got := fmt.Sprint(argoAppIgnoreDiffs("traefik", nil)); strings.Contains(got, "replicas") {
		t.Error(got)
	}
	if got := fmt.Sprint(argoAppIgnoreDiffs("homepage", nil)); !strings.Contains(got, "services.yaml") {
		t.Error("the tiles would be empty")
	}
}
