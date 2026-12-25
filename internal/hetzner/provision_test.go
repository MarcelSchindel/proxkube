package hetzner

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"
)

const disksJSON = `{"blockdevices":[{"name":"nvme0n1","size":512110190592,"rota":false,"rm":false,"type":"disk","tran":"nvme"},{"name":"nvme1n1","size":512110190592,"rota":false,"rm":false,"type":"disk","tran":"nvme"},{"name":"sda","size":4000787030016,"rota":true,"rm":false,"type":"disk","tran":"sata"}]}`

// fakeServer behaves like the machine: it runs one system at a time and
// changes it on resets, reboots and finished jobs.
type fakeServer struct {
	system    string // "other", "rescue", "debian", "pve-kernel", "pve"
	kvm       string
	boots     int
	pinned    string
	jobs      []string
	failJob   string
	installed bool
	dropPolls int
	configs   string
	scripts   []string
	node      string
}

func (s *fakeServer) Forget() error      { s.pinned = ""; return nil }
func (s *fakeServer) Pin(k string) error { s.pinned = k; return nil }
func (s *fakeServer) Fingerprints(context.Context) ([]string, error) {
	return []string{"c1:e4:08:73:dd:f7:e9:d1:94:ab:e9:0f:28:b2:d2:ed"}, nil
}

func (s *fakeServer) Run(_ context.Context, command, stdin string) (string, error) {
	switch {
	case stdin == probeScript:
		out := map[string]string{"other": "kind=other\n", "rescue": "kind=rescue\n", "debian": "kind=ours\n", "pve-kernel": "kind=ours\npve=1\n", "pve": "kind=ours\nready=1\npve=1\n"}[s.system]
		return out + fmt.Sprintf("boot=%d\n", s.boots), nil
	case stdin == factsScript:
		return "arch=x86_64\n" + s.kvm + "uefi=1\nram=64200\ncores=12\nimage=/root/images/Debian-1200-bookworm-amd64-base.tar.gz\nimage=/root/images/Debian-1301-trixie-amd64-base.tar.gz\ndisks=" + disksJSON + "\n", nil
	case strings.Contains(command, `cat > "$n.new"`):
		name := command[strings.Index(command, "n=")+2 : strings.Index(command, "\ncat")]
		s.jobs = append(s.jobs, name)
		s.scripts = append(s.scripts, stdin)
		if strings.HasPrefix(name, "installimage") {
			s.configs = stdin
		}
		return "started\n", nil
	case strings.Contains(command, "@@JOB"):
		if s.dropPolls > 0 {
			s.dropPolls--
			return "", errors.New("connection reset")
		}
		job := s.jobs[len(s.jobs)-1]
		if s.failJob != "" && strings.HasPrefix(job, s.failJob) {
			return "E: broken\n\n@@JOB rc=100 alive=0\n", nil
		}
		log := "working\n"
		switch {
		case strings.HasPrefix(job, "installimage"):
			s.installed = true
			log += "PK_HOSTKEY ssh-ed25519 AAAAnewkey\nPK_POST_OK\n"
		case strings.HasPrefix(job, "pve-kernel"):
			s.installed = true
		case strings.HasPrefix(job, "private-net"):
			log += "PK_HOSTKEY ssh-ed25519 AAAAnewkey\nPK_PUBKEY ssh-rsa AAAAroot\n"
		default:
			s.system = "pve"
		}
		return log + "\n@@JOB rc=0 alive=0\n", nil
	case strings.Contains(command, "reboot"):
		s.boots++
		if s.installed {
			s.system = map[string]string{"rescue": "debian", "debian": "pve-kernel"}[s.system]
		}
		s.installed = false
		return "", errors.New("connection closed")
	case stdin == hostScript:
		return "node=" + s.node + "\nram=64200\ncores=8\npool=380\npin=" + strings.Repeat("cd", 32) + "\n", nil
	case strings.Contains(stdin, "pveum user token add"):
		return "node=" + cmp.Or(s.node, "pve") + "\nram=64200\ncores=12\npool=380\npin=" + strings.Repeat("ab", 32) + "\n" + `{"full-tokenid":"x","value":"super-secret"}`, nil
	}
	return "", fmt.Errorf("unexpected command %q", command)
}

