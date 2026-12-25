package ssh

import (
	"os"
	"strings"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

func TestVMOptionsJumpThroughHetznerHost(t *testing.T) {
	cfg := core.Config{ProxmoxHost: "192.0.2.7", ProxmoxUser: "root", ProxmoxSSHKey: `C:\Users\A B\id`, RawEnv: map[string]string{"DEPLOY_TARGET": "hetzner"}}
	if s := strings.Join(VMOptions(cfg, "10.10.10.200"), " "); strings.Contains(s, "ProxyCommand") {
		t.Error("jump without HETZNER_PUBLIC_IP: existing setups with a route would change")
	}
	cfg.RawEnv["HETZNER_PUBLIC_IP"] = "192.0.2.7"
	o := VMOptions(cfg, "10.10.10.200")
	if s := strings.Join(o, " "); !strings.Contains(s, `-i "C:\Users\A B\id"`) || !strings.Contains(s, "-W %h:%p root@192.0.2.7") {
		t.Errorf("options = %s", s)
	}
	if o[len(o)-1] != "ubuntu@10.10.10.200" {
		t.Errorf("target = %s", o[len(o)-1])
	}
}

// TestJumpLive connects to this machine through itself (Desktop workflow, needs a running sshd).
func TestJumpLive(t *testing.T) {
	key := os.Getenv("PROXKUBE_JUMP_KEY")
	if key == "" {
		t.Skip("PROXKUBE_JUMP_KEY is not set")
	}
	user := os.Getenv("USERNAME")
	if user == "" {
		user = os.Getenv("USER")
	}
	cfg := core.Config{ProxmoxHost: "127.0.0.1", ProxmoxUser: user, TemplateUser: user, ProxmoxSSHKey: key,
		RawEnv: map[string]string{"DEPLOY_TARGET": "hetzner", "HETZNER_PUBLIC_IP": "127.0.0.1"}}
	out, err := VM(cfg, "127.0.0.1", "echo jump-ok")
	if err != nil || !strings.Contains(out, "jump-ok") {
		t.Fatalf("%v: %s", err, out)
	}
}
