package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/MarcelSchindel/proxkube/internal/appbackup"
	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/ui"
)

// pages_appbackup.go – the data of the apps: where it goes, how the last night
// went, and bringing one app back.

var openAppBackup = browse("Backup of the apps", "Looking at the last backup …", func(cfg runtimeConfig, _ string) (browserData, error) {
	client, err := newKubernetesClient(cfg)
	if err != nil {
		return browserData{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	s, err := appbackup.GetState(ctx, client)
	if err != nil {
		return browserData{}, err
	}
	setup := rowAction{key: "s", label: "set it up", do: func() tea.Cmd { return open("app-backup-setup", openBackupTargets) }}
	if !s.Set {
		return browserData{sub: "Not set up", actions: []rowAction{setup}, empty: "Photos, documents and databases of your apps are not backed up yet. Press s: every night they go to a NAS, a disk or a storage on the internet, encrypted."}, nil
	}
	setup.label = "change"
	d := browserData{sub: "to " + targetText(s.Settings.Target) + ", " + cronText(s.Schedule), empty: "No app stores anything yet. New ones are added by themselves.",
		columns: []ui.Column{{Title: "App"}, {Title: "State"}, {Title: "Last good one"}, {Title: "Size", Right: true, Drop: 1}, {Title: "Was away", Right: true, Drop: 2}},
		actions: []rowAction{{key: "b", label: "back up now", do: func() tea.Cmd {
			return openJob(jobSpec{title: "Back up the apps", args: []string{"app-backup", "run"}, ask: "One app after the other. Each is stopped for a moment at the end. It goes on in the cluster if you leave."})
		}}, setup, {key: "p", label: "copy the password", do: func() tea.Cmd {
			if pw := cfg.EnvString("APP_BACKUP_PASSWORD"); pw != "" {
				return copyText("Password", pw)
			}
			return func() tea.Msg { return toastMsg{text: "It is not in this configuration", bad: true} }
		}}, {key: "x", label: "turn off", do: func() tea.Cmd {
			return openJob(jobSpec{title: "No more backups of the apps", args: []string{"app-backup", "off"}, danger: true, ask: "Nothing is backed up any more. The backups that exist stay where they are, and can be used again after a new setup with the same password."})
		}}}}
	d.notice = backupNotice(s)
	names := slices.Clone(s.Settings.Apps)
	slices.Sort(names)
	for _, n := range names {
		d.rows = append(d.rows, appBackupRow(n, s.Last.Apps[n]))
	}
	return d, nil
})

func backupNotice(s appbackup.State) string {
	switch {
	case !s.On:
		return "▲ It is not on: the last setup did not work. Press s to try again."
	case s.Running:
		return "A backup is running now."
	case s.Last.Error != "":
		return "✗ The last one failed: " + s.Last.Error
	}
	return "Keep a copy of the password somewhere else (p). Without it nobody can read the backups, you neither."
}

func targetText(t appbackup.Target) string {
	switch t.Kind {
	case appbackup.NFS:
		return "the NAS " + t.Server
	case appbackup.S3:
		return t.Server
	}
	host, _, _ := strings.Cut(t.Server, ":")
	return "the server " + host
}

func appBackupRow(name string, r appbackup.AppResult) browserRow {
	state, when, size, away := ui.Dot(ui.OK)+" "+ui.C(ui.Text, "backed up"), "", "", ""
	if !r.LastGood.IsZero() {
		when = ago(r.LastGood)
	}
	row := browserRow{}
	switch {
	case !r.OK && r.Error == "":
		state = ui.Dot(ui.Off) + " " + ui.C(ui.Dim, "not yet")
	case !r.OK:
		state = ui.Dot(ui.Bad) + " " + ui.C(ui.Red, "failed")
		row.detail = ui.C(ui.Dim, r.Error)
	default:
		size, away = fmtBytes(uint64(r.Bytes)), fmt.Sprintf("%d s", r.Stopped) //nolint:gosec // never negative
	}
	row.cells = []string{ui.AppTile(name) + " " + ui.Raw(ui.White, name), state, when, size, away}
	row.actions = []rowAction{{label: "Back it up now", do: func() tea.Cmd {
		return openJob(jobSpec{title: "Back up " + name, args: []string{"app-backup", "run", name}})
	}}, {label: "Bring it back", note: "choose an earlier state", do: func() tea.Cmd { return open("app-restore", restorePage(name)) }}}
	return row
}

// restorePage lists what can be brought back, of all apps without a name.
func restorePage(app string) openFunc {
	title := "Bring an app back"
	var only []string
	if app != "" {
		title, only = "Bring back "+app, []string{app}
	}
	return browse(title, "Looking at the backups, this takes some seconds …", func(cfg runtimeConfig, _ string) (browserData, error) {
		client, err := newKubernetesClient(cfg)
		if err != nil {
			return browserData{}, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		list, err := listAppBackups(ctx, client, only...)
		d := browserData{sub: "Also apps that are no longer installed", empty: "There is no backup yet.", columns: []ui.Column{{Title: "From"}, {Title: "Age"}, {Title: "App"}, {Title: "Size", Right: true}, {Title: "Made", Drop: 1}}}
		for _, b := range list {
			when := b.Time.Local().Format("2006-01-02 15:04")
			made := "every night, or by hand"
			if b.Before != "" {
				made = map[string]string{"restore": "before a restore", "update": "before an update"}[b.Before]
			}
			d.rows = append(d.rows, browserRow{cells: []string{ui.C(ui.White, when), ago(b.Time), b.App, fmtBytes(uint64(b.Bytes)), ui.C(ui.Dim, made)}, actions: []rowAction{{label: "bring it back", do: func() tea.Cmd { //nolint:gosec // never negative
				return openJob(jobSpec{title: b.App + " as of " + when, args: []string{"app-backup", "restore", b.App, b.Run, "--yes"}, danger: true, word: b.App,
					ask: "All data of " + b.App + " gets the state of " + when + ". What was added since then is gone from the app. The present state is saved first, so you can come back to it. If the app is not installed, it is installed first."})
			}}}})
		}
		return d, err
	})
}

// ── setup ─────────────────────────────────────────────────────────────────────

var openBackupTargets = browse("Where should the backups go?", "", func(cfg runtimeConfig, _ string) (browserData, error) {
	d := browserData{sub: "Encrypted, whatever you choose", columns: []ui.Column{{Title: "To"}, {Title: "Good to know"}},
		notice: "The best place is not in the same house. Any place is better than none."}
	for _, t := range []struct {
		name, note string
		to         openFunc
	}{
		{"A disk in a Proxmox server", "USB or built in, proxkube sets it up", openDisks},
		{"A NAS", "over NFS, such as Synology, QNAP or TrueNAS", nasForm(cfg)},
		{"A storage on the internet", "S3, offered by many providers", s3Form(cfg)},
		{"Another server", "over SSH", sftpForm(cfg)},
	} {
		d.rows = append(d.rows, browserRow{cells: []string{ui.C(ui.White, t.name), ui.C(ui.Dim, t.note)}, actions: []rowAction{{label: "choose", do: func() tea.Cmd { return open("target", t.to) }}}})
	}
	return d, nil
})

var openDisks = browse("A disk in a Proxmox server", "Looking for disks in the servers …", func(cfg runtimeConfig, _ string) (browserData, error) {
	list, err := gatherDisks(cfg)
	d := browserData{empty: "There is no disk besides the one of the system. Connect one and mount it under /mnt, in Proxmox: server → Disks → Directory. Then press r.",
		columns: []ui.Column{{Title: "Server"}, {Title: "Disk"}, {Title: "Free", Right: true}, {Title: "Size", Right: true}, {Title: "Kind", Drop: 1}},
		notice:  "If the same disk also holds the VMs, both are gone together when it breaks."}
	for _, x := range list {
		kind := x.FS
		if x.USB {
			kind = "USB, " + kind
		}
		row := browserRow{cells: []string{x.Host, ui.Raw(ui.White, x.Path), fmtBytes(uint64(x.Free)), fmtBytes(uint64(x.Size)), kind}} //nolint:gosec // never negative
		if x.Mounted {
			row.actions = []rowAction{{label: "use it", do: func() tea.Cmd { return setupJob("--disk", x.Host+":"+x.Path, nil) }}}
		} else {
			row.cells[2] = ui.C(ui.Amber, "not mounted")
			row.detail = ui.C(ui.Dim, "Mount it first, in Proxmox: server → Disks → Directory. That deletes what is on it.")
		}
		d.rows = append(d.rows, row)
	}
	return d, err
})

func timeField(cfg runtimeConfig) field {
	at := "02:30"
	if f := strings.Fields(cfg.EnvString("APP_BACKUP_SCHEDULE")); len(f) == 5 {
		if t, err := time.Parse("15 4", f[1]+" "+f[0]); err == nil {
			at = t.Format("15:04")
		}
	}
	return field{label: "Every night at", value: at, need: true, check: func(s string) string {
		if _, err := time.Parse("15:04", s); err != nil {
			return "Please write the time like 03:00"
		}
		return ""
	}}
}

// addressField keeps the address of the same kind that is set now.
func addressField(cfg runtimeConfig, kind, label, note string) field {
	now := ""
	if cfg.EnvString("APP_BACKUP_TARGET") == kind {
		now = cfg.EnvString("APP_BACKUP_ADDRESS")
	}
	return field{label: label, note: note, value: now, need: true, check: func(s string) string {
		if _, err := appbackup.ParseTarget(kind, s, "x"); err != nil {
			return err.Error()
		}
		return ""
	}}
}

func setupJob(flag, address string, more []string) tea.Cmd {
	return openJob(jobSpec{title: "Backup of the apps", args: append([]string{"app-backup", "setup", flag, address}, more...), reload: true, done: "Next: back up now, and copy the password",
		ask: "proxkube tries whether it can write there. Every night one app after the other is copied. At the end each is stopped for a moment, so that its data fits together."})
}

func nasForm(cfg runtimeConfig) openFunc {
	return form("A NAS", "Over NFS", "Create a shared folder on the NAS and allow NFS for the addresses of your cluster nodes, with write access for root (no_root_squash, “no mapping”).", "Set it up",
		[]field{addressField(cfg, appbackup.NFS, "Folder", "192.168.1.5:/volume1/backup"), timeField(cfg)}, func(v []string) tea.Cmd {
			return setupJob("--nas", v[0], []string{"--at", v[1]})
		})
}

func sftpForm(cfg runtimeConfig) openFunc {
	return form("Another server", "Over SSH", "proxkube shows a key when you start. The server must accept it for this user. Then start it once more.", "Set it up",
		[]field{addressField(cfg, appbackup.SFTP, "Address", "user@192.168.1.5:/path"), timeField(cfg)}, func(v []string) tea.Cmd {
			return setupJob("--sftp", v[0], []string{"--at", v[1]})
		})
}

func s3Form(cfg runtimeConfig) openFunc {
	return form("A storage on the internet", "S3", "Create a bucket at your provider and a key that may read, write and delete in it. Providers charge for the space.", "Set it up",
		[]field{addressField(cfg, appbackup.S3, "Bucket", "https://s3.example.com/bucket"), {label: "Access key", value: cfg.EnvString("APP_BACKUP_S3_ACCESS_KEY"), need: true},
			{label: "Secret key", value: cfg.EnvString("APP_BACKUP_S3_SECRET_KEY"), need: true, hide: true}, {label: "Region", note: "only if your provider names one", value: cfg.EnvString("APP_BACKUP_S3_REGION")}, timeField(cfg)}, func(v []string) tea.Cmd {
			return open("job", func(cfg runtimeConfig, path string) (screen, tea.Cmd) {
				if path == "" { // the keys go into the configuration, never into a command line
					return job(jobSpec{title: "Backup of the apps", fn: func(func(string)) error { return errors.New("there is no configuration yet") }})(cfg, path)
				}
				if err := core.SetConfigValues(path, map[string]string{"APP_BACKUP_S3_ACCESS_KEY": v[1], "APP_BACKUP_S3_SECRET_KEY": v[2], "APP_BACKUP_S3_REGION": v[3]}); err != nil {
					return job(jobSpec{title: "Backup of the apps", fn: func(func(string)) error { return err }})(cfg, path)
				}
				return job(jobSpec{title: "Backup of the apps", args: []string{"app-backup", "setup", "--s3", v[0], "--at", v[4]}, reload: true, done: "Next: back up now, and copy the password"})(cfg, path)
			})
		})
}
