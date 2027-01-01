package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	backuppkg "github.com/MarcelSchindel/proxkube/internal/addon/backup"
	pi "github.com/MarcelSchindel/proxkube/internal/addon/postinstall"
	"github.com/MarcelSchindel/proxkube/internal/appbackup"
	"github.com/MarcelSchindel/proxkube/internal/apps"
	"github.com/MarcelSchindel/proxkube/internal/core"
	sshpkg "github.com/MarcelSchindel/proxkube/internal/ssh"
)

// app_backup.go – `proxkube app-backup`: the data of the apps, every night, to a
// NAS, a disk in a Proxmox server or a storage on the internet.

const appBackupUsage = `usage:
  proxkube app-backup setup [--disk /mnt/usb | --disk pve2:/mnt/usb | --nas 192.168.1.5:/volume1/backup | --sftp user@host:/path | --s3 https://host/bucket] [--at 02:30]
  proxkube app-backup disks [--json]         disks in the Proxmox servers that can be used
  proxkube app-backup status [--json]
  proxkube app-backup run [app…]             back up now
  proxkube app-backup list [app] [--json]    what can be brought back
  proxkube app-backup restore <app> [run] [--yes]
  proxkube app-backup off                    no more backups; the ones that exist stay
What is set is kept in the configuration: APP_BACKUP_…`

// add-ons with data that is worth a backup. Monitoring and the like can be
// installed again without a loss.
var addonsWithData = []string{"vaultwarden", "uptime-kuma", "gitea", "authentik", "woodpecker"}

const diskTarget = "disk"

func runAppBackupCLI(cfg runtimeConfig, cfgPath string, args []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	rest := collectCommandArgs(args, "app-backup")
	sub := ""
	if len(rest) > 0 {
		sub = rest[0]
	}
	asJSON := hasFlag(rest, "--json")
	if sub == "disks" {
		return printDisks(cfg, asJSON)
	}
	if sub == "setup" {
		return setupAppBackup(ctx, cfg, cfgPath, rest)
	}
	client, err := newKubernetesClient(cfg)
	if err != nil {
		return err
	}
	var names []string
	for _, a := range rest[min(1, len(rest)):] {
		if !strings.HasPrefix(a, "-") {
			names = append(names, a)
		}
	}
	say := func(l string) { fmt.Println(l) }
	switch sub {
	case "status", "":
		return appBackupStatus(ctx, client, asJSON)
	case "run":
		return appbackup.Do(ctx, client, say, append([]string{"run"}, names...)...)
	case "list":
		list, err := listAppBackups(ctx, client, names...)
		if err != nil {
			return err
		}
		if asJSON {
			return printJSON(list)
		}
		for _, b := range list {
			fmt.Printf("%-16s %s  %s  %s\n", b.App, b.Run, b.Time.Local().Format("2006-01-02 15:04"), fmtBytes(uint64(b.Bytes))) //nolint:gosec // never negative
		}
		return nil
	case "restore":
		if len(names) == 0 {
			return errors.New(appBackupUsage)
		}
		return restoreApp(ctx, cfg, client, names[0], firstNonEmpty(strings.Join(names[1:], "")), hasFlag(rest, "--yes"))
	case "off":
		if err := appbackup.Remove(ctx, client); err != nil {
			return err
		}
		fmt.Println("✓ off. The backups that exist stay where they are")
		return nil
	}
	return errors.New(appBackupUsage)
}

// listAppBackups asks the program in the cluster: only it reaches the backups.
var listAppBackups = func(ctx context.Context, client kubernetes.Interface, app ...string) ([]appbackup.Backup, error) { // replaced in tests
	out := ""
	if err := appbackup.Do(ctx, client, func(l string) { out += l }, append([]string{"list"}, app...)...); err != nil {
		return nil, err
	}
	var list []appbackup.Backup
	return list, json.Unmarshal([]byte(out), &list)
}

