package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"github.com/MarcelSchindel/proxkube/internal/mcpserver"
)

// runMCP serves the Model Context Protocol on standard input and output, for
// Claude or another assistant on this computer. proxkube Desktop starts it with
// --control <folder>; without that the server only reads.
func runMCP(cfgPath string, args []string) error {
	control := ""
	for i, a := range args {
		if a == "--control" && i+1 < len(args) {
			control = args[i+1]
		}
	}
	if control == "" && cfgPath == "" {
		detected, err := autoDetectConfig()
		if err != nil {
			return fmt.Errorf("which cluster? proxkube mcp --config <file>: %w", err)
		}
		cfgPath = detected
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return mcpserver.Run(ctx, mcpserver.Options{
		Version: version, Control: control, Config: cfgPath,
		Load: func(path string) (mcpserver.Cluster, error) {
			cfg, err := loadRuntimeConfig(path)
			return mcpserver.Cluster{Env: cfg.RawEnv, Kubeconfig: cfg.KubeconfigPath}, err
		},
	})
}
