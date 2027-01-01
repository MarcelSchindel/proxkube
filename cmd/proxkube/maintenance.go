package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

// maintenance.go – what is due once a week: a snapshot of all VMs, a backup of
// the cluster that is tested, new certificates when they end soon and, if
// wanted, updates of the add-ons. cron of this computer starts it by itself.

const (
	certsDue        = 30 // days
	maintenanceMark = "# proxkube maintenance "
)

// maintenanceResult is how the last one ended.
type maintenanceResult struct {
	Time   time.Time `json:"time"`
	OK     bool      `json:"ok"`
	Failed string    `json:"failed,omitempty"` // the step
}

// maintenancePlan is when it runs by itself.
type maintenancePlan struct {
	On      bool               `json:"on"`
	Day     int                `json:"day"` // 0: Sunday
	Hour    int                `json:"hour"`
	Updates bool               `json:"updates"`
	Last    *maintenanceResult `json:"last,omitempty"`
}

func proxkubeDir() string { return filepath.Dir(core.DefaultConfigPath()) }

func maintenanceFile(cfg runtimeConfig, ext string) string {
	return filepath.Join(proxkubeDir(), "maintenance-"+cfg.ClusterName+ext)
}

type maintenanceStep struct {
	title string
	args  []string
}

func maintenanceSteps(now time.Time, certs []certStatusEntry, outdated []outdatedEntry, appList []appUpdate) []maintenanceStep {
	steps := []maintenanceStep{{"Snapshot of all VMs", []string{"vm-snap", "create", "pre-maintenance-" + now.Format("060102-1504"), "--keep-pre", "3"}},
		{"Back up the cluster", []string{"etcd-snap", "create"}}, {"Test the backup", []string{"etcd-snap", "verify"}}}
	for _, c := range certs {
		if c.Kind == "kubeadm" && c.Error == "" && c.Days >= 0 && c.Days < certsDue {
			steps = append(steps, maintenanceStep{"Renew the certificates", []string{"cert-rotate", "--yes"}})
			break
		}
	}
	for _, e := range outdated {
		if e.Outdated {
			steps = append(steps, maintenanceStep{"Update " + e.Addon, []string{"addon", "upgrade", e.Addon}})
		}
	}
	for _, u := range appList {
		if u.New {
			steps = append(steps, maintenanceStep{"Update " + u.App, []string{"app", "update", u.App}})
		}
	}
	return steps
}

func runMaintenanceCLI(cfg runtimeConfig, cfgPath string, args []string) error {
	rest := collectCommandArgs(args, "maintenance")
	sub := ""
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		sub = rest[0]
	}
	switch sub {
	case "":
		return runMaintenance(cfg, cfgPath, hasFlag(args, "--updates"))
	case "status":
		p, err := readMaintenancePlan(cfg)
		if err != nil {
			return err
		}
		if hasFlag(args, "--json") {
			return printJSON(p)
		}
		fmt.Println(p)
		return nil
	case "on":
		day, err1 := strconv.Atoi(firstNonEmpty(flagString(rest, "--day"), "0"))
		hour, err2 := strconv.Atoi(firstNonEmpty(flagString(rest, "--hour"), "3"))
		if err1 != nil || err2 != nil || day < 0 || day > 6 || hour < 0 || hour > 23 {
			return errors.New("usage: proxkube maintenance on --day <0-6, 0 is Sunday> --hour <0-23> [--updates]")
		}
		return setMaintenance(cfg, cfgPath, &maintenancePlan{On: true, Day: day, Hour: hour, Updates: hasFlag(rest, "--updates")})
	case "off":
		return setMaintenance(cfg, cfgPath, nil)
	}
	return fmt.Errorf("unknown maintenance subcommand %q — use: on, off, status, or nothing to run it now", sub)
}

// runMaintenance does one step after the other. What fails stops it: without
// a good backup nothing is changed.
func runMaintenance(cfg runtimeConfig, cfgPath string, updates bool) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	var outdated []outdatedEntry
	var appList []appUpdate
	res := maintenanceResult{Time: time.Now(), OK: true}
	if updates {
		outdated, err = gatherOutdated(cfg)
		if s, berr := appBackupOn(cfg); err == nil && berr == nil && s { // without a way back only by hand
			appList, err = gatherAppUpdates(cfg)
		}
		if err != nil {
			res.OK, res.Failed = false, "Look for updates"
			err = fmt.Errorf("look for updates: %w", err)
		}
	}
	if err == nil {
		for _, s := range maintenanceSteps(res.Time, gatherCertStatus(cfg), outdated, appList) {
			fmt.Println("→ " + s.title)
			cmd := exec.Command(exe, append([]string{"--config", cfgPath}, s.args...)...) //nolint:gosec // our own program
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			if err = cmd.Run(); err != nil {
				res.OK, res.Failed = false, s.title
				err = fmt.Errorf("%s: %w", s.title, err)
				break
			}
		}
	}
	b, jerr := json.Marshal(res)
	if jerr == nil {
		jerr = errors.Join(os.MkdirAll(proxkubeDir(), 0o700), os.WriteFile(maintenanceFile(cfg, ".json"), b, 0o600))
	}
	if err == nil {
		fmt.Println("✓ Maintenance finished")
	}
	return errors.Join(err, jerr)
}

