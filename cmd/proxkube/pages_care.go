package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/MarcelSchindel/proxkube/internal/addon"
	"github.com/MarcelSchindel/proxkube/internal/advisor"
	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/transfer"
	"github.com/MarcelSchindel/proxkube/internal/ui"
)

// pages_care.go – what helps in daily life: problems with their solution, the
// weekly maintenance, what was done before, and moving to another computer.

// ── problems and solutions ────────────────────────────────────────────────────

func gatherIssues(cfg runtimeConfig) ([]advisor.Issue, error) {
	d := gatherOverview(cfg)
	if d.kubeErr != nil {
		return nil, d.kubeErr
	}
	return d.issues, nil
}

var openProblems = browse("Problems and solutions", "Looking at nodes and programs …", func(cfg runtimeConfig, _ string) (browserData, error) {
	list, err := gatherIssues(cfg)
	if err != nil {
		return browserData{}, err
	}
	d := browserData{empty: "✓ No problems found.", columns: []ui.Column{{Title: "Problem"}, {Title: "Where", Drop: 1}}}
	if len(list) > 0 {
		d.sub = plural(len(list), "problem")
	}
	for _, i := range list {
		st := ui.Warn
		if i.Bad {
			st = ui.Bad
		}
		d.rows = append(d.rows, browserRow{cells: []string{ui.Dot(st) + " " + ui.C(ui.White, i.Title), i.Namespace},
			detail: ui.C(ui.Dim, i.Cause) + "\n" + ui.B(ui.Soft, "→ ") + ui.C(ui.Text, i.Advice), actions: issueActions(i)})
	}
	return d, nil
})

func issueActions(i advisor.Issue) []rowAction {
	page := func(name string, f openFunc) func() tea.Cmd {
		return func() tea.Cmd { return open(name, f) }
	}
	all := map[string]rowAction{
		advisor.Logs:     {label: "Show what it says", note: "log", do: func() tea.Cmd { return open("log", followLog(i.Namespace, i.Pod)) }},
		advisor.LogsPrev: {label: "Show what it said before the crash", note: "log", do: func() tea.Cmd { return open("log-old", oldLog(i.Namespace, i.Pod)) }},
		advisor.Describe: {label: "Show all details", note: "describe", do: func() tea.Cmd { return open("describe", describePage(i.Namespace, i.Pod)) }},
		advisor.Restart:  {label: "Start it again", do: restartAction(i.Namespace, i.Pod)},
		advisor.Nodes:    {label: "Go to the nodes", note: "more memory, or another worker", do: page("nodes", openNodes)},
		advisor.Addons:   {label: "Go to the add-ons", do: page("addons", openAddons)},
		advisor.Config:   {label: "Go to the configuration", do: page("config", openConfig)},
		advisor.Unseal:   {label: "Open Vault", do: page("vault", openVault)},
		advisor.Disks:    {label: "Show how full the disks are", do: page("load", openLoad)},
	}
	out := make([]rowAction, 0, len(i.Help))
	for _, h := range i.Help {
		out = append(out, all[h])
	}
	return out
}

func restartAction(ns, name string) func() tea.Cmd {
	return func() tea.Cmd {
		return open("job", func(cfg runtimeConfig, path string) (screen, tea.Cmd) {
			return job(jobSpec{title: "Start " + name + " again", ask: "The pod ends normally, and Kubernetes starts a new one.", fn: func(say func(string)) error {
				say("→ ending " + ns + "/" + name)
				return restartPod(cfg, ns, name)
			}})(cfg, path)
		})
	}
}

func textPage(lines []string) func(int) []string {
	return func(w int) []string {
		out := make([]string, len(lines))
		for i, l := range lines {
			out[i] = ui.Raw(ui.Text, ui.Cut(strings.ReplaceAll(stripANSI(l), "\t", "    "), w))
		}
		return out
	}
}

func oldLog(ns, name string) openFunc {
	return report(name, "Asking Kubernetes …", func(cfg runtimeConfig, _ string) (reportData, error) {
		out, err := kubectlRunTimeout(cfg, 30*time.Second, "logs", "-n", ns, name, "--all-containers", "--previous", "--tail=300")
		if err != nil {
			return reportData{}, fmt.Errorf("there is no log from before the last start: %w", err)
		}
		return reportData{sub: "before the last crash, the newest line is at the end", plain: true, draw: textPage(strings.Split(strings.TrimRight(out, "\n"), "\n"))}, nil
	})
}

// ── maintenance ───────────────────────────────────────────────────────────────

