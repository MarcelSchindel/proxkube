package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// ─── commands ─────────────────────────────────────────────────────────────────

func (h homelabUIModel) checkCmd() tea.Cmd {
	cfg := h.cfg
	return func() tea.Msg {
		// If the kubeconfig doesn't exist there is no cluster yet.
		if _, err := os.Stat(cfg.KubeconfigPath); os.IsNotExist(err) {
			return hlCheckMsg{clusterExists: false}
		}
		rows, err := fetchAddonStatus(cfg)
		return hlCheckMsg{rows: rows, clusterExists: err == nil, err: err}
	}
}

// approveCSRsCmd runs approveKubeletCSRs in the background and returns
// hlCSRApproveMsg so the update loop can proceed to addon installs.
func approveCSRsCmd(cfg runtimeConfig) tea.Cmd {
	return func() tea.Msg {
		count, names := approveKubeletCSRs(cfg)
		return hlCSRApproveMsg{count: count, names: names}
	}
}

// runSecretsCmd runs `proxkube secrets` in the background — collects every
// addon's generated credentials (Authentik bootstrap pw, Gitea admin, Harbor
// admin, Grafana admin, etc.) and writes them to Vault under
// secret/proxkube/<cluster>/. Triggered automatically when the homelab
// installer reaches the summary screen.
func runSecretsCmd(cfg runtimeConfig) tea.Cmd {
	return func() tea.Msg {
		// Discard stdout — we only care about the side effect (writes to Vault).
		// runSecrets prints status to stdout which is redirected to /dev/null
		// by the parent install pipe; the summary view shows the result.
		err := runSecrets(cfg)
		return hlSecretsDoneMsg{err: err}
	}
}

// drainAndFinalize reads any remaining bytes from r, appends non-empty lines to
// allLines (logging each to logFile when non-nil), waits for the worker error
// from errCh, writes a final log entry, and closes logFile. Returns hlDoneMsg.
func drainAndFinalize(r *os.File, logFile *os.File, allLines *[]string, errCh <-chan error, label string) tea.Msg {
	var rest strings.Builder
	_, _ = io.Copy(&rest, r)
	r.Close()
	for _, l := range strings.Split(strings.TrimRight(rest.String(), "\n"), "\n") {
		if l != "" {
			*allLines = append(*allLines, l)
			if logFile != nil {
				_, _ = fmt.Fprintln(logFile, l)
			}
		}
	}
	installErr := <-errCh
	if logFile != nil {
		if installErr != nil {
			fmt.Fprintf(logFile, "✗ %s: %v\n", label, installErr)
		} else {
			fmt.Fprintf(logFile, "✓ %s\n", label)
		}
		logFile.Close()
	}
	return hlDoneMsg{lines: *allLines, err: installErr}
}

// hlStreamInstall starts runAddonInstall in a background goroutine with stdout
// redirected to a pipe. Returns a tea.Cmd that reads one line per call.
// Store the returned Cmd as h.streamReader and re-issue it on every hlLineMsg
// received (command-chain pattern). The final call returns hlDoneMsg.
// If logPath is non-empty every output line is also appended to that file.
func hlStreamInstall(cfg runtimeConfig, addon string, logPath string) tea.Cmd {
	r, w, pipeErr := os.Pipe()
	if pipeErr != nil {
		return func() tea.Msg {
			err := runAddonInstall(cfg, addon, true)
			return hlDoneMsg{lines: []string{"(pipe error: " + pipeErr.Error() + ")"}, err: err}
		}
	}

	var logFile *os.File
	if logPath != "" {
		logFile, _ = os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if logFile != nil {
			fmt.Fprintf(logFile, "\n── addon: %s ── %s\n", addon, time.Now().Format(time.RFC3339))
		}
	}

	errCh := make(chan error, 1)
	go func() {
		old := os.Stdout
		os.Stdout = w
		var fnErr error
		defer func() {
			w.Close()
			os.Stdout = old
			errCh <- fnErr
		}()
		fnErr = runAddonInstall(cfg, addon, true)
	}()

	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
	allLines := []string{}

	return func() tea.Msg {
		if scanner.Scan() {
			line := scanner.Text()
			allLines = append(allLines, line)
			if logFile != nil {
				_, _ = fmt.Fprintln(logFile, line)
			}
			return hlLineMsg(line)
		}
		return drainAndFinalize(r, logFile, &allLines, errCh, addon)
	}
}

