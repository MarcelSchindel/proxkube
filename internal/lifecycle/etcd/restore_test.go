package etcd

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

// Stand-ins for the tools on a control plane. A container runs as long as its
// manifest is there; the data is one file. "broken" keeps etcd from starting
// on new data.
const fakeCtr = `#!/bin/bash
R=$PROXKUBE_ROOT
[ ! -f "$R/nocontainerd" ] || exit 1
[ "$1 $2" = "-n k8s.io" ] || exit 1
shift 2
bad() { [ -f "$R/broken" ] && grep -q "^restored" "$R/var/lib/etcd/member/snap/db"; }
case "$1 $2" in
"containers ls") echo "$4" | sed 's/.*container.name"==\([a-z-]*\),.*/\1/' ;;
"tasks ls")
  echo "TASK PID STATUS"
  for p in etcd kube-apiserver kube-controller-manager kube-scheduler; do
    if [ -f "$R/etc/kubernetes/manifests/$p.yaml" ]; then echo "$p 1 RUNNING"; else echo "$p 1 STOPPED"; fi
  done ;;
"tasks exec") case "$*" in
  *"snapshot save"*) [ ! -f "$R/nosave" ] || { echo "etcd says no" >&2; exit 1; }; cp "$R/var/lib/etcd/member/snap/db" "${!#}" ;;
  *"member list"*) cat "$R/members" ;;
  *"endpoint health"*) ! bad ;;
  esac ;;
"run "*)
  src=$(echo "$*" | sed 's/.*src=\([^,]*\),.*/\1/')
  while [ "$1" != etcdutl ]; do shift; done
  [[ "$*" != *--help* ]] || { echo "--bump-revision"; exit 0; }
  [ ! -f "$R/norestore" ] || { echo "boom"; exit 1; }
  snap=$src${4#/hostlib}; new=$src${6#/hostlib}
  mkdir -p "$new/member/snap"
  { echo "restored $*"; cat "$snap"; } > "$new/member/snap/db" ;;
*) exit 1 ;;
esac
`

type lab struct {
	t     *testing.T
	nodes map[string]string // address → root directory
	cfg   core.Config
	log   []string
}

func newLab(t *testing.T, n int) *lab {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the scripts run on Linux nodes")
	}
	l := &lab{t: t, nodes: map[string]string{}, cfg: core.Config{CPCount: n, CPIPStart: "10.0.0.1"}}
	bin := t.TempDir()
	put(t, filepath.Join(bin, "ctr"), fakeCtr)
	put(t, filepath.Join(bin, "sudo"), "#!/bin/bash\nexec \"$@\"\n")
	for i, ip := range ControlPlanes(l.cfg) {
		root := t.TempDir()
		l.nodes[ip] = root
		for _, p := range []string{"kube-apiserver", "kube-controller-manager", "kube-scheduler"} {
			put(t, filepath.Join(root, "etc/kubernetes/manifests", p+".yaml"), "x")
		}
		name := "cp-" + string(rune('1'+i))
		put(t, filepath.Join(root, "etc/kubernetes/manifests/etcd.yaml"),
			"  - command:\n    - etcd\n    - --initial-advertise-peer-urls=https://"+ip+":2380\n    - --name="+name+"\n    image: registry.k8s.io/etcd:3.7.3-0\n")
		put(t, filepath.Join(root, "var/lib/etcd/member/snap/db"), "live\n")
		put(t, filepath.Join(root, "members"), strings.Repeat("member\n", n))
		put(t, filepath.Join(root, "usr/local/bin/keep"), "")
	}
	oldVM, oldPipe, oldWait := vm, pipe, waitAPI
	t.Cleanup(func() { vm, pipe, waitAPI = oldVM, oldPipe, oldWait })
	command := func(ip, cmd string) *exec.Cmd {
		root := l.nodes[ip]
		for _, d := range []string{"/var/lib/", "/usr/local/bin/", "/etc/kubernetes/"} {
			cmd = strings.ReplaceAll(cmd, d, root+d)
		}
		c := exec.Command("bash", "-c", cmd)
		c.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "PROXKUBE_ROOT="+root, "PROXKUBE_WAIT=1", "HOME="+root)
		return c
	}
	vm = func(_ core.Config, ip, cmd string) (string, error) {
		out, err := command(ip, cmd).CombinedOutput()
		return string(out), err
	}
	pipe = func(_ core.Config, from, fromCmd, to, toCmd string) error {
		data, err := command(from, fromCmd).Output()
		if err != nil {
			return err
		}
		c := command(to, toCmd)
		c.Stdin = strings.NewReader(string(data))
		return c.Run()
	}
	waitAPI = func(core.Config) error { return nil }
	return l
}