var openMaintenance = report("Maintenance", "Looking at the plan …", func(cfg runtimeConfig, _ string) (reportData, error) {
	p, err := readMaintenancePlan(cfg)
	noCron := errors.Is(err, errNoCron)
	if err != nil && !noCron {
		return reportData{}, err
	}
	now := func(title string, args ...string) func() tea.Cmd {
		return func() tea.Cmd {
			return openJob(jobSpec{title: title, args: append([]string{"maintenance"}, args...), ask: "This takes some minutes. If a step does not work, it stops there, and nothing after it is changed."})
		}
	}
	d := reportData{sub: "Once a week, by itself", right: ui.C(ui.Dim, "○ off"), keys: []rowAction{
		{key: "n", label: "do it now", do: now("Maintenance")}, {key: "u", label: "now, with updates", do: now("Maintenance with updates", "--updates")}}}
	if !noCron {
		d.keys = append(d.keys, rowAction{key: "w", label: "set the day", do: func() tea.Cmd { return open("maintenance-plan", maintenanceForm(p)) }})
	}
	if p.On {
		d.right = ui.B(ui.Green, "● on")
		d.keys = append(d.keys, rowAction{key: "x", label: "turn off", do: func() tea.Cmd {
			return openJob(jobSpec{title: "No more weekly maintenance", args: []string{"maintenance", "off"}, ask: "You can still start it here."})
		}})
	}
	last := lastMaintenance(cfg)
	d.draw = func(w int) []string {
		var out []string
		for i, s := range []string{"A snapshot of all VMs, the last three are kept", "A backup of the cluster, and a test that it can be restored", fmt.Sprintf("New certificates for Kubernetes, if they end within %d days", certsDue), "If you want: updates of the add-ons"} {
			out = append(out, ui.B(ui.Soft, strconv.Itoa(i+1))+"   "+ui.C(ui.Text, ui.Cut(s, w-4)))
		}
		out = append(out, "")
		switch {
		case noCron:
			out = append(out, ui.Wrap("By itself: "+errNoCron.Error()+".", w)...)
		case p.On:
			out = append(out, ui.KV("By itself", fmt.Sprintf("every %s at %02d:00", weekdays[p.Day], p.Hour), "Updates of add-ons", map[bool]string{true: "yes", false: "no"}[p.Updates]), "")
			out = append(out, ui.Wrap("This computer must be on at that time.", w)...)
		default:
			out = append(out, ui.Wrap("It does not run by itself yet.", w)...)
		}
		if last != nil {
			what := ui.Dot(ui.OK) + " " + ui.C(ui.Text, "fine")
			if !last.OK {
				what = ui.Dot(ui.Bad) + " " + ui.C(ui.Red, "failed at “"+last.Failed+"”")
			}
			out = append(out, "", ui.C(ui.Dim, "Last time, "+last.Time.Local().Format("2006-01-02 15:04"))+"   "+what)
		}
		return out
	}
	return d, nil
})

func maintenanceForm(p maintenancePlan) openFunc {
	updates := "no"
	if p.Updates {
		updates = "yes"
	}
	return form("Weekly maintenance", "By itself", "cron of this computer starts it. The computer must be on at that time and reach the cluster.", "Turn on",
		[]field{{label: "Day", value: weekdays[p.Day], options: weekdays}, {label: "Hour", value: strconv.Itoa(p.Hour), need: true, check: func(s string) string {
			if n, err := strconv.Atoi(s); err != nil || n < 0 || n > 23 {
				return "0 to 23"
			}
			return ""
		}}, {label: "Update the add-ons too", value: updates, options: []string{"no", "yes"}}}, func(v []string) tea.Cmd {
			args := []string{"maintenance", "on", "--day", strconv.Itoa(slices.Index(weekdays, v[0])), "--hour", v[1]}
			if v[2] == "yes" {
				args = append(args, "--updates")
			}
			return openJob(jobSpec{title: "Weekly maintenance", args: args})
		})
}

// ── what was done ─────────────────────────────────────────────────────────────

const historyKept = 100

func historyDir() string { return filepath.Join(proxkubeDir(), "history") }

