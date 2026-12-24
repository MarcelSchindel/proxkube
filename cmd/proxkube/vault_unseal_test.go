package main

import "testing"

func TestParseVaultArgs(t *testing.T) {
	cases := []struct {
		name         string
		args         []string
		wantSub      string
		wantAuto     string
		wantExport   string
		wantFrom     string
		wantSchedule string
		wantYes      bool
	}{
		{
			name:         "no subcommand defaults to status",
			args:         []string{"vault"},
			wantSub:      "",
			wantSchedule: vaultAutoUnsealDefaultCr,
		},
		{
			name:         "init with export",
			args:         []string{"vault", "init", "--export", "/tmp/keys.json"},
			wantSub:      "init",
			wantExport:   "/tmp/keys.json",
			wantSchedule: vaultAutoUnsealDefaultCr,
		},
		{
			name:         "unseal from file",
			args:         []string{"vault", "unseal", "--from", "/tmp/keys.json"},
			wantSub:      "unseal",
			wantFrom:     "/tmp/keys.json",
			wantSchedule: vaultAutoUnsealDefaultCr,
		},
		{
			name:         "auto-unseal enable with custom schedule",
			args:         []string{"vault", "auto-unseal", "enable", "--schedule", "*/5 * * * *"},
			wantSub:      "auto-unseal",
			wantAuto:     "enable",
			wantSchedule: "*/5 * * * *",
		},
		{
			name:         "auto-unseal disable",
			args:         []string{"vault", "auto-unseal", "disable"},
			wantSub:      "auto-unseal",
			wantAuto:     "disable",
			wantSchedule: vaultAutoUnsealDefaultCr,
		},
		{
			name:         "yes flag",
			args:         []string{"vault", "init", "--yes"},
			wantSub:      "init",
			wantYes:      true,
			wantSchedule: vaultAutoUnsealDefaultCr,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			va := parseVaultArgs(tc.args)
			if va.Sub != tc.wantSub {
				t.Errorf("Sub: got %q, want %q", va.Sub, tc.wantSub)
			}
			if va.AutoSub != tc.wantAuto {
				t.Errorf("AutoSub: got %q, want %q", va.AutoSub, tc.wantAuto)
			}
			if va.ExportPath != tc.wantExport {
				t.Errorf("ExportPath: got %q, want %q", va.ExportPath, tc.wantExport)
			}
			if va.FromPath != tc.wantFrom {
				t.Errorf("FromPath: got %q, want %q", va.FromPath, tc.wantFrom)
			}
			if va.Schedule != tc.wantSchedule {
				t.Errorf("Schedule: got %q, want %q", va.Schedule, tc.wantSchedule)
			}
			if va.NonInteract != tc.wantYes {
				t.Errorf("NonInteract: got %v, want %v", va.NonInteract, tc.wantYes)
			}
		})
	}
}