func lastMaintenance(cfg runtimeConfig) *maintenanceResult {
	b, err := os.ReadFile(maintenanceFile(cfg, ".json"))
	var r maintenanceResult
	if err != nil || json.Unmarshal(b, &r) != nil {
		return nil
	}
	return &r
}

func (p maintenancePlan) String() string {
	out := "off"
	if p.On {
		out = fmt.Sprintf("every %s at %02d:00", weekdays[p.Day], p.Hour)
		if p.Updates {
			out += ", with updates of the add-ons"
		}
	}
	if p.Last != nil {
		out += "\nlast time " + p.Last.Time.Local().Format("2006-01-02 15:04") + ": "
		if p.Last.OK {
			out += "fine"
		} else {
			out += "failed at “" + p.Last.Failed + "”"
		}
	}
	return out
}

// ── cron ──────────────────────────────────────────────────────────────────────

var errNoCron = errors.New("this needs cron on this computer, and it is not installed. On Ubuntu and Debian: sudo apt install cron")

func readCrontab() (string, error) {
	if _, err := exec.LookPath("crontab"); err != nil {
		return "", errNoCron
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "crontab", "-l")
	var out, bad strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &bad
	if err := cmd.Run(); err != nil {
		if strings.Contains(bad.String(), "no crontab") {
			return "", nil
		}
		return "", fmt.Errorf("crontab: %w %s", err, strings.TrimSpace(bad.String()))
	}
	return out.String(), nil
}

func readMaintenancePlan(cfg runtimeConfig) (maintenancePlan, error) {
	tab, err := readCrontab()
	if err != nil {
		return maintenancePlan{}, err
	}
	p := parseMaintenance(tab, cfg.ClusterName)
	p.Last = lastMaintenance(cfg)
	return p, nil
}

func parseMaintenance(tab, cluster string) maintenancePlan {
	p := maintenancePlan{Hour: 3}
	for _, l := range strings.Split(tab, "\n") {
		if !strings.HasSuffix(l, maintenanceMark+cluster) {
			continue
		}
		f := strings.Fields(l)
		hour, err1 := strconv.Atoi(f[1])
		day, err2 := strconv.Atoi(f[4])
		if err1 == nil && err2 == nil && day >= 0 && day < 7 {
			p.On, p.Hour, p.Day, p.Updates = true, hour, day, strings.Contains(l, " --updates ")
		}
	}
	return p
}

// withMaintenance replaces our line and leaves all others as they are.
func withMaintenance(tab, cluster, line string) string {
	var keep []string
	for _, l := range strings.Split(strings.TrimRight(tab, "\n"), "\n") {
		if l != "" && !strings.HasSuffix(l, maintenanceMark+cluster) {
			keep = append(keep, l)
		}
	}
	if line != "" {
		keep = append(keep, line)
	}
	if len(keep) == 0 {
		return ""
	}
	return strings.Join(keep, "\n") + "\n"
}

// maintenanceLine is the line for cron. cron knows no PATH and no HOME of a
// shell, and a % would end the command.
func maintenanceLine(p maintenancePlan, exe, cfgPath, log, cluster string) string {
	quote := func(s string) string {
		return strings.ReplaceAll("'"+strings.ReplaceAll(s, "'", `'\''`)+"'", "%", `\%`)
	}
	flags := " "
	if p.Updates {
		flags = " --updates "
	}
	return fmt.Sprintf("0 %d * * %d PATH=%s %s --config %s maintenance%s> %s 2>&1 %s%s", p.Hour, p.Day, quote(os.Getenv("PATH")), quote(exe), quote(cfgPath), flags, quote(log), maintenanceMark, cluster)
}

func setMaintenance(cfg runtimeConfig, cfgPath string, p *maintenancePlan) error {
	tab, err := readCrontab()
	if err != nil {
		return err
	}
	line := ""
	if p != nil {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		if cfgPath == "" {
			if cfgPath, err = autoDetectConfig(); err != nil {
				return err
			}
		}
		if cfgPath, err = filepath.Abs(cfgPath); err != nil {
			return err
		}
		if err := os.MkdirAll(proxkubeDir(), 0o700); err != nil {
			return err
		}
		line = maintenanceLine(*p, exe, cfgPath, maintenanceFile(cfg, ".log"), cfg.ClusterName)
	}
	cmd := exec.Command("crontab", "-")
	cmd.Stdin = strings.NewReader(withMaintenance(tab, cfg.ClusterName, line))
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("crontab: %w %s", err, strings.TrimSpace(string(out)))
	}
	if p == nil {
		fmt.Println("✓ off")
		return nil
	}
	fmt.Println("✓ " + p.String())
	fmt.Println("  This computer must be on at that time.")
	return nil
}