func put(t *testing.T, file, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

func (l *lab) say(s string) { l.log = append(l.log, s) }

func (l *lab) db(ip string) string {
	b, err := os.ReadFile(filepath.Join(l.nodes[ip], "var/lib/etcd/member/snap/db"))
	if err != nil {
		l.t.Fatal(err)
	}
	return string(b)
}

// snapshot takes one, then changes the live data.
func (l *lab) snapshot() string {
	l.t.Helper()
	if err := CreateSnapshot(l.cfg, l.say); err != nil {
		l.t.Fatal(err)
	}
	data, err := GatherSnapshots(l.cfg)
	if err != nil || len(data.Snapshots) != 1 {
		l.t.Fatalf("snapshots = %+v, %v", data, err)
	}
	for ip, root := range l.nodes {
		put(l.t, filepath.Join(root, "var/lib/etcd/member/snap/db"), "later "+ip+"\n")
	}
	return data.Snapshots[0].Name
}

// running checks that every control plane has its manifests back and that
// nothing of the restore is left behind.
func (l *lab) running() {
	l.t.Helper()
	for ip, root := range l.nodes {
		if m, _ := filepath.Glob(filepath.Join(root, "etc/kubernetes/manifests/*.yaml")); len(m) != 4 {
			l.t.Errorf("%s: manifests = %v", ip, m)
		}
		for _, p := range []string{"etc/kubernetes/proxkube-restore-*", "var/lib/proxkube-restore-*", "var/lib/etcd-new-*"} {
			if left, _ := filepath.Glob(filepath.Join(root, p)); len(left) != 0 {
				l.t.Errorf("%s: left behind %v", ip, left)
			}
		}
	}
}

func (l *lab) unchanged() {
	l.t.Helper()
	l.running()
	for ip := range l.nodes {
		if l.db(ip) != "later "+ip+"\n" {
			l.t.Errorf("%s: data = %q", ip, l.db(ip))
		}
	}
}

func TestRestoreOnAllControlPlanes(t *testing.T) {
	for _, n := range []int{1, 3} {
		l := newLab(t, n)
		name := l.snapshot()
		if err := RestoreSnapshot(l.cfg, name, l.say); err != nil {
			t.Fatalf("%v\n%s", err, strings.Join(l.log, "\n"))
		}
		l.running()
		all := "cp-1=https://10.0.0.1:2380"
		if n == 3 {
			all += ",cp-2=https://10.0.0.2:2380,cp-3=https://10.0.0.3:2380"
		}
		for i, ip := range ControlPlanes(l.cfg) {
			db := l.db(ip)
			for _, want := range []string{"live\n", "--name cp-" + string(rune('1'+i)) + " ", "--initial-cluster " + all + " ", "--bump-revision 1000000000 --mark-compacted"} {
				if !strings.Contains(db, want) {
					t.Errorf("%s: %q is missing in %q", ip, want, db)
				}
			}
		}
	}
}

func TestRestoreFailures(t *testing.T) {
	for name, c := range map[string]struct{ file, content, want string }{
		"cannot prepare":       {"norestore", "", "nothing was changed"},
		"etcd does not start":  {"broken", "", "back in the state before"},
		"an external member":   {"members", "a\nb\nc\nd\n", "only reaches 3"},
		"containerd is silent": {"nocontainerd", "", "containerd does not answer"},
		"another manifest":     {"etc/kubernetes/manifests/etcd.yaml", "image: x\n", "no etcd member"},
		"left by another tool": {"etc/kubernetes/proxkube-restore-1", "file, not a folder", ""},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, 3)
			snap := l.snapshot()
			put(t, filepath.Join(l.nodes["10.0.0.2"], c.file), c.content)
			err := RestoreSnapshot(l.cfg, snap, l.say)
			if c.want == "" {
				if err != nil {
					t.Error(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error = %v\n%s", err, strings.Join(l.log, "\n"))
			}
			l.unchanged()
		})
	}
}

