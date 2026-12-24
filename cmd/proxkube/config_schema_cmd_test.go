package main

import (
	"encoding/json"
	"testing"
)

func TestConfigSchemaJSON(t *testing.T) {
	raw, err := configSchemaJSON()
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Groups []schemaGroup `json:"groups"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if len(doc.Groups) != len(configGroups) {
		t.Fatalf("groups = %d, want %d", len(doc.Groups), len(configGroups))
	}
	seen := map[string]schemaField{}
	for _, g := range doc.Groups {
		for _, f := range g.Fields {
			seen[f.Key] = f
		}
	}
	if f := seen["PROXMOX_API_TOKEN_SECRET"]; f.Type != "password" {
		t.Errorf("PROXMOX_API_TOKEN_SECRET type = %q, want password", f.Type)
	}
	if f := seen["DEPLOY_TARGET"]; f.Type != "select" || len(f.Options) == 0 {
		t.Errorf("DEPLOY_TARGET = %+v, want select with options", f)
	}
	if f := seen["TEMPLATE_AUTO_CREATE"]; f.Type != "bool" {
		t.Errorf("TEMPLATE_AUTO_CREATE type = %q, want bool", f.Type)
	}
}
