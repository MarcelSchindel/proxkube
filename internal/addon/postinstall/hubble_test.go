package postinstall

import (
	"strings"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

// Without Cilium there is no Hubble — the install must fail instead of
// reporting success while doing nothing.
func TestRunHubbleUIInstallNeedsCilium(t *testing.T) {
	for _, cni := range []string{"flannel", "calico", ""} {
		err := RunHubbleUIInstall(&Deps{}, core.Config{CNIPlugin: cni})
		if err == nil || !strings.Contains(err.Error(), "Cilium") {
			t.Errorf("CNI %q: err = %v, want Cilium requirement", cni, err)
		}
	}
}