// This computer went away in the middle: the next restore first goes back.
func TestInterruptedRestoreIsUndone(t *testing.T) {
	l := newLab(t, 3)
	snap := l.snapshot()
	whole := vm
	vm = func(cfg core.Config, ip, cmd string) (string, error) {
		if strings.Contains(cmd, " start-etcd ") || strings.Contains(cmd, " undo ") {
			return "connection lost", os.ErrDeadlineExceeded
		}
		return whole(cfg, ip, cmd)
	}
	if err := RestoreSnapshot(l.cfg, snap, l.say); err == nil || !strings.Contains(err.Error(), "going back failed too") {
		t.Fatalf("error = %v", err)
	}
	vm = whole
	put(t, filepath.Join(l.nodes["10.0.0.3"], "norestore"), "")
	if err := RestoreSnapshot(l.cfg, snap, l.say); err == nil || !strings.Contains(err.Error(), "nothing was changed") {
		t.Fatalf("error = %v", err)
	}
	l.unchanged()
}

func TestCopiesOnAllControlPlanes(t *testing.T) {
	l := newLab(t, 3)
	put(t, filepath.Join(l.nodes["10.0.0.1"], "nosave"), "")
	name := l.snapshot()
	data, _ := GatherSnapshots(l.cfg)
	if on := strings.Join(data.Snapshots[0].On, " "); on != "10.0.0.2 10.0.0.3" {
		t.Errorf("copies on %s", on)
	}
	if !strings.Contains(strings.Join(l.log, "\n"), "10.0.0.1: no copy: etcd says no") {
		t.Errorf("log = %v", l.log)
	}
	if err := DeleteSnapshot(l.cfg, "../"+name); err == nil {
		t.Error("a path was accepted")
	}
	if err := DeleteSnapshot(l.cfg, name); err != nil {
		t.Fatal(err)
	}
	if data, _ := GatherSnapshots(l.cfg); len(data.Snapshots) != 0 {
		t.Errorf("still there: %+v", data.Snapshots)
	}
	for _, root := range l.nodes {
		put(t, filepath.Join(root, "nosave"), "")
	}
	if err := CreateSnapshot(l.cfg, l.say); err == nil {
		t.Error("no copy at all is no success")
	}
}

func TestSaveKeepsTheNewest(t *testing.T) {
	l := newLab(t, 1)
	dir := filepath.Join(l.nodes["10.0.0.1"], "var/lib/etcd-backups")
	for _, f := range []string{"etcd-snap-20260101-000000.db", "etcd-snap-20260102-000000.db", "mine.db"} {
		put(t, filepath.Join(dir, f), "x")
		if err := exec.Command("touch", "-d", "2026-01-01", filepath.Join(dir, f)).Run(); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := vm(l.cfg, "10.0.0.1", upload(SaveScript, SaveScriptPath)+" && "+SaveScriptPath+" /var/lib/etcd-backups 1"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	left, _ := filepath.Glob(filepath.Join(dir, "*.db"))
	if len(left) != 2 || filepath.Base(left[1]) != "mine.db" || strings.Contains(left[0], "202601") {
		t.Errorf("left = %v", left)
	}
}
