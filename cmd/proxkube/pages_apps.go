package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/MarcelSchindel/proxkube/internal/addon/values"
	"github.com/MarcelSchindel/proxkube/internal/apps"
	gitopspkg "github.com/MarcelSchindel/proxkube/internal/gitops"
	secretspkg "github.com/MarcelSchindel/proxkube/internal/observability/secrets"
	"github.com/MarcelSchindel/proxkube/internal/ui"
)

// pages_apps.go – the section Apps.

func gbOf(mib int64) string {
	if mib <= 0 {
		return ""
	}
	return fmt.Sprintf("%.1f GB", float64(mib)/1024)
}

// ── catalog ───────────────────────────────────────────────────────────────────

var openApps = browse("Apps", "Looking at the catalog …", func(cfg runtimeConfig, _ string) (browserData, error) {
	list := gatherApps(cfg)
	d := browserData{columns: []ui.Column{{Title: "App"}, {Title: "State"}, {Title: "Kind", Drop: 2}, {Title: "Memory", Right: true}, {Title: "Address", Drop: 1}},
		actions: []rowAction{{key: "c", label: "own container", do: func() tea.Cmd { return open("own", openOwnApp) }}, {key: "b", label: "bundles", do: func() tea.Cmd { return open("bundles", openBundles) }}}}
	if list.FreeMiB >= 0 {
		d.sub = gbOf(list.FreeMiB) + " memory free"
	}
	slices.SortStableFunc(list.Apps, func(a, b appListEntry) int { // what runs comes first
		if a.Installed != b.Installed {
			return map[bool]int{true: -1, false: 1}[a.Installed]
		}
		return strings.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label))
	})
	for _, a := range list.Apps {
		state := ui.C(ui.Dim, "–")
		switch {
		case a.Installed && a.Ready:
			state = ui.Dot(ui.OK) + " " + ui.C(ui.Text, "running")
		case a.Installed:
			state = ui.Dot(ui.Warn) + " " + ui.C(ui.Amber, "starting "+a.Pods)
		}
		d.rows = append(d.rows, browserRow{cells: []string{ui.AppTile(a.Name) + " " + ui.C(ui.White, a.Label), state, a.Category, gbOf(a.MemMiB), a.URL}, detail: appDetail(a), actions: appActions(a, list.FreeMiB)})
	}
	return d, nil
})

func appDetail(a appListEntry) string {
	lines := []string{ui.C(ui.Text, a.Description)}
	if a.Note != "" {
		lines = append(lines, ui.C(ui.Dim, a.Note))
	}
	return strings.Join(lines, "\n")
}

func appActions(a appListEntry, free int64) []rowAction {
	name := a.Name
	if !a.Installed {
		ask := a.Description
		if a.MemMiB > 0 {
			ask += fmt.Sprintf("\n\nIt needs about %s memory.", gbOf(a.MemMiB))
			if free >= 0 && a.MemMiB > free {
				ask += fmt.Sprintf(" Only %s are free, so it will probably not start.", gbOf(free))
			}
		}
		if a.Note != "" {
			ask += "\n\n" + a.Note
		}
		return []rowAction{{label: "Install", do: func() tea.Cmd {
			return openJob(jobSpec{title: "Install " + a.Label, args: []string{"app", "install", name}, ask: ask, done: "Address and login: Apps → Logins"})
		}}}
	}
	out := []rowAction{{label: "Show the login", do: func() tea.Cmd { return open("secrets", openLogins) }},
		{label: "Show what it says", note: "log", do: func() tea.Cmd { return open("pod-logs", programsIn(name)) }}}
	if a.URL != "" {
		out = append([]rowAction{{label: "Copy the address", note: a.URL, do: func() tea.Cmd { return copyText("Address", a.URL) }}}, out...)
	}
	if !a.Custom {
		out = append(out, rowAction{label: "Install again", note: "repairs it, the data stays", do: func() tea.Cmd {
			return openJob(jobSpec{title: "Install " + a.Label + " again", args: []string{"app", "install", name}, ask: "Settings and version are applied again. The data and the login stay."})
		}})
	}
	if !a.Addon && len(a.Components) > 0 {
		out = append(out, updateApp(name, a.Label))
	}
	if !a.Addon {
		out = append(out, rowAction{label: "Remove, keep the data", note: "a later install finds it again", do: func() tea.Cmd {
			return openJob(jobSpec{title: "Remove " + a.Label, args: []string{"app", "remove", name, "--keep-data"}, ask: "The app stops. Its volumes and its login stay in the cluster."})
		}})
	}
	return append(out, rowAction{label: "Remove with all data", danger: true, do: func() tea.Cmd {
		return openJob(jobSpec{title: "Remove " + a.Label, args: []string{"app", "remove", name}, danger: true, word: name, ask: "The app is deleted with everything you have stored in it."})
	}})
}

