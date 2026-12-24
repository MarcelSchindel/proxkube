package main

import (
	"fmt"
	"strings"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

// runInit: proxkube init [--force] [path] – create a config from the embedded example.
func runInit(args []string) error {
	rest := collectCommandArgs(args, "init")
	path, force := "", false
	for _, a := range rest {
		switch {
		case a == "--force":
			force = true
		case strings.HasPrefix(a, "-"):
			return fmt.Errorf("usage: proxkube init [--force] [path]")
		default:
			path = a
		}
	}
	if path == "" {
		path = core.DefaultConfigPath()
	}
	if err := core.CreateConfigFromExample(path, force); err != nil {
		return err
	}
	fmt.Printf("Created %s\n\n", path)
	fmt.Println("Next: fill in at least PROXMOX_HOST, the API token and the IP ranges –")
	fmt.Println("  proxkube            → Settings › Config Editor")
	fmt.Println("  or any editor:        " + path)
	if path != core.DefaultConfigPath() {
		fmt.Printf("Then run commands with: proxkube --config %s <command>\n", path)
	}
	return nil
}