// keepHistory writes down what a job printed, without the passwords of the
// configuration. Jobs that print new ones are marked private.
func keepHistory(cfg runtimeConfig, m jobUIModel) error {
	state := "failed"
	if m.state == jobOK {
		state = "ok"
	}
	text := strings.Join(m.lines, "\n")
	if m.spec.private {
		text = "What it printed is not kept, it contains a password."
	}
	for k, v := range cfg.RawEnv {
		if v = strings.TrimSpace(v); len(v) >= 6 && core.IsSecretKey(k) {
			text = strings.ReplaceAll(text, v, "••••")
		}
	}
	if err := os.MkdirAll(historyDir(), 0o700); err != nil {
		return err
	}
	name := m.started.UTC().Format("20060102-150405.000") + "-" + state + ".log"
	head := m.spec.title + "\n" + cfg.ClusterName + "\n" + clock(m.took) + "\n"
	if err := os.WriteFile(filepath.Join(historyDir(), name), []byte(head+text+"\n"), 0o600); err != nil {
		return err
	}
	files, err := filepath.Glob(filepath.Join(historyDir(), "*.log"))
	if err == nil && len(files) > historyKept {
		slices.Sort(files)
		for _, f := range files[:len(files)-historyKept] {
			_ = os.Remove(f)
		}
	}
	return err
}

var openHistory = browse("What was done", "", func(runtimeConfig, string) (browserData, error) {
	files, err := filepath.Glob(filepath.Join(historyDir(), "*.log"))
	d := browserData{sub: "From this interface, with everything it printed", empty: "Nothing yet. What you start here is listed with its output.",
		columns: []ui.Column{{Title: "When"}, {Title: "What"}, {Title: "Result"}, {Title: "Took", Right: true, Drop: 1}, {Title: "Cluster", Drop: 2}}}
	slices.Sort(files)
	slices.Reverse(files)
	for _, f := range files {
		b, err := os.ReadFile(f)
		part := strings.SplitN(string(b), "\n", 4)
		base := filepath.Base(f)
		if err != nil || len(part) < 4 || len(base) < 19 {
			continue
		}
		t, err := time.Parse("20060102-150405.000", base[:19])
		if err != nil {
			continue
		}
		res := ui.Dot(ui.OK) + " " + ui.C(ui.Text, "done")
		if strings.HasSuffix(base, "-failed.log") {
			res = ui.Dot(ui.Bad) + " " + ui.C(ui.Red, "failed")
		}
		d.rows = append(d.rows, browserRow{cells: []string{t.Local().Format("2006-01-02 15:04"), ui.C(ui.White, part[0]), res, part[2], part[1]}, actions: []rowAction{{label: "show what it printed", do: func() tea.Cmd {
			return open("history-log", report(part[0], "", func(runtimeConfig, string) (reportData, error) {
				lines := strings.Split(strings.TrimRight(part[3], "\n"), "\n")
				return reportData{sub: t.Local().Format("2006-01-02 15:04"), plain: true, draw: textPage(lines), keys: []rowAction{{key: "c", label: "copy it", do: func() tea.Cmd { return copyText("Output", part[3]) }}}}, nil
			}))
		}}}})
	}
	return d, err
})

// ── earlier configurations ────────────────────────────────────────────────────

var openVersions = browse("Earlier configurations", "", func(_ runtimeConfig, path string) (browserData, error) {
	list, err := core.ConfigVersions(path)
	d := browserData{sub: path, empty: "None yet. From now on, every change keeps the state before it.",
		columns: []ui.Column{{Title: "From"}, {Title: "Age"}, {Title: "Different from now"}}}
	for _, v := range list {
		diff, err := core.DiffConfigs(v.File, path)
		if err != nil {
			continue
		}
		when := v.Time.Format("2006-01-02 15:04:05")
		keys := make([]string, len(diff))
		for i, c := range diff {
			keys[i] = c.Key
		}
		what := strings.Join(keys, ", ")
		if len(diff) == 0 {
			what = ui.C(ui.Dim, "nothing")
		} else if len(diff) > 3 {
			what = plural(len(diff), "setting")
		}
		d.rows = append(d.rows, browserRow{cells: []string{ui.C(ui.White, when), ago(v.Time), what}, actions: []rowAction{
			{label: "Show the differences", do: func() tea.Cmd { return open("version", versionPage(when, diff)) }},
			{label: "Go back to it", note: "the present one is kept too", do: func() tea.Cmd {
				return openJob(jobSpec{title: "Configuration of " + when, reload: true, ask: fmt.Sprintf("%s get the value of %s. A running cluster does not change by this.", plural(len(diff), "setting"), when), fn: func(say func(string)) error {
					if err := core.RestoreConfig(path, v); err != nil {
						return err
					}
					say("✓ " + path)
					return nil
				}})
			}}}})
	}
	return d, err
})