var openBundles = browse("Bundles", "Looking at the catalog …", func(runtimeConfig, string) (browserData, error) {
	d := browserData{sub: "Several apps that go together", columns: []ui.Column{{Title: "Bundle"}, {Title: "Contains"}}}
	for _, b := range apps.Bundles() {
		d.rows = append(d.rows, browserRow{cells: []string{b.Label, strings.Join(b.Items, ", ")}, detail: ui.C(ui.Text, b.Description), actions: []rowAction{{label: "Install all", do: func() tea.Cmd {
			spec := jobSpec{title: "Install " + b.Label, ask: b.Description + "\n\nOne after the other: " + strings.Join(b.Items, ", ") + "."}
			for i, it := range b.Items {
				args := []string{"app", "install", it}
				if addonByName(it) != nil {
					args[0] = "addon"
				}
				if i == 0 {
					spec.args = args
				} else {
					spec.more = append(spec.more, args)
				}
			}
			return openJob(spec)
		}}}})
	}
	return d, nil
})

func splitList(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' })
}

var openOwnApp = form("Own container", "Any image, or a docker-compose file", "Give an image with its port, or the path of a compose file. Volumes and the address are set up by proxkube.", "Install",
	[]field{{label: "Name", need: true, check: nodeName}, {label: "Image", note: "such as nginx:1.29"}, {label: "Compose file", note: "instead of an image"},
		{label: "Ports", note: "such as 80, the first one gets the address"}, {label: "Folders to keep", note: "such as /data or /data=10Gi, separated by spaces"}, {label: "Settings", note: "KEY=VALUE, separated by spaces"}},
	func(v []string) tea.Cmd {
		args := []string{"app", "deploy", "--name", v[0]}
		if v[2] != "" {
			args = append(args, "--compose", v[2])
		} else {
			args = append(args, "--image", v[1])
			for flag, list := range map[string]string{"--port": v[3], "--volume": v[4], "--env": v[5]} {
				for _, x := range splitList(list) {
					args = append(args, flag, x)
				}
			}
		}
		return openJob(jobSpec{title: "Install " + v[0], args: args})
	})

// ── add-ons ───────────────────────────────────────────────────────────────────

var openAddons = browse("Add-ons", "Looking at the cluster …", func(cfg runtimeConfig, _ string) (browserData, error) {
	rows, err := fetchAddonStatus(cfg)
	if err != nil {
		return browserData{}, err
	}
	d := browserData{columns: []ui.Column{{Title: "Add-on"}, {Title: "State"}, {Title: "Group", Drop: 1}, {Title: "Version", Drop: 2}, {Title: "Memory", Right: true}},
		actions: []rowAction{{key: "u", label: "updates", do: func() tea.Cmd { return open("updates", openUpdates) }}}}
	n := 0
	for _, r := range rows {
		def := addonByName(r.Name)
		label, group := r.Name, ""
		if def != nil {
			label, group = firstNonEmpty(def.HealthLabel, r.Name), def.HealthCategory
		}
		state := ui.C(ui.Dim, "–")
		if r.Status == "installed" {
			n++
			state = ui.Dot(ui.OK) + " " + ui.C(ui.Text, "installed")
		}
		d.rows = append(d.rows, browserRow{cells: []string{ui.AppTile(r.Name) + " " + ui.C(ui.White, label), state, group, r.InstalledVersion, gbOf(addonMemoryNeedMiB(cfg, r.Name))}, actions: addonActions(cfg, r, label)})
	}
	d.sub = fmt.Sprintf("%d of %d installed", n, len(rows))
	return d, nil
})

