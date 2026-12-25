package postinstall

import (
	"slices"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

// Without this, an app with data stays stuck when its node is gone.
func TestLonghornReleasesVolumesOfADeadNode(t *testing.T) {
	if !slices.Contains(longhornSetArgs(core.Config{}), "defaultSettings.nodeDownPodDeletionPolicy=delete-both-statefulset-and-deployment-pod") {
		t.Error("Longhorn keeps the volumes of a node that is down")
	}
}
