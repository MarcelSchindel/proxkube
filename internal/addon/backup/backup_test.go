package backup

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

// ─── mockDeps ─────────────────────────────────────────────────────────────────

// mockDeps captures SSH commands sent via the Deps callbacks so tests can
// verify the exact interactions without a real Proxmox host.
type mockDeps struct {
	// vmCmds collects commands forwarded to VMSSh in call order.
	vmCmds []string
	// pveCmds collects commands forwarded to PVESSh in call order.
	pveCmds []string
	// files records WriteRemoteFile calls as "ip:path" → content.
	files map[string]string

	// If nonNil, vmSSH and pveSSH return this error.
	vmErr  error
	pveErr error
	// writeErr, if nonNil, is returned by WriteRemoteFile.
	writeErr error

	// probeResponses are consumed one-by-one by VMSSh / PVESSh when responding
	// to probeStatus calls during GatherSchedule tests.
	vmProbeResp  []string
	pveProbeResp []string
}

func newMockDeps() *mockDeps {
	return &mockDeps{files: map[string]string{}}
}

func (m *mockDeps) deps() Deps {
	return Deps{
		VMSSh: func(cfg core.Config, ip, cmd string) (string, error) {
			m.vmCmds = append(m.vmCmds, cmd)
			if m.vmErr != nil {
				return "", m.vmErr
			}
			if len(m.vmProbeResp) > 0 {
				r := m.vmProbeResp[0]
				m.vmProbeResp = m.vmProbeResp[1:]
				return r, nil
			}
			return "", nil
		},
		PVESSh: func(cfg core.Config, cmd string) (string, error) {
			m.pveCmds = append(m.pveCmds, cmd)
			if m.pveErr != nil {
				return "", m.pveErr
			}
			if len(m.pveProbeResp) > 0 {
				r := m.pveProbeResp[0]
				m.pveProbeResp = m.pveProbeResp[1:]
				return r, nil
			}
			return "", nil
		},
		WriteRemoteFile: func(cfg core.Config, ip, remotePath, content, mode string) error {
			if m.writeErr != nil {
				return m.writeErr
			}
			m.files[ip+":"+remotePath] = content
			return nil
		},
	}
}

// testConfig returns a minimal Config suitable for backup tests.
func testConfig() core.Config {
	return core.Config{
		ClusterName:   "testcluster",
		CPIPStart:     "10.0.0.1",
		ETCDBackupDir: "/var/lib/etcd-backups",
		ProxmoxHost:   "pve.local",
	}
}

// ─── ValidateCronExpr ─────────────────────────────────────────────────────────

func TestValidateCronExpr(t *testing.T) {
	cases := []struct {
		name    string
		expr    string
		wantErr bool
	}{
		{"valid 5-field", "0 3 * * *", false},
		{"valid with values", "15 4 1 * 0", false},
		{"valid complex", "*/5 0-6 1,15 * 1-5", false},
		{"empty string", "", true},
		{"too few - 4 fields", "0 3 * *", true},
		{"too few - 1 field", "0", true},
		{"too many - 6 fields", "0 3 * * * *", true},
		{"whitespace only", "   ", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := ValidateCronExpr(c.expr)
			if (err != nil) != c.wantErr {
				t.Errorf("ValidateCronExpr(%q): got err=%v, wantErr=%v", c.expr, err, c.wantErr)
			}
		})
	}
}

// ─── ParseScheduleFlags ───────────────────────────────────────────────────────

