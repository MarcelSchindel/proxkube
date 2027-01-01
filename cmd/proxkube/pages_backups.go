package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	vaultpkg "github.com/MarcelSchindel/proxkube/internal/lifecycle/vault"
	"github.com/MarcelSchindel/proxkube/internal/ui"
)

// pages_backups.go – the section Backups.

func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < 2*time.Minute:
		return "just now"
	case d < 2*time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d days ago", int(d.Hours()/24))
}

var openEtcd = browse("Cluster backups", "Looking on the control planes …", func(cfg runtimeConfig, _ string) (browserData, error) {
	data, err := gatherEtcdSnapshots(cfg)
	if err != nil {
		return browserData{}, err
	}
	d := browserData{sub: "All settings of Kubernetes, without the data of the apps", empty: "No backup yet. Press b to make the first one.",
		columns: []ui.Column{{Title: "From"}, {Title: "Age"}, {Title: "Size", Right: true}, {Title: "Copies"}, {Title: "Name", Drop: 1}},
		actions: []rowAction{{key: "b", label: "back up now", do: func() tea.Cmd {
			return openJob(jobSpec{title: "Back up the cluster", args: []string{"etcd-snap", "create"}})
		}}, {key: "i", label: "bring one back from a file", do: func() tea.Cmd { return open("import", importForm) }}}}
	cps := max(cfg.CPCount, 1)
	for _, s := range data.Snapshots {
		name, when := s.Name, s.ModTime.Local().Format("2006-01-02 15:04")
		copies := fmt.Sprintf("%d of %d", len(s.On), cps)
		if len(s.On) < cps {
			copies = ui.C(ui.Amber, copies)
		}
		d.rows = append(d.rows, browserRow{cells: []string{ui.C(ui.White, when), ago(s.ModTime), fmtBytes(uint64(s.Size)), copies, name}, actions: []rowAction{
			{label: "Test it", note: "changes nothing", do: func() tea.Cmd {
				return openJob(jobSpec{title: "Test the backup of " + when, args: []string{"etcd-snap", "verify", name}})
			}},
			{label: "Copy it to this computer", note: "so that it survives the servers", do: func() tea.Cmd { return open("download", downloadForm(name)) }},
			{label: "Go back to it", danger: true, do: func() tea.Cmd {
				return openJob(jobSpec{title: "Go back to " + when, args: []string{"etcd-snap", "restore", name, "--yes"}, danger: true, word: cfg.ClusterName, snap: "restore",
					ask: "Kubernetes gets the state of " + when + " (" + ago(s.ModTime) + "). Everything that was installed or changed since then is gone. Kubernetes stands still for some minutes. The data of the apps stays as it is now."})
			}},
			{label: "Delete it", danger: true, do: func() tea.Cmd {
				return openJob(jobSpec{title: "Delete the backup", args: []string{"etcd-snap", "delete", name}, danger: true, ask: "The backup of " + when + " is deleted on all control planes."})
			}}}})
	}
	return d, nil
})

func downloadForm(name string) openFunc {
	return form("Copy to this computer", name, "The file contains all passwords of the cluster. Keep it in a safe place.", "Copy",
		[]field{{label: "To", note: "a folder or a file name, empty: the current folder"}}, func(v []string) tea.Cmd {
			args := []string{"etcd-snap", "download", name}
			if v[0] != "" {
				args = append(args, "--to", v[0])
			}
			return openJob(jobSpec{title: "Copy the backup", args: args})
		})
}

var importForm = form("Bring a backup back", "From a file on this computer", "The file must come from this same cluster. It is copied to the control planes and tested. Nothing changes until you choose “Go back to it”.", "Bring back",
	[]field{{label: "File", note: "*.db", need: true}}, func(v []string) tea.Cmd {
		return openJob(jobSpec{title: "Bring the backup back", args: []string{"etcd-snap", "import", v[0]}})
	})

// ── VM snapshots ──────────────────────────────────────────────────────────────

type snapGroup struct {
	name, desc string
	time       int64
	vms        int
	cps        int
}

// groupSnapshots puts the snapshots of all VMs with the same name together.
func groupSnapshots(data clusterSnapData) []snapGroup {
	by := map[string]*snapGroup{}
	for _, vm := range data.VMs {
		for _, s := range vm.Snapshots {
			g := by[s.Name]
			if g == nil {
				g = &snapGroup{name: s.Name, desc: s.Description}
				by[s.Name] = g
			}
			g.vms++
			if vm.Role == "CP" {
				g.cps++
			}
			g.time = max(g.time, s.SnapTime)
		}
	}
	out := make([]snapGroup, 0, len(by))
	for _, g := range by {
		out = append(out, *g)
	}
	slices.SortFunc(out, func(a, b snapGroup) int {
		if a.time != b.time {
			return int(b.time - a.time)
		}
		return strings.Compare(a.name, b.name)
	})
	return out
}

