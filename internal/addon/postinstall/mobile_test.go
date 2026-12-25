package postinstall

import (
	"regexp"
	"strings"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/manifest"
)

func TestMobilePVEScript(t *testing.T) {
	cfg := core.Config{ClusterName: "My Lab; rm", CPCount: 1, CPVMIDStart: 200, WorkerCount: 2, WorkerVMIDStart: 210}
	user := mobilePVEUser(cfg)
	if user != "proxkube-mobile-my-lab-rm@pve" {
		t.Fatalf("user %q", user)
	}
	readOnly := mobilePVEScript(user, nil)
	if strings.Contains(readOnly, "Snapshot") {
		t.Error("read-only access must not grant snapshots")
	}
	full := mobilePVEScript(user, mobileVMIDs(cfg))
	for _, want := range []string{"/vms/200 ", "/vms/210 ", "/vms/211 "} {
		if !strings.Contains(full, "pveum acl modify "+want) {
			t.Errorf("missing %s", want)
		}
	}
}

func TestParseMobilePVE(t *testing.T) {
	token, ca, err := parseMobilePVE("banner\n@@token\n{\"full-tokenid\":\"u@pve!app\",\"value\":\"s3\"}\n@@ca\nPEM\n")
	if err != nil || token != "u@pve!app=s3" || ca != "PEM\n" {
		t.Errorf("%q %q %v", token, ca, err)
	}
	if _, _, err := parseMobilePVE("pveum: command not found"); err == nil {
		t.Error("garbage must be an error")
	}
}

func TestMobileStackRights(t *testing.T) {
	render := func(actions bool) string {
		out, err := manifest.Render(manifest.MobileStack, manifest.MobileVars{Image: "i", ConfigHash: "h", Actions: actions})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if strings.Contains(render(false), "pods/eviction") || !strings.Contains(render(true), "pods/eviction") {
		t.Error("eviction must be granted only with MOBILE_ACTIONS")
	}
}

func TestNewAccessCode(t *testing.T) {
	a, b := newAccessCode(), newAccessCode()
	if a == b || !regexp.MustCompile(`^([A-Z2-9]{4}-){3}[A-Z2-9]{4}$`).MatchString(a) {
		t.Errorf("unexpected code format (length %d)", len(a))
	}
}