func addonActions(cfg runtimeConfig, r addonRow, label string) []rowAction {
	name := r.Name
	show := rowAction{label: "Show the values", note: "what Helm gets", do: func() tea.Cmd {
		return openJob(jobSpec{title: "Values of " + label, args: []string{"addon", "values", name}})
	}}
	edit := rowAction{label: "Set your own values", note: "opens your editor", do: func() tea.Cmd { return editValues(name) }}
	if r.Status != "installed" {
		return []rowAction{{label: "Install", do: func() tea.Cmd { return open("job", installAddon(name, label)) }}, show, edit}
	}
	if name == "alertmanager" { // a part of monitoring, it cannot be updated or removed alone
		return []rowAction{{label: "Apply the receivers", note: "Discord or Slack, from the configuration", do: func() tea.Cmd {
			return openJob(jobSpec{title: "Receivers of Alertmanager", args: []string{"addon", "install", name}, ask: "Alerts then go to the address in Settings → Configuration → Monitoring."})
		}}, {label: "Show what it says", note: "log", do: func() tea.Cmd { return open("pod-logs", programsIn("monitoring")) }}}
	}
	out := []rowAction{{label: "Update", note: "newest version, settings again", do: func() tea.Cmd {
		return openJob(jobSpec{title: "Update " + label, args: []string{"addon", "upgrade", name}, snap: name, ask: label + " gets the newest version of its chart. It can restart. Passwords stay."})
	}}, {label: "Show what it says", note: "log", do: func() tea.Cmd { return open("pod-logs", programsIn(addonNamespace(name))) }}, show, edit,
		{label: "Apply the values", note: "after a change", do: func() tea.Cmd {
			return openJob(jobSpec{title: "Apply the values of " + label, args: []string{"addon", "install", name}, snap: name, ask: label + " is installed again with all values. It can restart."})
		}}}
	if isExposableAddon(name) {
		to, what := "tailnet", "Only reachable over Tailscale"
		if resolveAddonExposure(cfg, name) == exposureTailnet {
			to, what = "public", "Reachable from the internet"
		}
		out = append(out, rowAction{label: what, do: func() tea.Cmd {
			return openJob(jobSpec{title: "Change who can reach " + label, args: []string{"addon", "expose", name, to}, ask: what + "."})
		}})
	}
	spec := jobSpec{title: "Remove " + label, args: []string{"addon", "remove", name}, stdin: "yes\n", snap: name, ask: label + " is removed from the cluster."}
	if needsDangerConfirm(name) {
		spec.danger, spec.word, spec.ask = true, name, label+" is removed with everything that is stored in it."
	}
	return append(out, rowAction{label: "Remove", danger: true, do: func() tea.Cmd { return openJob(spec) }})
}

// installAddon looks at what the add-on needs before it asks.
func installAddon(name, label string) openFunc {
	return func(cfg runtimeConfig, path string) (screen, tea.Cmd) {
		spec := jobSpec{title: "Install " + label, args: []string{"addon", "install", name}, snap: name, ask: label + " is installed in the cluster.", done: "Address and login: Apps → Logins"}
		if need := addonMemoryNeedMiB(cfg, name); need > 0 {
			spec.ask += " It needs about " + gbOf(need) + " memory."
		}
		for _, dep := range addonDeps(name, cfg) {
			spec.ask += "\n" + ui.C(ui.Dim, "· needs "+firstNonEmpty(dep.Addon, dep.EnvKey)+": "+dep.Reason)
		}
		return job(spec)(cfg, path)
	}
}

func editValues(name string) tea.Cmd {
	file := values.OverridePath(name)
	if file == "" {
		return func() tea.Msg { return toastMsg{text: "There is no configuration yet", bad: true} }
	}
	return editFile(file, "Saved. Now use “Apply the values”", "# Your own Helm values for "+name+". They win over the ones of proxkube.\n")
}

// editFile opens the editor of the user.
func editFile(file, saved, template string) tea.Cmd {
	if _, err := os.Stat(file); err != nil {
		if err := errors.Join(os.MkdirAll(filepath.Dir(file), 0o700), os.WriteFile(file, []byte(template), 0o600)); err != nil {
			return func() tea.Msg { return toastMsg{text: err.Error(), bad: true} }
		}
	}
	return tea.ExecProcess(editorCommand(file), func(err error) tea.Msg {
		if err != nil {
			return toastMsg{text: "Editor: " + err.Error() + ". The file is " + file, bad: true}
		}
		return toastMsg{text: saved}
	})
}

