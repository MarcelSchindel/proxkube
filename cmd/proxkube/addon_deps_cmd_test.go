package main

import (
	"encoding/json"
	"testing"
)

func TestAddonDepsJSON(t *testing.T) {
	raw, err := addonDepsJSON(runtimeConfig{})
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Addons []depsJSONAddon `json:"addons"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	var woodpecker *depsJSONAddon
	for i := range doc.Addons {
		if doc.Addons[i].Name == "woodpecker" {
			woodpecker = &doc.Addons[i]
		}
	}
	if woodpecker == nil {
		t.Fatal("woodpecker missing from addon-deps output")
	}
	found := false
	for _, d := range woodpecker.Deps {
		if d.Addon == "gitea" && d.Hard {
			found = true
		}
	}
	if !found {
		t.Errorf("woodpecker should hard-depend on gitea, got %+v", woodpecker.Deps)
	}
}
