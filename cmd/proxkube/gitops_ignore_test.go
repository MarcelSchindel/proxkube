package main

import (
	"fmt"
	"strings"
	"testing"
)

// The nightly backup stops an app for a moment. GitOps must not undo that.
func TestGitopsLeavesTheBackupAlone(t *testing.T) {
	for _, a := range addonsWithData {
		if n := strings.Count(fmt.Sprint(ignoreInGit(a)), "/spec/replicas"); n != 2 {
			t.Errorf("%s: %d kinds of apps", a, n)
		}
	}
	if got := fmt.Sprint(ignoreInGit("traefik")); strings.Contains(got, "replicas") {
		t.Error(got)
	}
	if got := fmt.Sprint(ignoreInGit("homepage")); !strings.Contains(got, "services.yaml") {
		t.Error("the tiles would be empty")
	}
}