var openVMSnaps = browse("VM snapshots", "Asking Proxmox …", func(cfg runtimeConfig, _ string) (browserData, error) {
	data, err := gatherVMSnapshots(cfg)
	if err != nil {
		return browserData{}, err
	}
	d := browserData{sub: "All VMs as they were, with all data", empty: "No snapshots. Press b to take one.",
		notice:  "Good before something risky. They take space and are on the same disks, so they do not replace a backup.",
		columns: []ui.Column{{Title: "From"}, {Title: "Age"}, {Title: "VMs"}, {Title: "Name"}},
		actions: []rowAction{{key: "b", label: "take one now", do: func() tea.Cmd {
			return openJob(jobSpec{title: "Snapshot of all VMs", args: []string{"vm-snap", "create"}})
		}}}}
	cps := 0
	for _, vm := range data.VMs {
		if vm.Role == "CP" {
			cps++
		}
	}
	for _, g := range groupSnapshots(data) {
		t := time.Unix(g.time, 0)
		when := t.Local().Format("2006-01-02 15:04")
		n := fmt.Sprintf("%d of %d", g.vms, len(data.VMs))
		if g.vms < len(data.VMs) {
			n = ui.C(ui.Amber, n)
		}
		var acts []rowAction
		if g.cps >= cps { // control planes in different states do not work together
			acts = append(acts, rowAction{label: "Go back to it", danger: true, do: func() tea.Cmd {
				return openJob(jobSpec{title: "Go back to " + when, args: []string{"vm-snap", "rollback", g.name}, danger: true, word: cfg.ClusterName,
					ask: "All VMs get the state of " + when + " (" + ago(t) + "), with all data of the apps. What was stored since then is lost. The cluster is off for some minutes."})
			}})
		}
		acts = append(acts, rowAction{label: "Delete it", note: "frees the space", danger: true, do: func() tea.Cmd {
			return openJob(jobSpec{title: "Delete the snapshot", args: []string{"vm-snap", "delete", g.name}, danger: true, ask: "The snapshot " + g.name + " is deleted. The VMs stay as they are now."})
		}})
		d.rows = append(d.rows, browserRow{cells: []string{ui.C(ui.White, when), ago(t), n, g.name}, actions: acts})
	}
	return d, nil
})

// ── schedule ──────────────────────────────────────────────────────────────────

var openSchedule = browse("Back up automatically", "Looking at the schedules …", func(cfg runtimeConfig, _ string) (browserData, error) {
	list, err := gatherBackupSchedule(cfg)
	if err != nil {
		return browserData{}, err
	}
	d := browserData{sub: "Runs on the servers, also when this computer is off", columns: []ui.Column{{Title: "What"}, {Title: "State"}, {Title: "When"}, {Title: "Keeps", Right: true}, {Title: "Where", Drop: 1}},
		notice: "These backups do not contain the data of the apps: Backups → Backup of the apps."}
	for _, s := range list {
		what, kind, cron, keep := "Cluster backups", "etcd", "0 3 * * *", "7"
		if s.Kind == backupKindVM {
			what, kind, cron, keep = "VM snapshots", "vm", "0 4 * * 0", "4"
		}
		state := ui.Dot(ui.Off) + " " + ui.C(ui.Dim, "off")
		acts := []rowAction{{label: "Turn on or change", do: func() tea.Cmd { return open("schedule", scheduleForm(what, kind, cron, keep)) }}}
		when, keeps := "", ""
		switch {
		case s.Err != "":
			state = ui.Dot(ui.Warn) + " " + ui.C(ui.Amber, s.Err)
		case s.Installed:
			state = ui.Dot(ui.OK) + " " + ui.C(ui.Text, "on")
			when, keeps = cronText(s.Schedule), strconv.Itoa(s.Retention)
			cron, keep = s.Schedule, keeps
			acts[0].do = func() tea.Cmd { return open("schedule", scheduleForm(what, kind, cron, keep)) }
			acts = append(acts, rowAction{label: "Turn off", danger: true, do: func() tea.Cmd {
				return openJob(jobSpec{title: map[string]string{"etcd": "No more automatic cluster backups", "vm": "No more automatic VM snapshots"}[kind], args: []string{"backup-schedule", "disable-" + kind}, ask: "Backups that exist stay."})
			}})
		}
		d.rows = append(d.rows, browserRow{cells: []string{ui.C(ui.White, what), state, when, keeps, s.Host}, actions: acts})
	}
	return d, nil
})

var weekdays = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}