// hlStreamCluster runs the full cluster bootstrap (VMs + Kubernetes) in a
// background goroutine with stdout redirected to a pipe. Because the pipe is
// not a TTY, runInstallNative automatically falls back to plainInstallReporter
// which writes plain-text progress lines to stdout — exactly what we want.
// Returns a tea.Cmd that reads one line per call (command-chain pattern).
// If logPath is non-empty every output line is also appended to that file.
func hlStreamCluster(cfg runtimeConfig, cfgPath string, logPath string) tea.Cmd {
	r, w, pipeErr := os.Pipe()
	if pipeErr != nil {
		return func() tea.Msg {
			err := runInstallNative(cfg, cfgPath, installOptions{})
			return hlDoneMsg{lines: []string{"(pipe error: " + pipeErr.Error() + ")"}, err: err}
		}
	}

	var logFile *os.File
	if logPath != "" {
		logFile, _ = os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	}

	errCh := make(chan error, 1)
	go func() {
		old := os.Stdout
		os.Stdout = w
		var fnErr error
		defer func() {
			w.Close()
			os.Stdout = old
			errCh <- fnErr
		}()
		fnErr = runInstallNative(cfg, cfgPath, installOptions{})
	}()

	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
	var allLines []string

	return func() tea.Msg {
		if scanner.Scan() {
			line := scanner.Text()
			allLines = append(allLines, line)
			if logFile != nil {
				_, _ = fmt.Fprintln(logFile, line)
			}
			return hlLineMsg(line)
		}
		var rest strings.Builder
		_, _ = io.Copy(&rest, r)
		r.Close()
		for _, l := range strings.Split(strings.TrimRight(rest.String(), "\n"), "\n") {
			if l != "" {
				allLines = append(allLines, l)
				if logFile != nil {
					_, _ = fmt.Fprintln(logFile, l)
				}
			}
		}
		if logFile != nil {
			logFile.Close()
		}
		return hlDoneMsg{lines: allLines, err: <-errCh}
	}
}

// ─── cluster phase helpers ────────────────────────────────────────────────────

// clusterStepEmoji maps a step name to a representative emoji.
func clusterStepEmoji(name string) string {
	n := strings.ToLower(name)
	switch {
	case strings.Contains(n, "ssh keypair") || strings.Contains(n, "ensure ssh"):
		return "🔑"
	case strings.Contains(n, "bridge") || strings.Contains(n, "nat") || strings.Contains(n, "network"):
		return "🌐"
	case strings.Contains(n, "preflight") || strings.Contains(n, "vmid"):
		return "🔍"
	case strings.Contains(n, "template"):
		return "📋"
	case strings.Contains(n, "create vm"):
		return "🖥"
	case strings.Contains(n, "start vm"):
		return "🚀"
	case strings.Contains(n, "wait for ssh") || strings.Contains(n, "ssh reach"):
		return "📡"
	case strings.Contains(n, "load balancer") || strings.Contains(n, "haproxy"):
		return "⚖"
	case strings.Contains(n, "kubernetes package"):
		return "📦"
	case strings.Contains(n, "control plane"):
		return "☸"
	case strings.Contains(n, "cni"):
		return "🔗"
	case strings.Contains(n, "join"):
		return "🔗"
	case strings.Contains(n, "certificate") || strings.Contains(n, "csr"):
		return "🔐"
	case strings.Contains(n, "nodes ready") || strings.Contains(n, "all nodes"):
		return "⏳"
	case strings.Contains(n, "label") || strings.Contains(n, "taint"):
		return "🏷"
	case strings.Contains(n, "fetch kubeconfig") || strings.Contains(n, "kubeconfig to local"):
		return "📁"
	case strings.Contains(n, "upload") || (strings.Contains(n, "kubeconfig") && strings.Contains(n, "proxmox")):
		return "💻"
	case strings.Contains(n, "helm"):
		return "🔧"
	case strings.Contains(n, "inventory"):
		return "📝"
	case strings.Contains(n, "destroy") || strings.Contains(n, "reinstall"):
		return "🗑"
	default:
		return "⚙"
	}
}

