package main

import "testing"

func TestParseAddonExposeArgs(t *testing.T) {
	cases := []struct {
		name      string
		args      []string
		wantAddon string
		wantMode  string
		wantOK    bool
	}{
		{"public", []string{"addon", "expose", "longhorn", "public"}, "longhorn", "public", true},
		{"tailnet", []string{"addon", "expose", "vaultwarden", "tailnet"}, "vaultwarden", "tailnet", true},
		{"missing-mode", []string{"addon", "expose", "longhorn"}, "", "", false},
		{"missing-addon", []string{"addon", "expose"}, "", "", false},
		{"with-config-flag", []string{"--config", "k8s.env", "addon", "expose", "hubble-ui", "public"}, "hubble-ui", "public", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			addon, mode, ok := parseAddonExposeArgs(tc.args)
			if addon != tc.wantAddon || mode != tc.wantMode || ok != tc.wantOK {
				t.Errorf("got (%q, %q, %v), want (%q, %q, %v)",
					addon, mode, ok, tc.wantAddon, tc.wantMode, tc.wantOK)
			}
		})
	}
}
