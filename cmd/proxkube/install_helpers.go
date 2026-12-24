package main

// install_helpers.go — shim: pure install helpers now live in
// internal/install/helpers.go. Local wrappers keep all existing callers
// in cmd/proxkube compiling unchanged.

import "github.com/MarcelSchindel/proxkube/internal/install"

func loadTemplateSSHKey(path string) (string, error) { return install.LoadTemplateSSHKey(path) }
func installerStatePath(cfgPath string) string       { return install.StatePath(cfgPath) }
func splitNonEmptyLines(s string) []string           { return install.SplitNonEmptyLines(s) }

func shellEscape(s string) string { return install.ShellEscape(s) }
