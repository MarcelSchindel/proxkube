package core

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/MarcelSchindel/proxkube/configs"
)

// DefaultConfigPath is where proxkube creates a config when there is none:
// ~/.config/proxkube/proxkube.env (found by AutoDetect without --config).
func DefaultConfigPath() string {
	return filepath.Join(os.Getenv("HOME"), ".config", "proxkube", "proxkube.env")
}

// CreateConfigFromExample writes the commented example config to path
// (owner-only). It refuses to overwrite an existing file unless force is set.
func CreateConfigFromExample(path string, force bool) error {
	if _, err := os.Stat(path); err == nil && !force {
		return fmt.Errorf("%s already exists (use --force to overwrite)", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, configs.Example, 0o600)
}
