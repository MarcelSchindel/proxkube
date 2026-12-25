package main

import (
	"encoding/json"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

func TestAddonCheckJSON(t *testing.T) {
	check := func(cfg runtimeConfig, addon string) (needs []addonNeed) {
		out := captureStdout(t, func() {
			if err := runAddonCheck(cfg, addon, true); err != nil {
				t.Error(err)
			}
		})
		if err := json.Unmarshal([]byte(out), &needs); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return needs
	}
	needs := check(core.Config{RawEnv: map[string]string{"TAILSCALE_OAUTH_CLIENT_ID": "x"}, KubeconfigPath: "/nonexistent"}, "tailscale")
	if len(needs) != 1 || needs[0].Label != "env: TAILSCALE_OAUTH_CLIENT_SECRET" || !needs[0].Required {
		t.Errorf("tailscale: %+v", needs)
	}
	if needs := check(core.Config{}, "kyverno"); needs == nil || len(needs) != 0 {
		t.Errorf("kyverno: %+v", needs) // an empty list, not null
	}
}
