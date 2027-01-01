package main

// backup_schedule.go — thin shim; all logic lives in internal/addon/backup.

import (
	"encoding/base64"
	"fmt"

	bkup "github.com/MarcelSchindel/proxkube/internal/addon/backup"
	"github.com/MarcelSchindel/proxkube/internal/install"
	sshpkg "github.com/MarcelSchindel/proxkube/internal/ssh"
)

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
