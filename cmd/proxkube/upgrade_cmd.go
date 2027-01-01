package main

// upgrade_cmd.go — `proxkube upgrade`: the Kubernetes upgrade without the TUI.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	installpkg "github.com/MarcelSchindel/proxkube/internal/install"
	upgradepkg "github.com/MarcelSchindel/proxkube/internal/lifecycle/upgrade"
)

const upgradeUsage = "usage: proxkube upgrade --plan [--json]  |  proxkube upgrade --to v1.38.0 [--yes]"

type checkItem struct {
	Label  string `json:"label"`
	Value  string `json:"value,omitempty"`
	Status string `json:"status"` // ok, warn, fail, info
	Detail bool   `json:"detail,omitempty"`
}

type checkSection struct {
	Title   string      `json:"title"`
	Summary string      `json:"summary,omitempty"`
	Items   []checkItem `json:"items"`
}

// checkSections converts the sections of the TUI views for the Desktop app.
func checkSections(list []hSection) []checkSection {
	out := make([]checkSection, 0, len(list))
	for _, s := range list {
		c := checkSection{Title: s.title, Summary: s.summary, Items: make([]checkItem, 0, len(s.items))}
		for _, it := range s.items {
			label := it.label
			if it.tag != "" {
				label += " (" + it.tag + ")"
			}
			c.Items = append(c.Items, checkItem{Label: label, Value: it.value, Detail: it.sub,
				Status: map[hStatus]string{hOK: "ok", hWarn: "warn", hFail: "fail"}[it.status]})
			if last := &c.Items[len(c.Items)-1]; last.Status == "" {
				last.Status = "info"
			}
		}
		out = append(out, c)
	}
	return out
}

// printChecks is the --json output of health, security and doctor. Findings are
// data, not a failure of the command.
func printChecks(list []hSection, err error) error {
	if err != nil && len(list) == 0 {
		return err
	}
	return printJSON(checkSections(list))
}

func runUpgradeCLI(cfg runtimeConfig, _ string, args []string) error {
	target := flagString(args, "--to")
	if hasFlag(args, "--plan") {
		return printUpgradePlan(cfg, hasFlag(args, "--json"))
	}
	if target == "" {
		return errors.New(upgradeUsage)
	}
	if !hasFlag(args, "--yes") {
		if !stdinIsTerminal() {
			return errors.New("--yes is required without a terminal")
		}
		if !strings.EqualFold(ask(fmt.Sprintf("Upgrade all nodes of %q to %s, one after the other? Type 'yes': ", cfg.ClusterName, target)), "yes") {
			return errors.New("aborted, nothing was changed")
		}
	}
	return upgradepkg.RunUpgrade(cfg, target, func(l string) { fmt.Println(l) }, printUpgradeEvent)
}

func printUpgradeEvent(ev upgradepkg.Event) {
	if os.Getenv("PROXKUBE_EVENTS") != "1" {
		return
	}
	if b, err := json.Marshal(ev); err == nil {
		fmt.Println(installpkg.EventPrefix + string(b))
	}
}

func printUpgradePlan(cfg runtimeConfig, asJSON bool) error {
	p, err := upgradepkg.GatherPlan(cfg)
	if err != nil {
		return err
	}
	if asJSON {
		type node struct {
			Name    string `json:"name"`
			Role    string `json:"role"`
			Version string `json:"version"`
		}
		nodes := make([]node, 0, len(p.Nodes))
		for _, n := range p.Nodes {
			nodes = append(nodes, node{n.Name, n.Role, n.Version})
		}
		targets := p.Targets
		if targets == nil {
			targets = []string{}
		}
		return printJSON(map[string]any{"current": p.Current, "targets": targets, "nodes": nodes, "fails": p.Fails, "checks": checkSections(docSectionsToH(p.Checks))})
	}
	fmt.Printf("Current: %s\n", p.Current)
	for _, n := range p.Nodes {
		fmt.Printf("  %-28s %-14s %s\n", n.Name, n.Role, n.Version)
	}
	if len(p.Targets) == 0 {
		fmt.Println("No newer version available.")
	}
	for _, t := range p.Targets {
		fmt.Printf("Possible: proxkube upgrade --to %s\n", t)
	}
	if p.Fails > 0 {
		fmt.Printf("%d check(s) failed, see: proxkube upgrade-preflight\n", p.Fails)
	}
	return nil
}
