package main

import (
	"strings"
	"testing"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/appbackup"
)

func TestFlowAppBackup(t *testing.T) {
	r, _ := startTUI(t)
	r.openPage("app-backup")
	r.want("the NAS 192.168.1.5", "every day at 02:30", "immich", "backed up")
	r.save("app-backup")
	r.press("s")
	r.settle()
	r.want("A disk in a Proxmox server", "A NAS", "S3")
	r.press("enter")
	r.settle()
	r.want("/mnt/backup", "USB")
	r.press("enter")
	r.settle()
	r.press("enter")
	r.settle()
	r.want("✓  Done")
}

func TestFlowAppRestore(t *testing.T) {
	r, _ := startTUI(t)
	r.openPage("app-restore")
	r.want("vaultwarden", "immich")
	r.press("enter")
	r.settle()
	r.want("to confirm", "The present state is saved") // never without the name
	r.press("enter")
	r.settle()
	r.want("to confirm")
}

func TestJudgeAppBackup(t *testing.T) {
	now := time.Now()
	ok := map[string]appbackup.AppResult{"a": {OK: true}}
	for want, s := range map[string]appbackup.State{
		"is not on":    {Set: true},
		"is set up":    {Set: true, On: true},
		"failed":       {Set: true, On: true, Last: appbackup.Result{Started: now, Error: "x", Apps: ok}},
		"apps failed":  {Set: true, On: true, Last: appbackup.Result{Started: now, Apps: map[string]appbackup.AppResult{"a": {Error: "no space"}}}},
		"is old":       {Set: true, On: true, Last: appbackup.Result{Started: now.Add(-80 * time.Hour), Apps: ok}},
		"is backed up": {Set: true, On: true, Last: appbackup.Result{Started: now.Add(-9 * time.Hour), Apps: ok}},
	} {
		if it := judgeAppBackup(s, now); !strings.Contains(it.label, want) {
			t.Errorf("want %q, got %q", want, it.label)
		}
	}
}