func appBackupStatus(ctx context.Context, client kubernetes.Interface, asJSON bool) error {
	s, err := appbackup.GetState(ctx, client)
	if err != nil {
		return err
	}
	if asJSON {
		return printJSON(s)
	}
	if !s.Set {
		fmt.Println("The data of the apps is not backed up.\n\n" + appBackupUsage)
		return nil
	}
	if !s.On {
		fmt.Println("Not on: the last setup did not work. Try it again: proxkube app-backup setup")
	}
	fmt.Printf("To        %s\nWhen      %s\nApps      %s\n", s.Settings.Target.Repo, cronText(s.Schedule), strings.Join(s.Settings.Apps, ", "))
	if s.Last.Started.IsZero() {
		fmt.Println("Last time never")
		return nil
	}
	fmt.Println("Last time " + s.Last.Started.Local().Format("2006-01-02 15:04"))
	if s.Last.Error != "" {
		fmt.Println("  ✗ " + s.Last.Error)
	}
	for _, n := range slices.Sorted(mapKeys(s.Last.Apps)) {
		a := s.Last.Apps[n]
		if a.OK {
			fmt.Printf("  ✓ %-16s %s, away for %d seconds\n", n, fmtBytes(uint64(a.Bytes)), a.Stopped) //nolint:gosec // never negative
		} else {
			fmt.Printf("  ✗ %-16s %s\n", n, a.Error)
		}
	}
	return nil
}

func appBackupOn(cfg runtimeConfig) (bool, error) {
	client, err := newKubernetesClient(cfg)
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	s, err := appbackup.GetState(ctx, client)
	return s.On, err
}

// appBackupItem is the line of the checks. ok is false if it is not set up.
func appBackupItem(ctx context.Context, client kubernetes.Interface) (item hItem, ok bool) {
	s, err := appbackup.GetState(ctx, client)
	if err != nil || !s.Set {
		return hItem{}, false
	}
	return judgeAppBackup(s, time.Now()), true
}

// a night may fail, such as when the NAS was off
const appBackupStale = 50 * time.Hour

func judgeAppBackup(s appbackup.State, now time.Time) hItem {
	bad := func(st hStatus, label, value string) hItem {
		return hItem{label: label, value: value, status: st, bar: -1}
	}
	switch {
	case !s.On:
		return bad(hFail, "The backup of the apps is not on", "its setup did not work")
	case s.Last.Started.IsZero():
		return hItem{label: "The backup of the apps is set up", value: "it has not run yet", status: hInfo, bar: -1}
	case s.Last.Error != "":
		return bad(hFail, "The last backup of the apps failed", s.Last.Error)
	case len(s.Last.Failed()) > 0:
		n := s.Last.Failed()
		return bad(hFail, "The last backup of the apps failed", strings.Join(n, ", ")+": "+s.Last.Apps[n[0]].Error)
	case now.Sub(s.Last.Started) > appBackupStale:
		return bad(hWarn, "The last backup of the apps is old", newestAge(now.Sub(s.Last.Started)))
	}
	return hItem{label: "The data of the apps is backed up", value: newestAge(now.Sub(s.Last.Started)), status: hOK, bar: -1}
}

// ── disks ─────────────────────────────────────────────────────────────────────

func gatherDisks(cfg runtimeConfig) ([]appbackup.Disk, error) {
	d, err := haDiscover(cfg)
	if err != nil {
		return nil, err
	}
	list := []appbackup.Disk{}
	for _, n := range d.Nodes {
		at := cfg
		at.ProxmoxHost = n.IP
		out, err := sshpkg.Run(at, appbackup.DiskScript)
		if err != nil {
			return list, fmt.Errorf("%s: %w", n.Name, err)
		}
		list = append(list, appbackup.ParseDisks(n.Name, out)...)
	}
	return list, nil
}

func printDisks(cfg runtimeConfig, asJSON bool) error {
	list, err := gatherDisks(cfg)
	if err != nil {
		return err
	}
	if asJSON {
		return printJSON(list)
	}
	for _, d := range list {
		note := ""
		if d.USB {
			note = "USB"
		}
		if !d.Mounted {
			note += ", not mounted"
		}
		fmt.Printf("%s:%-24s %-6s %s free of %s  %s\n", d.Host, d.Path, d.FS, fmtBytes(uint64(d.Free)), fmtBytes(uint64(d.Size)), note) //nolint:gosec // never negative
	}
	if len(list) == 0 {
		fmt.Println("No disk besides the one of the system. Connect one and mount it, or use a NAS.")
	}
	return nil
}