func editorCommand(file string) *exec.Cmd {
	editor := strings.Fields(firstNonEmpty(os.Getenv("VISUAL"), os.Getenv("EDITOR"), "nano"))
	return exec.Command(editor[0], append(editor[1:], file)...) //nolint:gosec // the user's own editor
}

// ── logins, addresses, volumes ────────────────────────────────────────────────

func isSecretKey(k string) bool {
	k = strings.ToLower(k)
	return strings.Contains(k, "pass") || strings.Contains(k, "token") || strings.Contains(k, "secret") || strings.Contains(k, "key")
}

var openLogins = browse("Logins", "Fetching addresses and passwords …", func(cfg runtimeConfig, _ string) (browserData, error) {
	d := browserData{sub: "⏎ copies, nothing is shown on the screen", empty: "Nothing that needs a login is installed yet.", columns: []ui.Column{{Title: "App"}, {Title: "Address"}, {Title: "User"}, {Title: "Password"}}}
	sections := secretspkg.BuildPlain(cfg, secretsDeps())
	slices.SortStableFunc(sections, func(a, b secretspkg.Section) int { // what is no app comes last
		return map[bool]int{true: 1}[a.Title == "kubectl"] - map[bool]int{true: 1}[b.Title == "kubectl"]
	})
	for _, sec := range sections {
		row := browserRow{cells: []string{ui.C(ui.White, sec.Title), "", "", ""}}
		for _, r := range sec.Rows {
			if r.Value == "" || r.IsCmd {
				continue
			}
			switch {
			case strings.HasPrefix(r.Value, "http") && row.cells[1] == "":
				row.cells[1] = r.Value
			case isSecretKey(r.Key):
				row.cells[3] = ui.C(ui.Dim, "••••••••")
			case strings.Contains(strings.ToLower(r.Key), "user"):
				row.cells[2] = r.Value
			}
			row.actions = append(row.actions, rowAction{label: "Copy: " + r.Key, do: func() tea.Cmd { return copyText(r.Key, r.Value) }})
		}
		row.actions = append(row.actions, rowAction{label: "Show everything", note: "also the passwords", do: func() tea.Cmd { return open("login", showLogin(sec)) }})
		d.rows = append(d.rows, row)
	}
	return d, nil
})

func showLogin(sec secretspkg.Section) openFunc {
	return report(sec.Title, "", func(runtimeConfig, string) (reportData, error) {
		return reportData{plain: true, draw: func(int) []string {
			var kv []string
			for _, r := range sec.Rows {
				if r.Key != "" {
					kv = append(kv, r.Key, r.Value)
				}
			}
			return []string{ui.KV(kv...)}
		}}, nil
	})
}

var openIngress = browse("Addresses", "Looking for addresses …", func(cfg runtimeConfig, _ string) (browserData, error) {
	list, err := gatherIngresses(cfg)
	d := browserData{sub: plural(len(list.Rows), "address") + "", empty: "No app has an address yet. Set a domain under Settings → Configuration.", columns: []ui.Column{{Title: "Address"}, {Title: "App"}, {Title: "Certificate"}, {Title: "From", Drop: 1}}}
	if n := len(list.Rows); n != 1 {
		d.sub = fmt.Sprintf("%d addresses", n)
	}
	for _, r := range list.Rows {
		cert := ui.Dot(ui.Warn) + " " + ui.C(ui.Amber, "none, not encrypted")
		switch {
		case r.TLS && !r.CertKnown:
			cert = ui.Dot(ui.Warn) + " " + ui.C(ui.Amber, "not there yet")
		case r.CertKnown && r.DaysLeft < 0:
			cert = ui.Dot(ui.Bad) + " " + ui.C(ui.Red, "expired")
		case r.CertKnown:
			st := ui.OK
			if r.DaysLeft < 14 {
				st = ui.Warn
			}
			cert = ui.Dot(st) + " " + ui.C(ui.Text, fmt.Sprintf("%d days left", r.DaysLeft))
		}
		url := "https://" + r.Host
		d.rows = append(d.rows, browserRow{cells: []string{ui.Raw(ui.White, r.Host), r.Namespace, cert, r.Issuer}, actions: []rowAction{{label: "copy the address", do: func() tea.Cmd { return copyText("Address", url) }}}})
	}
	return d, err
})