func versionPage(when string, diff []core.ConfigChange) openFunc {
	return report("Configuration of "+when, "", func(runtimeConfig, string) (reportData, error) {
		return reportData{sub: "compared with now", draw: func(w int) []string {
			t := ui.Table{Cursor: -1, Columns: []ui.Column{{Title: "Setting"}, {Title: "Then"}, {Title: "Now"}}}
			for _, c := range diff {
				t.Rows = append(t.Rows, []string{ui.C(ui.White, c.Key), firstNonEmpty(c.Old, "–"), firstNonEmpty(c.New, "–")})
			}
			if len(diff) == 0 {
				return []string{ui.C(ui.Dim, "There is no difference.")}
			}
			return []string{t.Render(w, len(t.Rows)+1)}
		}}, nil
	})
}

// ── move to another computer ──────────────────────────────────────────────────

var openTransfer = report("Move to another computer", "", func(_ runtimeConfig, _ string) (reportData, error) {
	return reportData{sub: "Also to and from proxkube Desktop", keys: []rowAction{{key: "e", label: "write the file", do: func() tea.Cmd { return open("export", exportForm) }}, {key: "i", label: "read a file", do: func() tea.Cmd { return open("import-settings", importSettingsForm) }}},
		draw: func(w int) []string {
			out := ui.Wrap("One file takes along all configurations with your own values for add-ons, the SSH key and the access to the clusters. It is encrypted with a password you choose.", w)
			out = append(out, "")
			return append(out, steps(w, "Here: write the file", "Copy it to the other computer, where proxkube is installed", "There: open this page and read the file")...)
		}}, nil
})

var exportForm = form("Write the file", "To move to another computer", "Whoever has the file and the password has full access to your clusters.", "Write",
	[]field{{label: "File", value: "proxkube.pkbackup", need: true}, {label: "Password", note: "at least 8 characters", need: true, hide: true}, {label: "Once more", need: true, hide: true}}, func(v []string) tea.Cmd {
		if v[1] != v[2] {
			return func() tea.Msg { return toastMsg{text: "The two passwords are not the same", bad: true} }
		}
		return open("job", func(cfg runtimeConfig, path string) (screen, tea.Cmd) {
			return job(jobSpec{title: "Write the file", fn: func(say func(string)) error {
				file := core.ExpandHome(v[0])
				if abs, err := filepath.Abs(path); err == nil && path != "" {
					path = abs
				}
				n, err := transfer.Export(proxkubeDir(), path, file, v[1])
				if err != nil {
					return err
				}
				say("✓ " + plural(n, "cluster") + " in " + file)
				return nil
			}})(cfg, path)
		})
	})

var importSettingsForm = form("Read a file", "From another computer", "Configurations with the same name are replaced. The ones of now are kept under “Earlier configurations”.", "Read",
	[]field{{label: "File", note: "*.pkbackup", need: true}, {label: "Password", need: true, hide: true}}, func(v []string) tea.Cmd {
		return func() tea.Msg {
			r, err := transfer.Import(core.ExpandHome(v[0]), v[1], proxkubeDir(), core.DefaultConfigPath())
			if err != nil {
				return toastMsg{text: err.Error(), bad: true}
			}
			return openMsg{id: "job", make: job(jobSpec{title: "Read the file", reload: true, path: r.Active, done: "Look at Settings → Configuration if something is different on this computer", fn: func(say func(string)) error {
				say(importText(r))
				return nil
			}})}
		}
	})

func importText(r transfer.Result) string {
	var out []string
	for _, c := range r.Configs {
		out = append(out, "✓ "+c)
	}
	for _, k := range r.Kube {
		out = append(out, "✓ access to the cluster: "+k)
	}
	if r.Key != "" {
		out = append(out, "✓ SSH key: "+r.Key)
	}
	if r.Values > 0 {
		out = append(out, "✓ own values for "+plural(r.Values, "add-on"))
	}
	return strings.Join(out, "\n")
}

// ── what still fits, and what needs what ──────────────────────────────────────

type fitRow struct {
	name, label string
	mib         int64
	on          bool
}

// openFits adds up the memory of chosen apps and compares it with what is free.
func openFits(cfg runtimeConfig, path string) (screen, tea.Cmd) {
	var rows []fitRow
	free := int64(-1)
	return browse("What still fits?", "Adding up the memory …", func(cfg runtimeConfig, _ string) (browserData, error) {
		if rows == nil {
			var err error
			if rows, free, err = gatherFits(cfg); err != nil {
				return browserData{}, err
			}
		}
		return fitsPage(rows, free), nil
	})(cfg, path)
}