// ── setup ─────────────────────────────────────────────────────────────────────

// backupApps lists the namespaces to save: all apps, and add-ons with data.
func backupApps(ctx context.Context, cfg runtimeConfig, client kubernetes.Interface) ([]string, error) {
	skip := splitList(cfg.EnvString("APP_BACKUP_SKIP"))
	nss, err := client.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	with := map[string]bool{}
	for _, a := range addonsWithData {
		with[addonNamespace(a)] = true
	}
	var out []string
	for _, ns := range nss.Items {
		if ns.DeletionTimestamp == nil && (ns.Labels[apps.LabelApp] != "" || with[ns.Name]) && !slices.Contains(skip, ns.Name) {
			out = append(out, ns.Name)
		}
	}
	return out, nil
}

// backupFlags writes what was given as a flag into the config, where the pages
// write it too.
func backupFlags(cfg runtimeConfig, cfgPath string, args []string) (runtimeConfig, error) {
	set := map[string]string{}
	for flag, kind := range map[string]string{"--disk": diskTarget, "--nas": appbackup.NFS, "--sftp": appbackup.SFTP, "--s3": appbackup.S3} {
		if v := flagString(args, flag); v != "" {
			set["APP_BACKUP_TARGET"], set["APP_BACKUP_ADDRESS"] = kind, v
		}
	}
	if at := flagString(args, "--at"); at != "" {
		t, err := time.Parse("15:04", at)
		if err != nil {
			return cfg, errors.New("--at looks like 02:30")
		}
		set["APP_BACKUP_SCHEDULE"] = fmt.Sprintf("%d %d * * *", t.Minute(), t.Hour())
	}
	if cfg.EnvString("APP_BACKUP_PASSWORD") == "" {
		set["APP_BACKUP_PASSWORD"] = pi.RandPass(32)
	}
	if cfg.EnvString("APP_BACKUP_SSH_KEY") == "" {
		key, err := newSSHKey()
		if err != nil {
			return cfg, err
		}
		set["APP_BACKUP_SSH_KEY"] = appbackup.Pack(key)
	}
	if len(set) == 0 {
		return cfg, nil
	}
	if cfgPath == "" {
		var err error
		if cfgPath, err = autoDetectConfig(); err != nil {
			return cfg, err
		}
	}
	if err := core.SetConfigValues(cfgPath, set); err != nil {
		return cfg, err
	}
	return loadRuntimeConfig(cfgPath)
}

func newSSHKey() (string, error) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	block, err := ssh.MarshalPrivateKey(key, "proxkube-backup")
	if err != nil {
		return "", err
	}
	return string(pem.EncodeToMemory(block)), nil
}

func publicKey(private string) (string, error) {
	s, err := ssh.ParsePrivateKey([]byte(private))
	if err != nil {
		return "", fmt.Errorf("APP_BACKUP_SSH_KEY: %w", err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(s.PublicKey()))), nil
}

