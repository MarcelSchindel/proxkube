package main

// addon_ui_cmds.go — async tea.Cmds for the Addon Manager view.

import (
	"bufio"
	"io"
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

func (a addonUIModel) loadCmd() tea.Cmd {
	cfg := a.cfg
	return func() tea.Msg {
		rows, err := fetchAddonStatus(cfg)
		return addonListResultMsg{rows: rows, err: err}
	}
}

func fetchVersionsCmd(rows []addonRow) tea.Cmd {
	return func() tea.Msg {
		versions := fetchLatestHelmVersions(rows)
		return addonVersionsMsg{versions: versions}
	}
}

// addonOpCmd runs fn() in a goroutine, captures its stdout, returns addonOpResultMsg.
func addonOpCmd(title string, fn func() error) tea.Cmd {
	return func() tea.Msg {
		r, w, pipeErr := os.Pipe()
		if pipeErr != nil {
			return addonOpResultMsg{title: title, lines: []string{"(pipe error: " + pipeErr.Error() + ")"}, err: fn()}
		}
		old := os.Stdout
		os.Stdout = w
		fnErr := fn()
		w.Close()
		os.Stdout = old
		var buf strings.Builder
		_, _ = io.Copy(&buf, r)
		r.Close()
		raw := strings.TrimRight(buf.String(), "\n\r")
		var lines []string
		if raw == "" {
			lines = []string{"(done — no output)"}
		} else {
			lines = strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
		}
		return addonOpResultMsg{title: title, lines: lines, err: fnErr}
	}
}

// addonOpStreamCmd starts fn() in a goroutine and returns a tea.Cmd that reads
// one line from stdout per invocation. Each call returns addonLiveLineMsg until
// the pipe is closed, then returns addonStreamDoneMsg with the full output and error.
// The caller must keep re-issuing the returned tea.Cmd as long as it receives
// addonLiveLineMsg messages (command-chain pattern).
func addonOpStreamCmd(title string, fn func() error) tea.Cmd {
	r, w, pipeErr := os.Pipe()
	if pipeErr != nil {
		// Pipe failed — fall back to the blocking capture approach.
		return addonOpCmd(title, fn)
	}
	old := os.Stdout
	os.Stdout = w

	errCh := make(chan error, 1)
	go func() {
		errCh <- fn()
		w.Close()
		os.Stdout = old
	}()

	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 512*1024), 512*1024)

	var allLines []string

	// read is called once per tea tick — it blocks until the next line is ready.
	// Bubble Tea runs tea.Cmd in a goroutine so this is safe.
	var read tea.Cmd
	read = func() tea.Msg {
		if scanner.Scan() {
			line := scanner.Text()
			allLines = append(allLines, line)
			return addonLiveLineMsg(line)
		}
		r.Close()
		err := <-errCh
		lines := allLines
		if len(lines) == 0 {
			lines = []string{"(no output)"}
		}
		return addonStreamDoneMsg{title: title, lines: lines, err: err}
	}
	return read
}
