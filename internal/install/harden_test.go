package install

import (
	"os/exec"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

func hardenedConfig() core.Config {
	return core.Config{ClusterName: "homelab", PodCIDR: "10.244.0.0/16", ServiceCIDR: "10.96.0.0/12", DNSDomain: "cluster.local", CPIPStart: "192.168.1.13",
		RawEnv: map[string]string{"SECURITY_PROFILE": "hardened", EncryptionKey: NewEncryptionKey()}}
}

func TestKubeadmConfigIsValid(t *testing.T) {
	cfg := hardenedConfig()
	for _, hard := range []bool{true, false} {
		if !hard {
			cfg.RawEnv = nil
		}
		for _, sans := range [][]string{nil, {"203.0.113.7"}} {
			docs := strings.Split(kubeadmConfig(cfg, "1.36.1", "192.168.1.10", sans), "---\n")
			if len(docs) != 2 {
				t.Fatalf("%d documents", len(docs))
			}
			var c struct {
				APIServer *struct {
					CertSANs     []string            `json:"certSANs"`
					ExtraArgs    []map[string]string `json:"extraArgs"`
					ExtraVolumes []map[string]any    `json:"extraVolumes"`
				} `json:"apiServer"`
				Scheduler *struct{} `json:"scheduler"`
			}
			var k map[string]any
			if err := yaml.Unmarshal([]byte(docs[0]), &c); err != nil {
				t.Fatal(err)
			}
			if err := yaml.Unmarshal([]byte(docs[1]), &k); err != nil {
				t.Fatal(err)
			}
			if (c.Scheduler != nil) != hard || (k["protectKernelDefaults"] == true) != hard || (c.APIServer == nil) != (!hard && sans == nil) {
				t.Errorf("hardened %v, names %v: %+v %v", hard, sans, c, k)
			}
			if hard && (len(c.APIServer.ExtraArgs) != 10 || len(c.APIServer.ExtraVolumes) != 2 || len(c.APIServer.CertSANs) != len(sans)) {
				t.Errorf("%+v", c.APIServer)
			}
		}
	}
}

func TestHardenFiles(t *testing.T) {
	cfg := hardenedConfig()
	files, err := HardenFiles(cfg)
	if err != nil || len(files) != 3 {
		t.Fatal(files, err)
	}
	for path, text := range files {
		var v map[string]any
		if err := yaml.UnmarshalStrict([]byte(text), &v); err != nil || v["kind"] == nil {
			t.Errorf("%s: %v", path, err)
		}
		if !strings.Contains(kubeadmConfig(cfg, "1.36.1", "192.168.1.10", nil), path) {
			t.Errorf("nobody reads %s", path)
		}
	}
	for _, bad := range []string{"", "abc", "c2hvcnQ="} {
		cfg.RawEnv[EncryptionKey] = bad
		if _, err := HardenFiles(cfg); err == nil {
			t.Errorf("the key %q was accepted", bad)
		}
	}
}

// The key must not stay behind in /tmp, and must not show up in a command.
func TestTheKeyIsOnlyInTheFile(t *testing.T) {
	cfg := hardenedConfig()
	vm := &fakeVM{written: map[string]string{}}
	deps := vm.deps()
	var cmds []string
	deps.VMSSSH = func(_ core.Config, _, cmd string) (string, error) { cmds = append(cmds, cmd); return "", nil }
	if err := HardenControlPlane(deps, cfg, "192.168.1.13"); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(cmds, "\n")
	if strings.Contains(all, cfg.RawEnv[EncryptionKey]) {
		t.Error("the key is in a command")
	}
	for path, text := range vm.written {
		if !strings.Contains(all, "sudo rm -f "+path) {
			t.Errorf("%s stays (%d bytes)", path, len(text))
		}
	}
	if len(vm.written) != 3 {
		t.Errorf("%d files", len(vm.written))
	}
	cfg.RawEnv = nil
	cmds = nil
	if err := HardenControlPlane(deps, cfg, "192.168.1.13"); err != nil || cmds != nil {
		t.Error("a standard cluster was changed", cmds, err)
	}
}

func TestNodeScripts(t *testing.T) {
	for name, s := range map[string]string{"node": HardenNodeScript, "kernel": HardenKernelScript} {
		if out, err := exec.Command("bash", "-n", "-c", "set -euo pipefail\n"+s).CombinedOutput(); err != nil {
			t.Errorf("%s: %s", name, out)
		}
	}
	if strings.Contains(HardenKernelScript, "ssh") {
		t.Error("the SSH of a machine of the user would be changed")
	}
	// what the kubelet checks with protectKernelDefaults
	for _, l := range []string{"vm.overcommit_memory = 1", "vm.panic_on_oom = 0", "kernel.panic = 10", "kernel.panic_on_oops = 1", "kernel.keys.root_maxkeys = 1000000", "kernel.keys.root_maxbytes = 25000000"} {
		if !strings.Contains(HardenKernelScript, l+"\n") {
			t.Error("missing:", l)
		}
	}
}
