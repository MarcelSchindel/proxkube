package main

// backup_schedule.go — thin shim; all logic lives in internal/addon/backup.

import (
	"encoding/base64"
	"fmt"

	bkup "github.com/MarcelSchindel/proxkube/internal/addon/backup"
	"github.com/MarcelSchindel/proxkube/internal/install"
	sshpkg "github.com/MarcelSchindel/proxkube/internal/ssh"
)

// BackupKind / BackupStatus are re-exported for any remaining cmd callers.
type backupKind = bkup.Kind
type backupStatus = bkup.Status

const (
	backupKindEtcd = bkup.KindEtcd
	backupKindVM   = bkup.KindVM
)

func buildBackupDeps() bkup.Deps {
	return bkup.Deps{
		VMSSh:  sshpkg.VM,
		PVESSh: sshpkg.Run,
		WriteRemoteFile: func(cfg runtimeConfig, ip, remotePath, content, mode string) error {
			if mode == "" {
				mode = "600"
			}
			b64 := base64.StdEncoding.EncodeToString([]byte(content))
			cmd := fmt.Sprintf("echo '%s' | base64 -d | sudo tee %s >/dev/null && sudo chmod %s %s",
				b64, install.ShellEscape(remotePath), mode, install.ShellEscape(remotePath))
			_, err := sshpkg.VM(cfg, ip, cmd)
			return err
		},
	}
}

func runBackupScheduleCLI(cfg runtimeConfig, args []string) error {
	return bkup.RunCLI(buildBackupDeps(), cfg, args)
}

func gatherBackupSchedule(cfg runtimeConfig) ([]backupStatus, error) {
	return bkup.GatherSchedule(buildBackupDeps(), cfg)
}

func applyEtcdBackupSchedule(cfg runtimeConfig, schedule string, retention int, onLine func(string)) error {
	return bkup.ApplyEtcdSchedule(buildBackupDeps(), cfg, schedule, retention, onLine)
}

func removeEtcdBackupSchedule(cfg runtimeConfig, onLine func(string)) error {
	return bkup.RemoveEtcdSchedule(buildBackupDeps(), cfg, onLine)
}

func applyVMBackupSchedule(cfg runtimeConfig, schedule string, retention int, prefix string, onLine func(string)) error {
	return bkup.ApplyVMSchedule(buildBackupDeps(), cfg, schedule, retention, prefix, onLine)
}

func removeVMBackupSchedule(cfg runtimeConfig, onLine func(string)) error {
	return bkup.RemoveVMSchedule(buildBackupDeps(), cfg, onLine)
}
