package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/clientcmd"
)

func (m gitopsUIModel) loadStatusCmd() tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		rows, err := fetchGitopsStatusRows(cfg)
		return gitopsStatusLoadedMsg{rows: rows, err: err}
	}
}

func fetchGitopsStatusRows(cfg runtimeConfig) ([]gitopsStatusRow, error) {
	restCfg, err := clientcmd.BuildConfigFromFlags("", cfg.KubeconfigPath)
	if err != nil {
		return nil, err
	}
	dc, err := dynamic.NewForConfig(restCfg)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	gvr := schema.GroupVersionResource{Group: "argoproj.io", Version: "v1alpha1", Resource: "applications"}
	list, _ := dc.Resource(gvr).Namespace("argocd").List(ctx, metav1.ListOptions{})

	argoApps := map[string]gitopsStatusRow{}
	if list != nil {
		for _, app := range list.Items {
			name := app.GetName()
			sync := nestedStringDefault(app.Object, "Unknown", "status", "sync", "status")
			health := nestedStringDefault(app.Object, "Unknown", "status", "health", "status")
			cat := "managed"
			if gitopsBootstrapAddons[name] {
				cat = "bootstrap"
			}
			argoApps[name] = gitopsStatusRow{name: name, argoSync: sync, argoHealth: health, category: cat}
		}
	}

	addonStatuses, _ := fetchAddonStatus(cfg)
	seen := map[string]bool{}
	var rows []gitopsStatusRow

	for name, row := range argoApps {
		rows = append(rows, row)
		seen[name] = true
		if strings.HasPrefix(name, "proxkube-") {
			seen[strings.TrimPrefix(name, "proxkube-")] = true
		}
	}
	for _, s := range addonStatuses {
		if s.Status != "installed" || seen[s.Name] {
			continue
		}
		cat := "unmanaged"
		if gitopsBootstrapAddons[s.Name] {
			cat = "bootstrap"
		}
		rows = append(rows, gitopsStatusRow{name: s.Name, argoSync: "—", argoHealth: "—", category: cat})
	}

	sort.Slice(rows, func(i, j int) bool {
		ord := map[string]int{"bootstrap": 0, "managed": 1, "unmanaged": 2}
		if rows[i].category != rows[j].category {
			return ord[rows[i].category] < ord[rows[j].category]
		}
		return rows[i].name < rows[j].name
	})
	return rows, nil
}

func gitopsStreamSetup(cfg runtimeConfig, cfgPath string) tea.Cmd {
	r, w, pipeErr := os.Pipe()
	if pipeErr != nil {
		return func() tea.Msg { return gitopsDoneMsg{err: fmt.Errorf("pipe: %w", pipeErr)} }
	}

	errCh := make(chan error, 1)
	go func() {
		old := os.Stdout
		os.Stdout = w
		defer func() {
			w.Close()
			os.Stdout = old
		}()
		errCh <- runGitopsSetup(cfg, cfgPath, gitopsSetupOptions{SyncMode: "preserve", NoEnforcePrompt: true})
	}()

	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
	var allLines []string

	var reader tea.Cmd
	reader = func() tea.Msg {
		if scanner.Scan() {
			allLines = append(allLines, scanner.Text())
			return gitopsLineMsg(scanner.Text())
		}
		var rest strings.Builder
		_, _ = io.Copy(&rest, r)
		r.Close()
		for _, l := range strings.Split(strings.TrimRight(rest.String(), "\n"), "\n") {
			if l != "" {
				allLines = append(allLines, l)
			}
		}
		return gitopsDoneMsg{err: <-errCh}
	}
	return reader
}

func (m gitopsUIModel) checkEnforcePrereqCmd() tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		err := checkGitopsEnforcePrereqs(cfg)
		if err != nil {
			return gitopsEnforcePrereqMsg{ok: false, err: err.Error()}
		}
		return gitopsEnforcePrereqMsg{ok: true}
	}
}

func (m gitopsUIModel) saveEnforceCmd(enable bool) tea.Cmd {
	cfgPath := m.cfgPath
	return func() tea.Msg {
		if cfgPath == "" {
			return gitopsEnforceSavedMsg{err: fmt.Errorf("no config path — set GITOPS_ENFORCE manually")}
		}
		val := "false"
		if enable {
			val = "true"
		}
		return gitopsEnforceSavedMsg{err: upsertEnvValue(cfgPath, "GITOPS_ENFORCE", val)}
	}
}

func (m gitopsUIModel) syncRowCmd(appName string) tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		err := triggerArgoSync(cfg, appName)
		return gitopsSyncRowDoneMsg{appName: appName, err: err}
	}
}

func (m gitopsUIModel) syncAllCmd() tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		count, err := triggerArgoSyncAll(cfg)
		return gitopsSyncAllDoneMsg{count: count, err: err}
	}
}

func (m gitopsUIModel) loadHistoryCmd(appName string) tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		rows, err := getArgoHistory(cfg, appName)
		return gitopsHistoryLoadedMsg{addon: appName, rows: rows, err: err}
	}
}

func (m gitopsUIModel) rollbackCmd(appName string, historyID int64) tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		err := triggerArgoRollback(cfg, appName, historyID)
		return gitopsRollbackDoneMsg{err: err}
	}
}

func (m gitopsUIModel) fetchValuesCmd(addon string) tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		content, sha, err := fetchAddonValuesFromGitea(cfg, addon)
		return gitopsValuesFetchedMsg{addon: addon, content: content, sha: sha, err: err}
	}
}

func (m gitopsUIModel) saveValuesCmd(addon, content, sha string) tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		err := commitAddonValuesToGitea(cfg, addon, content, sha)
		if err != nil {
			return gitopsValuesSavedMsg{err: err}
		}
		// Trigger ArgoCD sync so the new values are applied
		_ = triggerArgoSync(cfg, "proxkube-"+addon)
		return gitopsValuesSavedMsg{err: nil}
	}
}

// ── update ────────────────────────────────────────────────────────────────────