// parsePlanAnnounceLine handles "[plan N/M] name" lines — pre-announced steps
// emitted by plainInstallReporter.Header. Returns (h, true) when matched.
func (h homelabUIModel) parsePlanAnnounceLine(line string) (homelabUIModel, bool) {
	if !strings.HasPrefix(line, "[plan ") {
		return h, false
	}
	end := strings.Index(line, "]")
	if end <= 0 {
		return h, true
	}
	parts := strings.SplitN(line[6:end], "/", 2)
	if len(parts) != 2 {
		return h, true
	}
	n, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	m, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || n < 1 || m < 1 {
		return h, true
	}
	name := strings.TrimSpace(line[end+1:])
	h.clusterTotal = m
	for len(h.clusterSteps) < m {
		h.clusterSteps = append(h.clusterSteps, hlClusterStep{})
	}
	if h.clusterSteps[n-1].name == "" {
		h.clusterSteps[n-1].name = name
		h.clusterSteps[n-1].emoji = clusterStepEmoji(name)
	}
	return h, true
}

// parseProgressLine handles "[N/M] Step Name ..." lines — step progress markers.
// Returns (h, true) when matched and successfully parsed.
func (h homelabUIModel) parseProgressLine(line string) (homelabUIModel, bool) {
	if !strings.HasPrefix(line, "[") {
		return h, false
	}
	end := strings.Index(line, "]")
	if end <= 1 {
		return h, false
	}
	parts := strings.SplitN(line[1:end], "/", 2)
	if len(parts) != 2 {
		return h, false
	}
	n, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	m, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || n < 1 || m < 1 {
		return h, false
	}
	rest := strings.TrimSpace(line[end+1:])
	name := strings.TrimSuffix(rest, " ...")
	name = strings.TrimSuffix(name, "...")
	h.clusterTotal = m
	h.clusterCur = n - 1
	for len(h.clusterSteps) < m {
		h.clusterSteps = append(h.clusterSteps, hlClusterStep{})
	}
	if h.clusterSteps[n-1].name == "" {
		h.clusterSteps[n-1].name = name
		h.clusterSteps[n-1].emoji = clusterStepEmoji(name)
	}
	return h, true
}

// parseDoneLine handles "  ✓ Step Name (Xs)" lines — marks the matching step done.
func (h homelabUIModel) parseDoneLine(line string) homelabUIModel {
	content := strings.TrimPrefix(line, "  ✓ ")
	if idx := strings.LastIndex(content, " ("); idx > 0 {
		content = content[:idx]
	}
	for i := range h.clusterSteps {
		sn := h.clusterSteps[i].name
		if sn != "" && (strings.HasPrefix(content, sn) || strings.HasPrefix(sn, content)) {
			h.clusterSteps[i].done = true
			return h
		}
	}
	if h.clusterCur < len(h.clusterSteps) {
		h.clusterSteps[h.clusterCur].done = true
	}
	return h
}

// parseClusterLine updates clusterSteps based on plainInstallReporter output:
//
//	[N/M] Step Name ...   → sets clusterCur=N-1, grows slice to M, records name+emoji
//	  ✓ Step Name (Xs)    → marks step done
//	  ✗ Step Name ...     → marks step failed
func (h homelabUIModel) parseClusterLine(line string) homelabUIModel {
	// [plan N/M] name — pre-announce all steps upfront.
	if h2, ok := h.parsePlanAnnounceLine(line); ok {
		return h2
	}
	// [N/M] Step Name ... — step progress.
	if h2, ok := h.parseProgressLine(line); ok {
		return h2
	}
	// "  ✓ " — step done.
	if strings.HasPrefix(line, "  ✓ ") {
		return h.parseDoneLine(line)
	}
	// "  ✗ " — step failed.
	if strings.HasPrefix(line, "  ✗ ") {
		if h.clusterCur < len(h.clusterSteps) {
			h.clusterSteps[h.clusterCur].failed = true
			h.clusterSteps[h.clusterCur].done = true
		}
	}
	return h
}
