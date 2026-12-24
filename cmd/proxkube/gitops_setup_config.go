package main

// gitops_setup_config.go — shim: config helpers live in internal/gitops.
// upsertEnvValue is kept because it is called by addon_expose_cmd.go,
// config_ui.go, gitops_ui_cmds.go, and homelab_ui_update.go.

import (
	"os"
	"strings"
)

// upsertEnvValue sets key=value in the env file at path, adding it if absent.
func upsertEnvValue(path, key, value string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	lines := strings.Split(string(b), "\n")
	prefix := key + "="
	replaced := false
	for i, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		if strings.HasPrefix(trimmed, key+"=") || strings.HasPrefix(trimmed, "export "+key+"=") {
			lines[i] = prefix + value
			replaced = true
		}
	}
	if !replaced {
		if len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) != "" {
			lines = append(lines, "")
		}
		lines = append(lines, prefix+value)
	}
	// The config holds passwords and tokens: keep existing permissions, otherwise owner-only
	mode := os.FileMode(0o600)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	return os.WriteFile(path, []byte(strings.Join(lines, "\n")), mode)
}
