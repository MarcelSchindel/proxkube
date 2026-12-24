package main

import "testing"

func TestParseAuditArgs(t *testing.T) {
	cases := []struct {
		name       string
		args       []string
		wantJSON   bool
		wantOutDir string
	}{
		{"bare", []string{"audit"}, false, ""},
		{"json-flag", []string{"audit", "--json"}, true, ""},
		{"out-dir", []string{"audit", "--out", "/tmp/reports"}, false, "/tmp/reports"},
		{"both", []string{"audit", "--json", "--out", "/tmp/x"}, true, "/tmp/x"},
		{"json-before-subcommand", []string{"--json", "audit"}, true, ""},
		{"out-missing-value", []string{"audit", "--out"}, false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := parseAuditArgs(tc.args)
			if opts.JSON != tc.wantJSON {
				t.Errorf("JSON: got %v, want %v", opts.JSON, tc.wantJSON)
			}
			if opts.OutDir != tc.wantOutDir {
				t.Errorf("OutDir: got %q, want %q", opts.OutDir, tc.wantOutDir)
			}
		})
	}
}
