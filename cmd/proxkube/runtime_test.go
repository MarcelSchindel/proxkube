package main

import (
	"os"
	"reflect"
	"testing"
)

func TestDetectCommand(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"empty", []string{}, ""},
		{"plain", []string{"status"}, "status"},
		{"flag-then-command", []string{"--debug", "install"}, "install"},
		{"config-value-skipped", []string{"--config", "k8s.env", "audit"}, "audit"},
		{"only-flags", []string{"--json"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := detectCommand(tc.args); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDetectConfigPath(t *testing.T) {
	if got := detectConfigPath([]string{"--config", "foo.env", "install"}); got != "foo.env" {
		t.Errorf("got %q, want foo.env", got)
	}
	if got := detectConfigPath([]string{"install"}); got != "" {
		t.Errorf("expected empty, got %q", got)
	}
	if got := detectConfigPath([]string{"--config"}); got != "" {
		t.Errorf("trailing --config should yield empty, got %q", got)
	}
}

func TestDetectGitopsSubcommand(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"gitops"}, ""},
		{[]string{"gitops", "setup"}, "setup"},
		{[]string{"gitops", "status"}, "status"},
		{[]string{"gitops", "--flag"}, ""},
		{[]string{"--config", "f.env", "gitops", "setup"}, "setup"},
	}
	for _, tc := range cases {
		if got := detectGitopsSubcommand(tc.args); got != tc.want {
			t.Errorf("detectGitopsSubcommand(%v) = %q, want %q", tc.args, got, tc.want)
		}
	}
}

func TestDetectAddonSubcommand(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"addon"}, ""},
		{[]string{"addon", "list"}, "list"},
		{[]string{"addon", "install", "longhorn"}, "install"},
		{[]string{"addon", "--json"}, ""},
	}
	for _, tc := range cases {
		if got := detectAddonSubcommand(tc.args); got != tc.want {
			t.Errorf("detectAddonSubcommand(%v) = %q, want %q", tc.args, got, tc.want)
		}
	}
}

func TestHasFlag(t *testing.T) {
	if !hasFlag([]string{"install", "--debug"}, "--debug") {
		t.Error("expected --debug to be found")
	}
	if hasFlag([]string{"install"}, "--debug") {
		t.Error("expected --debug NOT found")
	}
}

func TestCollectCommandArgs(t *testing.T) {
	got := collectCommandArgs([]string{"--config", "k8s.env", "addon", "install", "longhorn"}, "addon")
	want := []string{"install", "longhorn"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestParseLogsArgs(t *testing.T) {
	addon, tail, ok := parseLogsArgs([]string{"logs", "longhorn", "500"})
	if addon != "longhorn" || tail != 500 || !ok {
		t.Errorf("got (%q, %d, %v), want (longhorn, 500, true)", addon, tail, ok)
	}
	addon, tail, ok = parseLogsArgs([]string{"logs"})
	if addon != "" || tail != 100 || ok {
		t.Errorf("empty args: got (%q, %d, %v), want (\"\", 100, false)", addon, tail, ok)
	}
	_, tail, _ = parseLogsArgs([]string{"logs", "addon", "bad-number"})
	if tail != 100 {
		t.Errorf("bad tail value should fall back to default 100, got %d", tail)
	}
}

func TestParseAddonActionArgs(t *testing.T) {
	sub, addon, ok := parseAddonActionArgs([]string{"addon", "install", "longhorn"})
	if sub != "install" || addon != "longhorn" || !ok {
		t.Errorf("got (%q, %q, %v)", sub, addon, ok)
	}
	_, _, ok = parseAddonActionArgs([]string{"addon"})
	if ok {
		t.Error("expected ok=false for missing subcommand")
	}
	_, _, ok = parseAddonActionArgs([]string{"addon", "install"})
	if ok {
		t.Error("expected ok=false when addon name missing")
	}
}

func TestParseGitopsSetupOptions(t *testing.T) {
	opts, err := parseGitopsSetupOptions([]string{"gitops", "setup"})
	if err != nil || opts.SyncMode != "preserve" || opts.ReportOnly {
		t.Errorf("default: got %+v err=%v", opts, err)
	}
	opts, err = parseGitopsSetupOptions([]string{"gitops", "setup", "--sync-mode", "force"})
	if err != nil || opts.SyncMode != "force" {
		t.Errorf("force: got %+v err=%v", opts, err)
	}
	opts, err = parseGitopsSetupOptions([]string{"gitops", "setup", "--sync-mode=prompt", "--report-only"})
	if err != nil || opts.SyncMode != "prompt" || !opts.ReportOnly {
		t.Errorf("prompt+report: got %+v err=%v", opts, err)
	}
	if _, err := parseGitopsSetupOptions([]string{"gitops", "setup", "--sync-mode", "bogus"}); err == nil {
		t.Error("expected error on invalid sync-mode")
	}
}

func TestParseInstallOptions(t *testing.T) {
	opts := parseInstallOptions([]string{"install", "--debug", "--reinstall"})
	if !opts.Debug || !opts.Reinstall || opts.Trace {
		t.Errorf("got %+v", opts)
	}
	opts = parseInstallOptions([]string{"install"})
	if opts.Debug || opts.Reinstall || opts.Trace {
		t.Errorf("expected all false, got %+v", opts)
	}
}

func TestExportKubeconfigOverridesEnv(t *testing.T) {
	t.Setenv("KUBECONFIG", "/somewhere/else")
	var cfg runtimeConfig
	cfg.KubeconfigPath = "/home/u/.kube/config-test"
	exportKubeconfig(cfg)
	if got := os.Getenv("KUBECONFIG"); got != cfg.KubeconfigPath {
		t.Fatalf("KUBECONFIG = %q, want %q", got, cfg.KubeconfigPath)
	}
}

func TestExportKubeconfigKeepsEnvWhenUnset(t *testing.T) {
	t.Setenv("KUBECONFIG", "/somewhere/else")
	exportKubeconfig(runtimeConfig{})
	if got := os.Getenv("KUBECONFIG"); got != "/somewhere/else" {
		t.Fatalf("KUBECONFIG = %q, want unchanged", got)
	}
}
