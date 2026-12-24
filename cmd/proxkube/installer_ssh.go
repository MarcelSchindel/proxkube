package main

import (
	"encoding/base64"
	"fmt"
)

func writeRemoteFile(cfg runtimeConfig, ip, remotePath, content string, mode string) error {
	if mode == "" {
		mode = "600"
	}
	b64 := base64.StdEncoding.EncodeToString([]byte(content))
	cmd := fmt.Sprintf("echo '%s' | base64 -d | sudo tee %s >/dev/null && sudo chmod %s %s", b64, shellEscape(remotePath), mode, shellEscape(remotePath))
	_, err := vmSSH(cfg, ip, cmd)
	return err
}
