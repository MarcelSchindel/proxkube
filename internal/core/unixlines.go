package core

import (
	"encoding/base64"
	"strings"
)

// UnixLines gives a script the line ends that Linux needs. Built on Windows,
// embedded files can have CRLF, and bash does not even start those.
func UnixLines(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }

// BashCommand packs a script into one command without line breaks and quotes of
// its own, so that no shell or ssh.exe on the way can change it. The script
// keeps its standard input.
func BashCommand(script string) string {
	return `bash -c "$(echo ` + base64.StdEncoding.EncodeToString([]byte(UnixLines(script))) + ` | base64 -d)"`
}

// KubeconfigCommand sets KUBECONFIG in the shell of this computer.
func KubeconfigCommand(goos, path string) string {
	if goos == "windows" {
		return `$env:KUBECONFIG = "` + strings.ReplaceAll(path, "/", `\`) + `"`
	}
	return "export KUBECONFIG=" + path
}