func newProvisioner(t *testing.T, s *fakeServer) (*fakeRobot, *Provisioner, *strings.Builder) {
	t.Helper()
	f, o := startRobot(t)
	f.onReset = func() {
		if f.rescueOn {
			s.system = "rescue"
		}
		s.boots++
	}
	if s.kvm == "" {
		s.kvm = "kvm=1\n"
	}
	var log strings.Builder
	return f, &Provisioner{
		Client: o.Client, Remote: s, PublicKey: testKey,
		Log:  func(l string) { log.WriteString(l + "\n") },
		Wait: func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
	}, &log
}

func TestProvisionFromScratch(t *testing.T) {
	s := &fakeServer{system: "other", dropPolls: 2}
	f, p, log := newProvisioner(t, s)
	f.rescueOn = true // somebody activated it earlier, with another key
	f.hostKeys = `{"key":{"fingerprint":"C1:E4:08:73:DD:F7:E9:D1:94:AB:E9:0F:28:B2:D2:ED"}}`
	h, err := p.Run(context.Background(), Request{Server: 7, Confirm: "192.0.2.7", Cluster: "lab"})
	if err != nil {
		t.Fatalf("%v\n%s", err, log)
	}
	if h.TokenID != "root@pam!proxkube-lab" || h.TokenSecret != "super-secret" || h.Node != "pve" || h.PoolGB != 380 || h.IP != "192.0.2.7" {
		t.Errorf("host = %+v", h)
	}
	if s.pinned != "ssh-ed25519 AAAAnewkey" {
		t.Errorf("pinned key = %q", s.pinned)
	}
	if len(s.jobs) != 4 || f.count("DELETE /boot") != 1 || f.count("POST /reset") != 1 {
		t.Errorf("jobs = %v, calls = %v", s.jobs, f.calls)
	}
	for _, secret := range []string{"super-secret", "geheim", "PK_"} {
		if strings.Contains(log.String(), secret) {
			t.Errorf("log contains %q", secret)
		}
	}
	for _, want := range []string{"DRIVE1 /dev/nvme0n1\nDRIVE2 /dev/nvme1n1\nSWRAID 1\nSWRAIDLEVEL 1\n", "PART /boot/efi esp 256M", "IMAGE /root/images/Debian-1301-trixie-amd64-base.tar.gz\n", "AAAAC3NzaC1lZDI1NTE5AAAAItest"} {
		if !strings.Contains(s.configs, want) {
			t.Errorf("install script lacks %q", want)
		}
	}
	// installimage swallows the output of its own post-install step (-x)
	if strings.Contains(s.configs, " -x /root") || !strings.Contains(s.configs, "chroot target /bin/bash") {
		t.Error("the new system must be finished by our own script")
	}
	if strings.Contains(s.configs, "/dev/sda") || strings.Contains(s.configs, "@@") {
		t.Error("the unused disk or a placeholder is in the install script")
	}
}

func TestProvisionEvents(t *testing.T) {
	_, p, _ := newProvisioner(t, &fakeServer{system: "other"})
	var events []string
	p.Emit = func(e Event) {
		events = append(events, e.ID)
		if e.ID == "facts" && (e.Threads != 12 || e.RAMGB != 63 || len(e.Disks) != 2) {
			t.Errorf("facts = %+v", e)
		}
	}
	if _, err := p.Run(context.Background(), Request{Server: 7, Confirm: "192.0.2.7", Cluster: "lab"}); err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(events, " "), "check up rescue reboot up hardware facts debian reboot up kernel reboot up proxmox token"; got != want {
		t.Errorf("events:\n got %s\nwant %s", got, want)
	}
}

func TestProvisionNeverErasesWithoutConsent(t *testing.T) {
	for _, confirm := range []string{"", "192.0.2.8", "box"} {
		s := &fakeServer{system: "other"}
		f, p, _ := newProvisioner(t, s)
		if _, err := p.Run(context.Background(), Request{Server: 7, Confirm: confirm, Cluster: "lab"}); !errors.Is(err, ErrNeedsConfirmation) {
			t.Errorf("confirm %q: err = %v", confirm, err)
		}
		if len(s.jobs) != 0 || f.count("POST /") != 0 {
			t.Errorf("confirm %q: server was touched", confirm)
		}
	}
}