var openVolumes = browse("Volumes", "Looking for volumes …", func(cfg runtimeConfig, _ string) (browserData, error) {
	list, err := gatherPVCs(cfg)
	d := browserData{sub: plural(len(list.Rows), "volume"), empty: "No app stores anything yet.", columns: []ui.Column{{Title: "App"}, {Title: "Volume"}, {Title: "Size", Right: true}, {Title: "State"}, {Title: "Copies"}, {Title: "Storage", Drop: 1}}}
	copies := map[string]string{}
	if vols, err := longhornVolumes(cfg); err == nil {
		for _, v := range vols {
			copies[v.Name] = map[string]string{"healthy": ui.Dot(ui.OK) + " " + ui.C(ui.Text, "all there"), "degraded": ui.Dot(ui.Warn) + " " + ui.C(ui.Amber, "some missing"), "faulted": ui.Dot(ui.Bad) + " " + ui.C(ui.Red, "none usable")}[v.Robustness]
		}
	}
	for _, r := range list.Rows {
		st := ui.Dot(ui.OK) + " " + ui.C(ui.Text, "in place")
		if r.Status != "Bound" {
			st = ui.Dot(ui.Warn) + " " + ui.C(ui.Amber, strings.ToLower(r.Status))
		}
		d.rows = append(d.rows, browserRow{cells: []string{ui.AppTile(r.Namespace) + " " + ui.Raw(ui.White, r.Namespace), r.Name, r.Capacity, st, copies[r.Namespace+"/"+r.Name], r.StorageClass}})
	}
	return d, err
})

// ── Git ───────────────────────────────────────────────────────────────────────

var openGitops = browse("Apps from Git", "Comparing with Git …", func(cfg runtimeConfig, _ string) (browserData, error) {
	ctx, cancel := gitopsContext()
	defer cancel()
	st, err := gitopspkg.GetStatus(ctx, cfg, buildGitopsDeps())
	if err != nil {
		return browserData{}, err
	}
	d := browserData{empty: "GitOps is off. Apps → Set up Git shows what it would do.", columns: []ui.Column{{Title: "Add-on"}, {Title: "Same as in Git"}, {Title: "Health"}, {Title: "How"}}}
	if !st.On {
		return d, nil
	}
	d.sub = plural(len(st.Apps), "add-on")
	d.actions = []rowAction{{key: "a", label: "compare all now", do: func() tea.Cmd {
		return openJob(jobSpec{title: "Compare all with Git", args: []string{"gitops", "sync", "--all"}})
	}}, {key: "x", label: "switch off", do: func() tea.Cmd {
		return openJob(jobSpec{title: "Switch GitOps off", args: []string{"gitops", "off"}, ask: "All apps keep running as they are, and the repository stays in Gitea."})
	}}}
	for _, g := range []gitopspkg.Group{gitopspkg.Apps, gitopspkg.Base} {
		for _, a := range st.Apps {
			if a.Group == g {
				d.rows = append(d.rows, gitopsRow(a))
			}
		}
	}
	for _, o := range st.Outside {
		d.rows = append(d.rows, browserRow{cells: []string{ui.Raw(ui.White, o.Addon), ui.C(ui.Dim, "–"), ui.C(ui.Dim, "–"), ui.C(ui.Dim, "not in Git")}, detail: o.Why})
	}
	return d, nil
})