func setupAppBackup(ctx context.Context, cfg runtimeConfig, cfgPath string, args []string) error {
	cfg, err := backupFlags(cfg, cfgPath, args)
	if err != nil {
		return err
	}
	plan := appbackup.Plan{Password: cfg.EnvString("APP_BACKUP_PASSWORD"), AccessKey: cfg.EnvString("APP_BACKUP_S3_ACCESS_KEY"), SecretKey: cfg.EnvString("APP_BACKUP_S3_SECRET_KEY"), Region: cfg.EnvString("APP_BACKUP_S3_REGION"),
		Schedule: firstNonEmpty(cfg.EnvString("APP_BACKUP_SCHEDULE"), "30 2 * * *"), TimeZone: localZone()}
	if err := backuppkg.ValidateCronExpr(plan.Schedule); err != nil {
		return err
	}
	if plan.SSHKey, err = appbackup.Unpack(cfg.EnvString("APP_BACKUP_SSH_KEY")); err != nil {
		return fmt.Errorf("APP_BACKUP_SSH_KEY: %w", err)
	}
	plan.Settings = appbackup.Settings{Cluster: cfg.ClusterName, Image: firstNonEmpty(cfg.EnvString("APP_BACKUP_IMAGE"), appbackup.Image)}
	s := &plan.Settings
	if _, err := fmt.Sscan(firstNonEmpty(cfg.EnvString("APP_BACKUP_KEEP"), "7 4 6"), &s.Daily, &s.Weekly, &s.Monthly); err != nil || s.Daily < 1 || s.Weekly < 0 || s.Monthly < 0 {
		return errors.New("APP_BACKUP_KEEP needs three numbers: days, weeks and months, such as 7 4 6")
	}
	client, err := newKubernetesClient(cfg)
	if err != nil {
		return err
	}
	if s.Apps, err = backupApps(ctx, cfg, client); err != nil {
		return err
	}
	if err := reachTarget(cfg, &plan); err != nil {
		return err
	}
	fmt.Println("→ Setting it up in the cluster")
	if err := appbackup.Setup(ctx, client, plan); err != nil {
		return err
	}
	fmt.Println("→ Trying to write to " + s.Target.Repo)
	if err := appbackup.Do(ctx, client, func(l string) { fmt.Println("  " + l) }, "prepare"); err != nil {
		return err
	}
	if err := appbackup.Enable(ctx, client, true); err != nil {
		return err
	}
	fmt.Println("✓ On: " + cronText(plan.Schedule) + ", apps: " + firstNonEmpty(strings.Join(s.Apps, ", "), "none yet, new ones are added by themselves"))
	fmt.Println("  Without its password nobody can read the backup, you neither. It is in the configuration (APP_BACKUP_PASSWORD).")
	fmt.Println("  Keep a copy of it somewhere else, such as in your password manager.")
	return nil
}

// localZone is the time zone of this computer, if it has a name.
func localZone() string {
	if z := time.Local.String(); z != "Local" && z != "" {
		return z
	}
	if link, err := os.Readlink("/etc/localtime"); err == nil {
		if _, z, ok := strings.Cut(link, "zoneinfo/"); ok {
			return z
		}
	}
	return ""
}

// reachTarget prepares the other side as far as we can.
func reachTarget(cfg runtimeConfig, plan *appbackup.Plan) error {
	kind, address := cfg.EnvString("APP_BACKUP_TARGET"), cfg.EnvString("APP_BACKUP_ADDRESS")
	if kind == "" || address == "" {
		return errors.New(appBackupUsage)
	}
	if kind != diskTarget {
		t, err := appbackup.ParseTarget(kind, address, cfg.ClusterName)
		if err != nil {
			return err
		}
		plan.Settings.Target = t
		switch {
		case kind == appbackup.S3 && (plan.AccessKey == "" || plan.SecretKey == ""):
			return errors.New("APP_BACKUP_S3_ACCESS_KEY and APP_BACKUP_S3_SECRET_KEY are missing in the configuration")
		case kind == appbackup.SFTP:
			return trustHost(plan)
		}
		return nil
	}
	return prepareDisk(cfg, plan, address)
}

// prepareDisk makes the folder and the user on a Proxmox server.
func prepareDisk(cfg runtimeConfig, plan *appbackup.Plan, address string) error {
	name, dir, ok := strings.Cut(address, ":")
	if !ok {
		name, dir = "", address
	}
	d, err := haDiscover(cfg)
	if err != nil {
		return err
	}
	at, ip := cfg, ""
	for _, n := range d.Nodes {
		if n.Name == name || n.IP == name || name == "" && (n.Name == cfg.ProxmoxNode || len(d.Nodes) == 1) {
			name, ip = n.Name, n.IP
		}
	}
	if ip == "" {
		return fmt.Errorf("there is no Proxmox server %q", name)
	}
	at.ProxmoxHost = ip
	t, err := appbackup.DiskTarget(ip, dir, cfg.ClusterName)
	if err != nil {
		return err
	}
	pub, err := publicKey(plan.SSHKey)
	if err != nil {
		return err
	}
	fmt.Printf("→ Preparing %s on %s\n", dir, name)
	keys, err := sshpkg.Run(at, appbackup.DiskSetup(dir, cfg.ClusterName, strings.Join(strings.Fields(pub)[:2], " ")))
	if err != nil {
		return err
	}
	plan.Settings.Target, plan.KnownHosts = t, appbackup.KnownHosts(t.Server, keys)
	return nil
}