func TestProvisionStopsBeforeErasing(t *testing.T) {
	t.Run("no virtualization", func(t *testing.T) {
		s := &fakeServer{system: "rescue", kvm: "x=1\n"}
		_, p, _ := newProvisioner(t, s)
		if _, err := p.Run(context.Background(), Request{Server: 7, Fresh: true, Cluster: "lab"}); err == nil || len(s.jobs) != 0 {
			t.Errorf("err = %v, jobs = %v", err, s.jobs)
		}
	})
	t.Run("new server the user has already installed", func(t *testing.T) {
		s := &fakeServer{system: "other"}
		f, p, _ := newProvisioner(t, s)
		if _, err := p.Run(context.Background(), Request{Server: 7, Fresh: true, Cluster: "lab"}); !errors.Is(err, ErrNeedsConfirmation) || f.count("POST /") != 0 {
			t.Errorf("err = %v, calls = %v", err, f.calls)
		}
	})
	t.Run("foreign host key", func(t *testing.T) {
		s := &fakeServer{system: "other"}
		f, p, _ := newProvisioner(t, s)
		f.hostKeys = `"00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00"`
		if _, err := p.Run(context.Background(), Request{Server: 7, Confirm: "192.0.2.7", Cluster: "lab"}); err == nil || len(s.jobs) != 0 {
			t.Errorf("err = %v, jobs = %v", err, s.jobs)
		}
	})
}

// A second run continues where the first one stopped and erases nothing.
func TestProvisionResumes(t *testing.T) {
	s := &fakeServer{system: "rescue", failJob: "pve-kernel"}
	f, p, _ := newProvisioner(t, s)
	if _, err := p.Run(context.Background(), Request{Server: 7, Fresh: true, Cluster: "lab"}); err == nil {
		t.Fatal("broken job went unnoticed")
	}
	s.failJob, s.jobs = "", nil
	if _, err := p.Run(context.Background(), Request{Server: 7, Cluster: "lab"}); err != nil {
		t.Fatal(err)
	}
	if len(s.jobs) != 3 || f.count("POST /reset") != 0 {
		t.Errorf("jobs = %v", s.jobs)
	}
	s.jobs = nil
	if _, err := p.Run(context.Background(), Request{Server: 7, Cluster: "lab"}); err != nil || len(s.jobs) != 1 || !strings.HasPrefix(s.jobs[0], "tune-") {
		t.Errorf("finished server: err = %v, jobs = %v", err, s.jobs)
	}
}

// localShell runs the real job wrapper on this machine, in a directory of its own.
type localShell struct {
	fakeServer
	dir string
}

func (l *localShell) Run(ctx context.Context, command, stdin string) (string, error) {
	cmd := exec.CommandContext(ctx, "bash", "-c", strings.ReplaceAll(command, "/root/.proxkube", l.dir))
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.Output()
	return string(out), err
}

func TestJobWrapper(t *testing.T) {
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("needs Linux")
	}
	var log strings.Builder
	p := &Provisioner{Remote: &localShell{dir: t.TempDir()}, Log: func(s string) { log.WriteString(s + "\n") },
		Wait: func(ctx context.Context, _ time.Duration) error { time.Sleep(100 * time.Millisecond); return ctx.Err() }}
	ctx := context.Background()

	body := "echo run >> count; echo ümlaut; sleep 2; printf '10%%\\r100%%\\n'; echo PK_HOSTKEY x; cat count | wc -l"
	for range 2 { // the second call finds the finished job
		out, err := p.runJob(ctx, "demo", body, time.Minute)
		if err != nil || !strings.Contains(out, "PK_HOSTKEY x\n1\n") {
			t.Fatalf("out = %q, err = %v", out, err)
		}
	}
	if got := log.String(); !strings.Contains(got, "    ümlaut\n    100%\n    1\n") || strings.Contains(got, "PK_") {
		t.Errorf("log = %q", got)
	}
	if _, err := p.runJob(ctx, "bad", "echo oops; exit 3", time.Minute); err == nil || !strings.Contains(err.Error(), "exit code 3") {
		t.Errorf("err = %v", err)
	}
	// A failed job runs again.
	if _, err := p.runJob(ctx, "flaky", "[ -e flag ] || { touch flag; exit 1; }", time.Minute); err == nil {
		t.Error("first run should fail")
	}
	if _, err := p.runJob(ctx, "flaky", "[ -e flag ] || { touch flag; exit 1; }", time.Minute); err != nil {
		t.Errorf("second run: %v", err)
	}
}

