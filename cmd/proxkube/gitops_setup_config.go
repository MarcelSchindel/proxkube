package main

import "github.com/MarcelSchindel/proxkube/internal/core"

// gitops_setup_config.go — shim: config helpers live in internal/gitops.
// upsertEnvValue is kept because it is called by addon_expose_cmd.go,
// config_ui.go, gitops_ui_cmds.go, and homelab_ui_update.go.

// upsertEnvValue sets key=value in the env file at path, adding it if absent
// (an encrypted config stays encrypted).
func upsertEnvValue(path, key, value string) error { return core.UpsertEnvValue(path, key, value) }