func gitopsRow(a gitopspkg.AppState) browserRow {
	sync, health, how := ui.Dot(ui.OK)+" "+ui.C(ui.Text, "yes"), ui.Dot(ui.OK)+" "+ui.C(ui.Text, "healthy"), "follows Git"
	switch a.Sync {
	case "Synced":
	case "OutOfSync":
		sync = ui.Dot(ui.Warn) + " " + ui.C(ui.Amber, "no")
	default:
		sync = ui.Dot(ui.Warn) + " " + ui.C(ui.Amber, "unknown")
	}
	if a.Health != "Healthy" {
		health = ui.Dot(ui.Warn) + " " + ui.C(ui.Amber, strings.ToLower(a.Health))
	}
	follows := a.Group == gitopspkg.Apps
	if !follows {
		how = "is compared only"
	} else if !a.Auto {
		how = ui.C(ui.Amber, "paused")
	}
	do := func(title string, args ...string) func() tea.Cmd {
		return func() tea.Cmd { return openJob(jobSpec{title: title, args: append([]string{"gitops"}, args...)}) }
	}
	acts := []rowAction{{label: "Compare now", do: do("Compare "+a.Addon, "sync", a.Addon)}}
	if follows {
		acts = append(acts, rowAction{label: "Change its values in Git", note: "opens your editor", do: func() tea.Cmd { return open("git-values", editGitValues(a.Addon)) }},
			rowAction{label: "Go back to an earlier state", note: "history", do: func() tea.Cmd { return open("history", gitHistory(a.Addon)) }})
		if a.Auto {
			acts = append(acts, rowAction{label: "Pause", note: "changes in Git wait", do: do("Pause "+a.Addon, "auto", a.Addon, "off")})
		} else {
			acts = append(acts, rowAction{label: "Follow Git again", do: do("Follow Git", "auto", a.Addon, "on")})
		}
		acts = append(acts, rowAction{label: "Only compare it from now on", do: do("Only compare "+a.Addon, "follow", a.Addon, "off")})
	} else if a.MayFollow {
		acts = append(acts, rowAction{label: "Let it follow Git", note: "changes in Git are applied", do: do("Follow Git", "follow", a.Addon, "on")})
	}
	detail := a.Message
	if detail == "" && len(a.Differs) > 0 {
		detail = strings.Join(a.Differs, ", ")
	}
	return browserRow{cells: []string{ui.Raw(ui.White, a.Addon), sync, health, how}, detail: detail, actions: acts}
}

func gitHistory(name string) openFunc {
	return browse("History of "+name, "Asking Gitea …", func(cfg runtimeConfig, _ string) (browserData, error) {
		ctx, cancel := gitopsContext()
		defer cancel()
		list, err := gitopspkg.History(ctx, cfg, buildGitopsDeps(), name)
		d := browserData{empty: "No earlier states", columns: []ui.Column{{Title: "When"}, {Title: "What"}, {Title: "Who", Drop: 1}}}
		for i, h := range list {
			when := h.Time.Local().Format("2006-01-02 15:04")
			row := browserRow{cells: []string{when, h.Message, h.Who}}
			if i > 0 {
				row.actions = []rowAction{{label: "go back to this", do: func() tea.Cmd {
					return openJob(jobSpec{title: "Go back to " + when, args: []string{"gitops", "rollback", name, "--id", h.Rev}, ask: name + " gets the files of " + when + " again, as a new change in Git."})
				}}}
			}
			d.rows = append(d.rows, row)
		}
		return d, err
	})
}

// openGitSetup shows what would happen, before anything does.
func openGitSetup(cfg runtimeConfig, path string) (screen, tea.Cmd) { return gitSetup("")(cfg, path) }

func gitSetup(with string) openFunc {
	return browse("Set up Git", "Looking at the add-ons …", func(cfg runtimeConfig, _ string) (browserData, error) {
		ctx, cancel := gitopsContext()
		defer cancel()
		p, err := gitopspkg.Plan(ctx, cfg, buildGitopsDeps(), with)
		if err != nil {
			return browserData{}, err
		}
		d := browserData{sub: "a preview, nothing was changed", empty: "No add-ons are installed.", columns: []ui.Column{{Title: "Add-on"}, {Title: "What happens"}},
			notice: "No password gets into Git, and nothing is ever deleted.",
			actions: []rowAction{{key: "s", label: "set up with " + gitopsTool(p.Tool), do: func() tea.Cmd {
				return openJob(jobSpec{title: "Set up Git", args: []string{"gitops", "setup", "--with", p.Tool}, ask: "The add-ons are written into a repository in Gitea. Apps then follow it, the rest is compared. Apps can restart briefly once."})
			}}}}
		if len(p.Tools) > 1 && !p.On {
			other := map[string]string{"argocd": "flux", "flux": "argocd"}[p.Tool]
			d.actions = append(d.actions, rowAction{key: "o", label: "use " + gitopsTool(other), do: func() tea.Cmd { return open("gitops-setup", gitSetup(other)) }})
		}
		for _, it := range p.Items {
			what := map[gitopspkg.Group]string{gitopspkg.Apps: "follows Git by itself", gitopspkg.Base: "is compared only", gitopspkg.Outside: ui.C(ui.Dim, "stays outside")}[it.Group]
			d.rows = append(d.rows, browserRow{cells: []string{ui.Raw(ui.White, it.Addon), what}, detail: it.Why})
		}
		return d, nil
	})
}
