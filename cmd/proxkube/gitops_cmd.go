package main

// gitops_cmd.go — sync, history, rollback and values of the ArgoCD applications
// without the TUI.

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	gitopspkg "github.com/MarcelSchindel/proxkube/internal/gitops"
)

const gitopsUsage = `usage: proxkube gitops status [--json] | setup
  proxkube gitops sync <app> | sync --all
  proxkube gitops history <app> [--json]
  proxkube gitops rollback <app> --id <n>     deploy an earlier state again; pauses the automated sync
  proxkube gitops auto <app> on|off           automated sync with Git
  proxkube gitops values <addon> [--json] | values <addon> --save - --sha <sha>   (values.yaml in Gitea, new content on stdin)`

type gitopsApp struct {
	Name   string `json:"name"`
	Sync   string `json:"sync"`
	Health string `json:"health"`
	// Auto: ArgoCD keeps this app in line with Git by itself. Paused after a rollback.
	Auto bool `json:"auto"`
}

func runGitopsApps(cfg runtimeConfig, sub string, args []string) error {
	rest := collectCommandArgs(args, "gitops")
	name := firstPositional(rest)
	asJSON := hasFlag(args, "--json")
	if sub == "sync" && hasFlag(args, "--all") {
		n, err := gitopspkg.TriggerArgoSyncAll(cfg)
		if err == nil {
			fmt.Printf("✓ sync started for %d apps\n", n)
		}
		return err
	}
	if name == "" {
		return errors.New(gitopsUsage)
	}
	switch sub {
	case "sync":
		if err := gitopspkg.TriggerArgoSync(cfg, name); err != nil {
			return fmt.Errorf("sync %s: %w", name, err)
		}
		fmt.Printf("✓ sync of %s started\n", name)
		return nil
	case "history":
		return printGitopsHistory(cfg, name, asJSON)
	case "rollback":
		return gitopsRollback(cfg, name, flagString(args, "--id"))
	case "auto":
		mode := ""
		if len(rest) > 2 {
			mode = rest[2]
		}
		if mode != "on" && mode != "off" {
			return errors.New(gitopsUsage)
		}
		if err := gitopspkg.SetArgoAutoSync(cfg, name, mode == "on"); err != nil {
			return fmt.Errorf("automated sync of %s: %w", name, err)
		}
		fmt.Printf("✓ automated sync of %s: %s\n", name, mode)
		return nil
	}
	return gitopsValues(cfg, name, args, asJSON)
}

func printGitopsHistory(cfg runtimeConfig, app string, asJSON bool) error {
	list, err := gitopspkg.GetArgoHistory(cfg, app)
	if err != nil {
		return fmt.Errorf("history of %s: %w", app, err)
	}
	if !asJSON {
		for _, h := range list {
			fmt.Printf("%4d  %s  %-10s %s\n", h.ID, h.DeployedAt.Local().Format("2006-01-02 15:04"), h.Revision, h.Source)
		}
		return nil
	}
	out := make([]map[string]any, 0, len(list))
	for _, h := range list {
		out = append(out, map[string]any{"id": h.ID, "revision": h.Revision, "time": h.DeployedAt, "source": h.Source})
	}
	return printJSON(out)
}

func gitopsRollback(cfg runtimeConfig, app, id string) error {
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil || n < 0 {
		return errors.New(gitopsUsage)
	}
	list, err := gitopspkg.GetArgoHistory(cfg, app)
	if err != nil {
		return fmt.Errorf("history of %s: %w", app, err)
	}
	for _, h := range list {
		if h.ID == n {
			if err := gitopspkg.TriggerArgoRollback(cfg, app, n); err != nil {
				return fmt.Errorf("rollback of %s: %w", app, err)
			}
			fmt.Printf("✓ rollback of %s to %s (%s) started, automated sync is paused\n", app, h.Revision, h.DeployedAt.Local().Format("2006-01-02 15:04"))
			return nil
		}
	}
	return fmt.Errorf("%s has no history entry %d", app, n)
}

func gitopsValues(cfg runtimeConfig, addon string, args []string, asJSON bool) error {
	if flagString(args, "--save") == "-" {
		sha := flagString(args, "--sha")
		if sha == "" {
			return errors.New("--sha is required: it proves that nobody changed the file in the meantime")
		}
		b, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
		if err != nil {
			return err
		}
		if strings.TrimSpace(string(b)) == "" {
			return errors.New("the new values are empty – not saved")
		}
		if err := gitopspkg.CommitAddonValuesToGitea(cfg, addon, string(b), sha, buildGitopsDeps(), newKubernetesClient); err != nil {
			return err
		}
		fmt.Printf("✓ values of %s saved in Gitea, ArgoCD applies them\n", addon)
		return nil
	}
	content, sha, err := gitopspkg.FetchAddonValuesFromGitea(cfg, addon, buildGitopsDeps(), newKubernetesClient)
	if err != nil {
		return err
	}
	if asJSON {
		return printJSON(map[string]string{"addon": addon, "content": content, "sha": sha})
	}
	fmt.Print(content)
	return nil
}