func TestParseScheduleFlags(t *testing.T) {
	cases := []struct {
		name        string
		args        []string
		defaultSch  string
		defaultKeep int
		wantSch     string
		wantKeep    int
	}{
		{
			name:        "defaults when no flags",
			args:        []string{},
			defaultSch:  "0 3 * * *",
			defaultKeep: 7,
			wantSch:     "0 3 * * *",
			wantKeep:    7,
		},
		{
			name:        "--schedule flag",
			args:        []string{"--schedule", "15 2 * * *"},
			defaultSch:  "0 3 * * *",
			defaultKeep: 7,
			wantSch:     "15 2 * * *",
			wantKeep:    7,
		},
		{
			name:        "--schedule= inline",
			args:        []string{"--schedule=30 1 * * 0"},
			defaultSch:  "0 3 * * *",
			defaultKeep: 7,
			wantSch:     "30 1 * * 0",
			wantKeep:    7,
		},
		{
			name:        "--keep flag",
			args:        []string{"--keep", "14"},
			defaultSch:  "0 3 * * *",
			defaultKeep: 7,
			wantSch:     "0 3 * * *",
			wantKeep:    14,
		},
		{
			name:        "--keep= inline",
			args:        []string{"--keep=3"},
			defaultSch:  "0 3 * * *",
			defaultKeep: 7,
			wantSch:     "0 3 * * *",
			wantKeep:    3,
		},
		{
			name:        "combined flags",
			args:        []string{"--schedule", "0 4 * * 0", "--keep", "10"},
			defaultSch:  "0 3 * * *",
			defaultKeep: 7,
			wantSch:     "0 4 * * 0",
			wantKeep:    10,
		},
		{
			name:        "unknown flags are ignored",
			args:        []string{"--verbose", "--unknown=foo", "--keep=5"},
			defaultSch:  "0 3 * * *",
			defaultKeep: 7,
			wantSch:     "0 3 * * *",
			wantKeep:    5,
		},
		{
			name:        "--schedule at end of args without value",
			args:        []string{"--schedule"},
			defaultSch:  "0 3 * * *",
			defaultKeep: 7,
			wantSch:     "0 3 * * *", // no next arg → default preserved
			wantKeep:    7,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			gotSch, gotKeep := ParseScheduleFlags(c.args, c.defaultSch, c.defaultKeep)
			if gotSch != c.wantSch {
				t.Errorf("schedule: got %q, want %q", gotSch, c.wantSch)
			}
			if gotKeep != c.wantKeep {
				t.Errorf("keep: got %d, want %d", gotKeep, c.wantKeep)
			}
		})
	}
}

// ─── ApplyEtcdSchedule ────────────────────────────────────────────────────────

func TestApplyEtcdSchedule_Success(t *testing.T) {
	md := newMockDeps()
	cfg := testConfig()
	var lines []string
	err := ApplyEtcdSchedule(md.deps(), cfg, "0 3 * * *", 7, func(l string) { lines = append(lines, l) })
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Both files should have been written.
	cp1 := "10.0.0.1"
	if _, ok := md.files[cp1+":"+etcdScriptRemotePath]; !ok {
		t.Errorf("script not written to %s:%s", cp1, etcdScriptRemotePath)
	}
	if _, ok := md.files[cp1+":"+EtcdCronRemotePath]; !ok {
		t.Errorf("cron not written to %s:%s", cp1, EtcdCronRemotePath)
	}

	// Cron file content must embed the schedule and backup dir.
	cronContent := md.files[cp1+":"+EtcdCronRemotePath]
	if !strings.Contains(cronContent, "0 3 * * *") {
		t.Errorf("cron content missing schedule expression: %q", cronContent)
	}
	if !strings.Contains(cronContent, cfg.ETCDBackupDir) {
		t.Errorf("cron content missing backup dir: %q", cronContent)
	}
	if !strings.Contains(cronContent, "7") {
		t.Errorf("cron content missing retention: %q", cronContent)
	}

	// onLine must be called at least for the success message.
	found := false
	for _, l := range lines {
		if strings.Contains(l, "etcd backup schedule installed") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("success message not emitted; lines: %v", lines)
	}
}

func TestApplyEtcdSchedule_InvalidCron(t *testing.T) {
	md := newMockDeps()
	err := ApplyEtcdSchedule(md.deps(), testConfig(), "bad cron", 7, func(string) {})
	if err == nil {
		t.Error("expected error for invalid cron expression, got nil")
	}
	if len(md.files) != 0 {
		t.Error("no files should be written when cron is invalid")
	}
}

func TestApplyEtcdSchedule_RetentionTooLow(t *testing.T) {
	md := newMockDeps()
	err := ApplyEtcdSchedule(md.deps(), testConfig(), "0 3 * * *", 0, func(string) {})
	if err == nil {
		t.Error("expected error for retention < 1, got nil")
	}
}

func TestApplyEtcdSchedule_WriteScriptError(t *testing.T) {
	md := newMockDeps()
	md.writeErr = errors.New("ssh write failed")
	err := ApplyEtcdSchedule(md.deps(), testConfig(), "0 3 * * *", 7, func(string) {})
	if err == nil {
		t.Error("expected error when WriteRemoteFile fails, got nil")
	}
}

// ─── RemoveEtcdSchedule ───────────────────────────────────────────────────────

