package main

import (
	"context"
	"testing"

	"k8s.io/client-go/kubernetes/fake"
)

func TestUnfinishedAddonIsRemembered(t *testing.T) {
	ctx, client := context.Background(), fake.NewSimpleClientset()
	step := func(addon string, failed bool, want ...string) {
		t.Helper()
		if err := writeUnfinished(ctx, client, addon, failed); err != nil {
			t.Fatal(err)
		}
		got := readUnfinished(ctx, client)
		if len(got) != len(want) {
			t.Fatalf("got %v, want %v", got, want)
		}
		for _, w := range want {
			if !got[w] {
				t.Errorf("%s is missing in %v", w, got)
			}
		}
	}
	step("traefik", false)
	step("cert-manager", true, "cert-manager")
	step("authentik", true, "cert-manager", "authentik")
	step("cert-manager", false, "authentik")
	step("authentik", false)
}