func TestPickDisks(t *testing.T) {
	ssd := func(n string, gb int64) Disk { return Disk{Name: n, Size: gb * 1e9, Type: "disk"} }
	hdd := func(n string, gb int64) Disk { return Disk{Name: n, Size: gb * 1e9, Type: "disk", Rotational: true} }
	for _, c := range []struct {
		name  string
		disks []Disk
		want  string
		raid  int
	}{
		{"pair", []Disk{ssd("b", 512), ssd("a", 512)}, "a b", 1},
		{"ssd before big hdd", []Disk{hdd("c", 4000), hdd("d", 4000), ssd("a", 512), ssd("b", 512)}, "a b", 1},
		{"mirrored before single", []Disk{ssd("a", 2000), ssd("b", 512), ssd("c", 512)}, "b c", 1},
		{"four", []Disk{hdd("a", 4000), hdd("b", 4000), hdd("c", 4000), hdd("d", 4000)}, "a b c d", 10},
		{"five", []Disk{hdd("a", 4000), hdd("b", 4000), hdd("c", 4000), hdd("d", 4000), hdd("e", 4000)}, "a b c d", 10},
		{"three", []Disk{hdd("a", 4000), hdd("b", 4000), hdd("c", 4000)}, "a b c", 5},
		{"single", []Disk{ssd("a", 512), {Name: "usb", Size: 1e12, Type: "disk", Transport: "usb"}}, "a", -1},
	} {
		use, _, err := pickDisks(c.disks)
		names := ""
		for _, d := range use {
			names += " " + d.Name
		}
		if err != nil || strings.TrimSpace(names) != c.want || raidLevel(len(use)) != c.raid {
			t.Errorf("%s: %q raid %d, %v", c.name, names, raidLevel(len(use)), err)
		}
	}
	if _, _, err := pickDisks(nil); err == nil {
		t.Error("no error without disks")
	}
}

func TestPlanSizesFitsTheMachine(t *testing.T) {
	for _, ramGB := range []int{16, 32, 64, 128, 256} {
		s := PlanSizes(ramGB*1000, 12, 380)
		if total := s.CPMemory + s.Workers*s.WorkerMemory; total > ramGB*1000-2048 || s.WorkerMemory < 4096 {
			t.Errorf("%d GB: %+v", ramGB, s)
		}
		if s.WorkerDiskGB*s.Workers+60 > 380 {
			t.Errorf("%d GB: disks do not fit: %+v", ramGB, s)
		}
	}
}

// On a mirrored /boot the boot loader belongs on every disk. lsblk draws a tree
// unless told otherwise, and its lines hide all disks but the last.
func TestBootLoaderGoesOnEveryDisk(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("needs bash")
	}
	fake := `APT=true
findmnt() { echo /dev/md0; }
debconf-set-selections() { cat >/dev/null; }
update-grub() { :; }
grub-install() { echo "INSTALLED $1"; }
lsblk() {
  case "$1" in
  *l*) printf '/dev/md0 raid1\n/dev/sda2 part\n/dev/sda disk\n/dev/sdb2 part\n/dev/sdb disk\n' ;;
  *) printf '/dev/md0 raid1\n├─/dev/sda2 part\n│ └─/dev/sda disk\n└─/dev/sdb2 part\n  └─/dev/sdb disk\n' ;;
  esac
}
`
	body := strings.Replace(script("fix-boot", nil), "/sys/firmware/efi", "/nonexistent", 1)
	out, err := exec.Command("bash", "-c", fake+body+"fix_boot").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "INSTALLED /dev/sda\n") || !strings.Contains(string(out), "INSTALLED /dev/sdb\n") {
		t.Errorf("%v\n%s", err, out)
	}
}