// cronText says a simple schedule in words, others stay as they are.
func cronText(cron string) string {
	f := strings.Fields(cron)
	if len(f) != 5 || f[2] != "*" || f[3] != "*" {
		return cron
	}
	m, err1 := strconv.Atoi(f[0])
	h, err2 := strconv.Atoi(f[1])
	if err1 != nil || err2 != nil {
		return cron
	}
	at := fmt.Sprintf("%02d:%02d", h, m)
	if f[4] == "*" {
		return "every day at " + at
	}
	if d, err := strconv.Atoi(f[4]); err == nil && d >= 0 && d < 7 {
		return weekdays[d] + "s at " + at
	}
	return cron
}

func scheduleForm(what, kind, cron, keep string) openFunc {
	day, at := "every day", "03:00"
	if f := strings.Fields(cron); len(f) == 5 {
		m, _ := strconv.Atoi(f[0])
		h, _ := strconv.Atoi(f[1])
		at = fmt.Sprintf("%02d:%02d", h, m)
		if d, err := strconv.Atoi(f[4]); err == nil && d < 7 {
			day = weekdays[d]
		}
	}
	clockOK := func(s string) string {
		if _, err := time.Parse("15:04", s); err != nil {
			return "Please write the time like 03:00"
		}
		return ""
	}
	return form(what, "automatically", "The time is the one of the servers. Old ones are deleted when there are more than you want to keep.", "Turn on",
		[]field{{label: "Day", value: day, options: append([]string{"every day"}, weekdays...)}, {label: "Time", value: at, need: true, check: clockOK}, {label: "How many to keep", value: keep, need: true, check: whole}},
		func(v []string) tea.Cmd {
			t, _ := time.Parse("15:04", v[1])
			d := "*"
			if i := slices.Index(weekdays, v[0]); i >= 0 {
				d = strconv.Itoa(i)
			}
			return openJob(jobSpec{title: what + ", automatically", args: []string{"backup-schedule", "enable-" + kind, "--schedule", fmt.Sprintf("%d %d * * %s", t.Minute(), t.Hour(), d), "--keep", v[2]}})
		})
}

// ── Velero and Vault ──────────────────────────────────────────────────────────

var veleroForm = form("Test the backup of an app", "With Velero", "The app is brought back from the newest backup under another name, checked and deleted again. The running one is not touched.", "Test",
	[]field{{label: "App", note: "its namespace, such as paperless-ngx", need: true, check: nodeName}}, func(v []string) tea.Cmd {
		return openJob(jobSpec{title: "Test the backup of " + v[0], args: []string{"velero-check", "--namespace", v[0]}})
	})

var openVault = report("Vault", "Asking Vault …", func(cfg runtimeConfig, _ string) (reportData, error) {
	if rows, err := fetchAddonStatus(cfg); err == nil && !slices.ContainsFunc(rows, func(r addonRow) bool { return r.Name == "vault" && r.Status == "installed" }) {
		return reportData{sub: "Keeps passwords and keys for your apps", keys: []rowAction{{key: "i", label: "install it", do: func() tea.Cmd { return open("job", installAddon("vault", "Vault")) }}},
			draw: func(w int) []string { return ui.Wrap("Vault is not installed.", w) }}, nil
	}
	st, err := vaultpkg.FetchStatus(cfg)
	if err != nil {
		return reportData{}, err
	}
	d := reportData{sub: "Version " + st.Version, right: ui.B(ui.Green, "✓ open")}
	text := "Vault works."
	if st.Sealed {
		d.right, text = ui.B(ui.Amber, "▲ sealed"), "After a restart Vault is sealed: nobody can read from it until it is opened with its keys. proxkube keeps them in the cluster."
	}
	run := func(key, label, title string, args ...string) rowAction {
		return rowAction{key: key, label: label, do: func() tea.Cmd { return openJob(jobSpec{title: title, args: append([]string{"vault"}, args...)}) }}
	}
	d.keys = []rowAction{run("o", "open it", "Open Vault", "unseal"), run("a", "always open by itself", "Open Vault by itself", "auto-unseal", "enable"), run("m", "no longer", "Vault stays sealed after a restart", "auto-unseal", "disable"),
		{key: "e", label: "save the keys", do: func() tea.Cmd { return open("vault-keys", vaultKeysForm) }}}
	d.draw = func(w int) []string { return ui.Wrap(text, w) }
	return d, nil
})

var vaultKeysForm = form("Save the keys of Vault", "", "Without these keys nobody can open Vault when the cluster is gone. Whoever has the file can read everything in Vault.", "Save",
	[]field{{label: "File", need: true}}, func(v []string) tea.Cmd {
		return openJob(jobSpec{title: "Save the keys of Vault", args: []string{"vault", "export", "--export", v[0]}})
	})