// trustHost remembers the key of a server the first time.
func trustHost(plan *appbackup.Plan) error {
	pub, err := publicKey(plan.SSHKey)
	if err != nil {
		return err
	}
	fmt.Println("  The server must accept this key. Add it there to the authorized keys of the user:\n  " + pub + " proxkube-backup")
	host, port, err := net.SplitHostPort(plan.Settings.Target.Server)
	if err != nil {
		return err
	}
	out, err := exec.Command("ssh-keyscan", "-T", "10", "-p", port, host).Output() //nolint:gosec // checked in ParseTarget
	if err != nil {
		return fmt.Errorf("%s does not answer: %w", host, err)
	}
	var keys strings.Builder
	for _, l := range strings.Split(string(out), "\n") {
		if f := strings.Fields(l); len(f) == 3 && !strings.HasPrefix(l, "#") {
			keys.WriteString(f[1] + " " + f[2] + "\n")
		}
	}
	if plan.KnownHosts = appbackup.KnownHosts(plan.Settings.Target.Server, keys.String()); plan.KnownHosts == "" {
		return fmt.Errorf("%s does not show its key", host)
	}
	return nil
}

// syncBackupApps adds a new app to the backup, if there is one.
func syncBackupApps(cfg runtimeConfig) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client, err := newKubernetesClient(cfg)
	if err != nil {
		return
	}
	if s, err := appbackup.GetState(ctx, client); err != nil || !s.Set {
		return
	}
	list, err := backupApps(ctx, cfg, client)
	if err == nil {
		err = appbackup.SetApps(ctx, client, list)
	}
	if err != nil {
		fmt.Printf("  warn: the nightly backup does not know about this change yet: %v\n", err)
	}
}

// ── bring back ────────────────────────────────────────────────────────────────

func restoreApp(ctx context.Context, cfg runtimeConfig, client kubernetes.Interface, app, run string, yes bool) error {
	if nodeName(app) != "" || notFlag(run) != "" {
		return errors.New(appBackupUsage)
	}
	if !yes {
		if !stdinIsTerminal() {
			return errors.New("--yes is required without a terminal")
		}
		if ask(fmt.Sprintf("The data of %s is replaced by the one of the backup. What is there now is saved first. Type %s to go on: ", app, app)) != app {
			return errors.New("aborted, nothing was changed")
		}
	}
	say := func(l string) { fmt.Println(l) }
	if _, err := client.CoreV1().Namespaces().Get(ctx, app, metav1.GetOptions{}); err == nil {
		return appbackup.Do(ctx, client, say, "restore", app, run)
	}
	fmt.Printf("→ %s is not installed, so it is installed first\n", app)
	if err := installForRestore(ctx, cfg, client, app, run); err != nil {
		return err
	}
	return appbackup.Do(ctx, client, say, "replace", app, run)
}

func installForRestore(ctx context.Context, cfg runtimeConfig, client kubernetes.Interface, app, run string) error {
	for _, a := range addonsWithData {
		if addonNamespace(a) == app {
			return runAddonInstall(cfg, a, true)
		}
	}
	if a, ok := apps.Find(app); ok {
		return installApp(cfg, a)
	}
	if err := appbackup.Do(ctx, client, func(l string) { fmt.Println(l) }, "spec", app, apps.AnnotationCustom, run); err != nil {
		return err
	}
	text, err := appbackup.TakeSpec(ctx, client, app)
	if err != nil {
		return err
	}
	var a apps.App
	if err := json.Unmarshal([]byte(text), &a); err != nil || a.Name != app {
		return fmt.Errorf("the backup does not say how %s was installed", app)
	}
	return installApp(cfg, a)
}
