package main

import (
	"encoding/json"
	"fmt"

	"github.com/MarcelSchindel/proxkube/internal/addon"
)

// addon_deps_cmd.go — `proxkube addon-deps` prints the dependency graph of all
// addons as JSON so proxkube Desktop can draw how addons relate to each other
// without duplicating addonDeps.

type depsJSONEdge struct {
	Addon  string `json:"addon,omitempty"`
	EnvKey string `json:"env,omitempty"`
	Reason string `json:"reason"`
	Hard   bool   `json:"hard"`
}

type depsJSONAddon struct {
	Name      string         `json:"name"`
	Namespace string         `json:"namespace"`
	Category  string         `json:"category"`
	MemoryMiB int64          `json:"memMiB,omitempty"`
	Deps      []depsJSONEdge `json:"deps"`
}

func addonDepsJSON(cfg runtimeConfig) ([]byte, error) {
	out := make([]depsJSONAddon, 0, len(addon.Registry))
	for _, d := range addon.Registry {
		a := depsJSONAddon{Name: d.Name, Namespace: d.Namespace, Category: d.HealthCategory, MemoryMiB: addonMemoryNeedMiB(cfg, d.Name), Deps: []depsJSONEdge{}}
		for _, dep := range addonDeps(d.Name, cfg) {
			a.Deps = append(a.Deps, depsJSONEdge{Addon: dep.Addon, EnvKey: dep.EnvKey, Reason: dep.Reason, Hard: dep.Severity == addon.Hard})
		}
		out = append(out, a)
	}
	return json.MarshalIndent(map[string]any{"addons": out}, "", "  ")
}

func runAddonDeps(cfg runtimeConfig) error {
	out, err := addonDepsJSON(cfg)
	if err != nil {
		return err
	}
	fmt.Println(string(out))
	return nil
}
