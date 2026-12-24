package main

import (
	"strings"
	"testing"
)

func TestMemoryShortfall(t *testing.T) {
	const gi = 1024 * mib
	small := []nodeMemory{{Name: "test-cp-1", Allocatable: 28 * gi / 10, Used: 24 * gi / 10}}
	big := []nodeMemory{{Name: "w1", Allocatable: 8 * gi, Used: 2 * gi}}

	if msg := memoryShortfall("monitoring", addonMemoryMiB["monitoring"], small); !strings.Contains(msg, "needs about 1.5 GiB") || !strings.Contains(msg, "test-cp-1") {
		t.Errorf("monitoring on a full 2.8 GiB node should be refused, got %q", msg)
	}
	if msg := memoryShortfall("monitoring", addonMemoryMiB["monitoring"], big); msg != "" {
		t.Errorf("monitoring with 6 GiB free should fit, got %q", msg)
	}
	if msg := memoryShortfall("homepage", addonMemoryMiB["homepage"], small); msg != "" {
		t.Errorf("addons without estimate are not checked, got %q", msg)
	}
	if msg := memoryShortfall("monitoring", addonMemoryMiB["monitoring"], nil); msg != "" {
		t.Errorf("no node data must not block, got %q", msg)
	}
	// small monitoring profile fits where the full stack does not
	cfg := runtimeConfig{RawEnv: map[string]string{"MONITORING_PROFILE": "small"}}
	mid := []nodeMemory{{Name: "n", Allocatable: 3 * gi, Used: 2 * gi}}
	if msg := memoryShortfall("monitoring", addonMemoryNeedMiB(cfg, "monitoring"), mid); msg != "" {
		t.Errorf("small monitoring with 1 GiB free should fit, got %q", msg)
	}
	if msg := memoryShortfall("monitoring", addonMemoryMiB["monitoring"], mid); msg == "" {
		t.Error("full monitoring with 1 GiB free should be refused")
	}
	// overcommitted node counts as zero free, not negative
	over := []nodeMemory{{Name: "a", Allocatable: gi, Used: 2 * gi}, {Name: "b", Allocatable: 4 * gi, Used: gi}}
	if msg := memoryShortfall("harbor", addonMemoryMiB["harbor"], over); msg != "" {
		t.Errorf("harbor should fit into 3 GiB free on node b, got %q", msg)
	}
}