func gatherFits(cfg runtimeConfig) ([]fitRow, int64, error) {
	rows := []fitRow{}
	status, err := fetchAddonStatus(cfg)
	if err != nil {
		return nil, -1, err
	}
	list := gatherApps(cfg)
	for _, a := range list.Apps {
		if !a.Installed && a.MemMiB > 0 && !a.Addon {
			rows = append(rows, fitRow{name: a.Name, label: a.Label, mib: a.MemMiB})
		}
	}
	for _, r := range status {
		if need := addonMemoryNeedMiB(cfg, r.Name); need > 0 && r.Status != "installed" {
			label := r.Name
			if d := addonByName(r.Name); d != nil {
				label = firstNonEmpty(d.HealthLabel, r.Name)
			}
			rows = append(rows, fitRow{name: r.Name, label: label, mib: need})
		}
	}
	slices.SortFunc(rows, func(a, b fitRow) int { return strings.Compare(strings.ToLower(a.label), strings.ToLower(b.label)) })
	client, err := newKubernetesClient(cfg)
	if err != nil {
		return nil, -1, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	nodes, err := collectNodeMemory(ctx, client)
	if err != nil {
		return nil, -1, err
	}
	free := int64(0)
	for _, n := range nodes {
		free += max(n.Allocatable-n.Used, 0) / mib
	}
	return rows, free, nil
}

func fitsPage(rows []fitRow, free int64) browserData {
	d := browserData{empty: "Everything from the catalog is installed.", columns: []ui.Column{{Title: "App"}, {Title: "Memory", Right: true}}}
	var need int64
	for i := range rows {
		r := &rows[i]
		mark := ui.C(ui.Dim, "○ ")
		if r.on {
			need += r.mib
			mark = ui.B(ui.Green, "● ")
		}
		d.rows = append(d.rows, browserRow{cells: []string{mark + ui.AppTile(r.name) + " " + ui.C(ui.White, r.label), gbOf(r.mib)}, actions: []rowAction{{label: "choose", do: func() tea.Cmd {
			r.on = !r.on
			return func() tea.Msg { return resumedMsg{} }
		}}}})
	}
	rest := free - need - memoryReserveMiB
	switch {
	case need == 0:
		d.notice = "Choose what you would like to install. " + gbOf(free) + " are free in the cluster. The numbers are estimates."
	case rest < 0:
		d.notice = fmt.Sprintf("✗ %s is too much: about %s are missing. Make a VM larger or add a worker.", gbOf(need), gbOf(-rest))
	case rest < 1024:
		d.notice = fmt.Sprintf("▲ %s just fits: only about %.1f GB are left then.", gbOf(need), float64(rest)/1024)
	default:
		d.notice = fmt.Sprintf("✓ %s fits: about %s are left then.", gbOf(need), gbOf(rest))
	}
	return d
}

var openNeeds = browse("What needs what", "Looking at the add-ons …", func(cfg runtimeConfig, _ string) (browserData, error) {
	status, err := fetchAddonStatus(cfg)
	if err != nil {
		return browserData{}, err
	}
	on := map[string]bool{}
	for _, r := range status {
		on[r.Name] = r.Status == "installed"
	}
	needs, neededBy, why := map[string][]string{}, map[string][]string{}, map[string][]string{}
	for _, a := range addon.Registry {
		for _, dep := range addonDeps(a.Name, cfg) {
			if dep.Addon == "" {
				continue
			}
			needs[a.Name] = append(needs[a.Name], dep.Addon)
			neededBy[dep.Addon] = append(neededBy[dep.Addon], a.Name)
			why[a.Name] = append(why[a.Name], "needs "+dep.Addon+": "+dep.Reason)
		}
	}
	d := browserData{sub: "Look here before you remove one", columns: []ui.Column{{Title: "Add-on"}, {Title: "Needs"}, {Title: "Is needed by"}}}
	paint := func(names []string) string {
		out := make([]string, len(names))
		for i, n := range names {
			out[i] = ui.C(ui.Dim, n)
			if on[n] {
				out[i] = ui.C(ui.Green, n)
			}
		}
		return strings.Join(out, ui.C(ui.Dim, ", "))
	}
	for _, installed := range []bool{true, false} {
		for _, a := range addon.Registry {
			if on[a.Name] != installed || needs[a.Name] == nil && neededBy[a.Name] == nil {
				continue
			}
			if why[a.Name] == nil {
				why[a.Name] = []string{"needs no other add-on"}
			}
			d.rows = append(d.rows, browserRow{cells: []string{ui.AppTile(a.Name) + " " + ui.C(map[bool]ui.State{true: ui.OK, false: ui.Off}[installed].Color(), firstNonEmpty(a.HealthLabel, a.Name)), paint(needs[a.Name]), paint(neededBy[a.Name])}, detail: ui.C(ui.Dim, strings.Join(why[a.Name], "\n"))})
		}
	}
	d.notice = "Green: installed."
	return d, nil
})