func TestRemoveEtcdSchedule_Success(t *testing.T) {
	md := newMockDeps()
	var lines []string
	err := RemoveEtcdSchedule(md.deps(), testConfig(), func(l string) { lines = append(lines, l) })
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Must have sent exactly one VM SSH command containing "rm -f".
	if len(md.vmCmds) != 1 {
		t.Fatalf("expected 1 vmCmd, got %d: %v", len(md.vmCmds), md.vmCmds)
	}
	if !strings.Contains(md.vmCmds[0], "rm -f") {
		t.Errorf("remove command does not contain 'rm -f': %q", md.vmCmds[0])
	}
	if !strings.Contains(md.vmCmds[0], EtcdCronRemotePath) {
		t.Errorf("remove command does not reference cron path: %q", md.vmCmds[0])
	}

	found := false
	for _, l := range lines {
		if strings.Contains(l, "etcd backup schedule removed") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("removal success message not emitted; lines: %v", lines)
	}
}

func TestRemoveEtcdSchedule_SSHError(t *testing.T) {
	md := newMockDeps()
	md.vmErr = errors.New("connection refused")
	err := RemoveEtcdSchedule(md.deps(), testConfig(), func(string) {})
	if err == nil {
		t.Error("expected error when SSH fails, got nil")
	}
}

// ─── ApplyVMSchedule ─────────────────────────────────────────────────────────

func TestApplyVMSchedule_Success(t *testing.T) {
	md := newMockDeps()
	cfg := testConfig()
	var lines []string
	err := ApplyVMSchedule(md.deps(), cfg, "0 4 * * 0", 4, "auto", func(l string) { lines = append(lines, l) })
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Two PVE SSH commands: one to write the script, one to write the cron.
	if len(md.pveCmds) != 2 {
		t.Fatalf("expected 2 pveCmds, got %d: %v", len(md.pveCmds), md.pveCmds)
	}
	// First command should install the script.
	if !strings.Contains(md.pveCmds[0], vmScriptRemotePath) {
		t.Errorf("first PVE cmd should reference script path: %q", md.pveCmds[0])
	}
	// Second command should install the cron file and embed schedule.
	if !strings.Contains(md.pveCmds[1], "0 4 * * 0") {
		t.Errorf("second PVE cmd should contain cron schedule: %q", md.pveCmds[1])
	}
	if !strings.Contains(md.pveCmds[1], cfg.ClusterName) {
		t.Errorf("second PVE cmd should contain cluster name: %q", md.pveCmds[1])
	}

	found := false
	for _, l := range lines {
		if strings.Contains(l, "VM backup schedule installed") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("success message not emitted; lines: %v", lines)
	}
}

func TestApplyVMSchedule_InvalidCron(t *testing.T) {
	md := newMockDeps()
	err := ApplyVMSchedule(md.deps(), testConfig(), "not valid", 4, "auto", func(string) {})
	if err == nil {
		t.Error("expected error for invalid cron expression, got nil")
	}
	if len(md.pveCmds) != 0 {
		t.Error("no SSH calls expected when cron is invalid")
	}
}

func TestApplyVMSchedule_RetentionTooLow(t *testing.T) {
	md := newMockDeps()
	err := ApplyVMSchedule(md.deps(), testConfig(), "0 4 * * 0", 0, "auto", func(string) {})
	if err == nil {
		t.Error("expected error for retention < 1, got nil")
	}
}

func TestApplyVMSchedule_EmptyPrefixDefaultsToAuto(t *testing.T) {
	md := newMockDeps()
	err := ApplyVMSchedule(md.deps(), testConfig(), "0 4 * * 0", 4, "", func(string) {})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// The cron command should contain "auto" as the prefix.
	if len(md.pveCmds) < 2 {
		t.Fatalf("expected ≥2 pveCmds, got %d", len(md.pveCmds))
	}
	if !strings.Contains(md.pveCmds[1], "auto") {
		t.Errorf("empty prefix should default to 'auto' in cron cmd: %q", md.pveCmds[1])
	}
}

func TestApplyVMSchedule_SSHError(t *testing.T) {
	md := newMockDeps()
	md.pveErr = errors.New("network down")
	err := ApplyVMSchedule(md.deps(), testConfig(), "0 4 * * 0", 4, "auto", func(string) {})
	if err == nil {
		t.Error("expected error when PVE SSH fails, got nil")
	}
}

// ─── GatherSchedule ───────────────────────────────────────────────────────────

func TestGatherSchedule_BothAbsent(t *testing.T) {
	md := newMockDeps()
	// Both probe SSH calls return "__absent__".
	md.vmProbeResp = []string{"__absent__"}
	md.pveProbeResp = []string{"__absent__"}

	statuses, err := GatherSchedule(md.deps(), testConfig())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(statuses) != 2 {
		t.Fatalf("expected 2 statuses, got %d", len(statuses))
	}
	for _, s := range statuses {
		if s.Installed {
			t.Errorf("status %v should not be installed when cron is absent", s.Kind)
		}
		if s.Err != "" {
			t.Errorf("unexpected error in status %v: %s", s.Kind, s.Err)
		}
	}
}

