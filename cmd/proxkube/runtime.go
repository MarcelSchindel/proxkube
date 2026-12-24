package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

func detectCommand(args []string) string {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--config" {
			i++
			continue
		}
		if strings.HasPrefix(a, "-") {
			continue
		}
		return a
	}
	return ""
}

func detectConfigPath(args []string) string {
	for i := 0; i < len(args); i++ {
		if args[i] == "--config" && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

func detectGitopsSubcommand(args []string) string {
	for i := 0; i < len(args); i++ {
		if args[i] != "gitops" {
			continue
		}
		if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			return args[i+1]
		}
		return ""
	}
	return ""
}

func detectAddonSubcommand(args []string) string {
	for i := 0; i < len(args); i++ {
		if args[i] != "addon" {
			continue
		}
		if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			return args[i+1]
		}
		return ""
	}
	return ""
}

func hasFlag(args []string, flag string) bool {
	for _, a := range args {
		if a == flag {
			return true
		}
	}
	return false
}

func collectCommandArgs(args []string, command string) []string {
	for i := 0; i < len(args); i++ {
		if args[i] == "--config" {
			i++
			continue
		}
		if strings.HasPrefix(args[i], "-") {
			continue
		}
		if args[i] == command {
			if i+1 < len(args) {
				return args[i+1:]
			}
			return nil
		}
	}
	return nil
}

func parseLogsArgs(args []string) (addon string, tail int, hasAddon bool) {
	tail = 100
	rest := collectCommandArgs(args, "logs")
	if len(rest) == 0 {
		return "", tail, false
	}
	addon = rest[0]
	hasAddon = addon != ""
	if len(rest) > 1 {
		if n, err := strconv.Atoi(strings.TrimSpace(rest[1])); err == nil && n > 0 {
			tail = n
		}
	}
	return addon, tail, hasAddon
}

func parseAddonActionArgs(args []string) (subcmd, addon string, hasAddon bool) {
	subcmd = detectAddonSubcommand(args)
	if subcmd == "" {
		return "", "", false
	}
	rest := collectCommandArgs(args, "addon")
	if len(rest) < 2 {
		return subcmd, "", false
	}
	return subcmd, strings.TrimSpace(rest[1]), strings.TrimSpace(rest[1]) != ""
}

type gitopsSetupOptions struct {
	SyncMode        string
	ReportOnly      bool
	NoEnforcePrompt bool // skip stdin prompt when called from TUI
}

func parseGitopsSetupOptions(args []string) (gitopsSetupOptions, error) {
	opts := gitopsSetupOptions{SyncMode: "preserve"}
	rest := collectCommandArgs(args, "gitops")
	for i := 0; i < len(rest); i++ {
		a := strings.TrimSpace(rest[i])
		if a == "" {
			continue
		}
		if a == "setup" {
			continue
		}
		if a == "--report-only" {
			opts.ReportOnly = true
			continue
		}
		if strings.HasPrefix(a, "--sync-mode=") {
			opts.SyncMode = strings.TrimSpace(strings.TrimPrefix(a, "--sync-mode="))
			continue
		}
		if a == "--sync-mode" && i+1 < len(rest) {
			i++
			opts.SyncMode = strings.TrimSpace(rest[i])
			continue
		}
	}
	switch opts.SyncMode {
	case "preserve", "prompt", "force":
	default:
		return opts, fmt.Errorf("invalid --sync-mode '%s' (allowed: preserve|prompt|force)", opts.SyncMode)
	}
	return opts, nil
}

type installOptions struct {
	Debug     bool
	Trace     bool
	Reinstall bool
}

func parseInstallOptions(args []string) installOptions {
	return installOptions{
		Debug:     hasFlag(args, "--debug"),
		Trace:     hasFlag(args, "--trace"),
		Reinstall: hasFlag(args, "--reinstall"),
	}
}

// exportKubeconfig points KUBECONFIG at the cluster's kubeconfig so child
// processes (helm, kubectl without --kubeconfig) talk to the same cluster as
// proxkube's own client-go calls. Without it helm falls back to
// ~/.kube/config — missing on a workstation (→ 127.0.0.1:6443) or pointing at
// a different cluster.
func exportKubeconfig(cfg runtimeConfig) {
	if p := cfg.KubeconfigPath; p != "" {
		_ = os.Setenv("KUBECONFIG", p)
	}
}
