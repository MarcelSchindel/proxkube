package core

import (
	"os/exec"
	"strings"
	"testing"
)

func TestBashCommand(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("needs bash")
	}
	cmd := BashCommand("a='x y'\r\nif [ \"$a\" = \"x y\" ]; then\r\n  echo \"$a\" 'q\"' '\\n'\r\nfi\r\nexit 3\r\n")
	if strings.ContainsAny(cmd, "\r\n") {
		t.Errorf("line break in %q", cmd)
	}
	out, err := exec.Command("bash", "-c", cmd).Output()
	if string(out) != "x y q\" \\n\n" || err == nil {
		t.Errorf("out = %q, err = %v", out, err)
	}
}

func TestKubeconfigCommand(t *testing.T) {
	if got := KubeconfigCommand("windows", `C:\Users\me/.kube/config`); got != `$env:KUBECONFIG = "C:\Users\me\.kube\config"` {
		t.Error(got)
	}
	if got := KubeconfigCommand("linux", "/home/me/.kube/config"); got != "export KUBECONFIG=/home/me/.kube/config" {
		t.Error(got)
	}
}