func TestGatherSchedule_EtcdInstalled(t *testing.T) {
	md := newMockDeps()
	// Simulate an installed etcd cron entry on cp-1.
	cronContent := fmt.Sprintf(
		"SHELL=/bin/bash\nPATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin\n"+
			"0 3 * * * root %s /var/lib/etcd-backups 7 >> /var/log/proxkube-backup-etcd.log 2>&1\n",
		etcdScriptRemotePath)
	md.vmProbeResp = []string{cronContent}
	md.pveProbeResp = []string{"__absent__"}

	statuses, err := GatherSchedule(md.deps(), testConfig())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(statuses) != 2 {
		t.Fatalf("expected 2 statuses, got %d", len(statuses))
	}

	etcd := statuses[0]
	if !etcd.Installed {
		t.Error("etcd status should be installed")
	}
	if etcd.Schedule != "0 3 * * *" {
		t.Errorf("etcd schedule = %q, want %q", etcd.Schedule, "0 3 * * *")
	}
	if etcd.Retention != 7 {
		t.Errorf("etcd retention = %d, want 7", etcd.Retention)
	}
	if etcd.Kind != KindEtcd {
		t.Errorf("etcd kind = %v, want KindEtcd", etcd.Kind)
	}

	vm := statuses[1]
	if vm.Installed {
		t.Error("vm status should not be installed")
	}
}

func TestGatherSchedule_VMInstalledEtcdSSHError(t *testing.T) {
	md := newMockDeps()
	// vm SSH returns an error; pve SSH returns installed content.
	md.vmErr = errors.New("timeout")
	cronContent := fmt.Sprintf(
		"SHELL=/bin/bash\nPATH=/usr/local/sbin\n"+
			"0 4 * * 0 root %s testcluster 4 auto >> /var/log/proxkube-backup-vm.log 2>&1\n",
		vmScriptRemotePath)
	md.pveProbeResp = []string{cronContent}

	statuses, err := GatherSchedule(md.deps(), testConfig())
	if err != nil {
		t.Fatalf("unexpected error from GatherSchedule itself: %v", err)
	}
	if len(statuses) != 2 {
		t.Fatalf("expected 2 statuses, got %d", len(statuses))
	}

	etcd := statuses[0]
	if etcd.Err == "" {
		t.Error("etcd status should carry SSH error")
	}
	vm := statuses[1]
	if !vm.Installed {
		t.Error("vm status should be installed")
	}
}

// ─── Kind.String ─────────────────────────────────────────────────────────────

func TestKindString(t *testing.T) {
	if s := KindEtcd.String(); s != "etcd" {
		t.Errorf("KindEtcd.String() = %q, want %q", s, "etcd")
	}
	if s := KindVM.String(); s != "vm" {
		t.Errorf("KindVM.String() = %q, want %q", s, "vm")
	}
	if s := Kind(99).String(); s != "?" {
		t.Errorf("Kind(99).String() = %q, want %q", s, "?")
	}
}

func TestEtcdScheduleOnEveryControlPlane(t *testing.T) {
	cfg := testConfig()
	cfg.CPCount = 3
	md := newMockDeps()
	if err := ApplyEtcdSchedule(md.deps(), cfg, "0 3 * * *", 7, func(string) {}); err != nil {
		t.Fatal(err)
	}
	for _, ip := range []string{"10.0.0.1", "10.0.0.2", "10.0.0.3"} {
		if md.files[ip+":"+EtcdCronRemotePath] == "" || md.files[ip+":"+etcdScriptRemotePath] == "" {
			t.Errorf("%s has no schedule", ip)
		}
	}
	cron := md.files["10.0.0.1:"+EtcdCronRemotePath]
	for want, resp := range map[string][]string{"": {cron, cron, cron}, "Save it again": {cron, "__absent__", "__absent__"}} {
		md.vmProbeResp, md.pveProbeResp = resp, []string{"__absent__"}
		st, _ := GatherSchedule(md.deps(), cfg)
		if !st[0].Installed || st[0].Retention != 7 || (st[0].Err == "") != (want == "") || !strings.Contains(st[0].Err, want) {
			t.Errorf("status = %+v", st[0])
		}
	}
}
