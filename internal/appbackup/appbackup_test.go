package appbackup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

// world is a cluster with one app, a database and a web server, and a restic
// that only remembers what it was told.
type world struct {
	t      *testing.T
	r      *Runner
	c      *fake.Clientset
	log    []string
	snaps  []snapshot
	fail   string // jobs whose arguments contain this fail
	revive bool   // something starts the app again
}

func newWorld(t *testing.T) *world {
	w := &world{t: t}
	dep := func(name string) *appsv1.Deployment {
		return &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "shop"}, Spec: appsv1.DeploymentSpec{Replicas: ptr(int32(1)), Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{
			Containers: []corev1.Container{{Name: name, Image: name + ":1"}},
			Volumes:    []corev1.Volume{{Name: "d", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "shop-" + name}}}}}}},
			Status: appsv1.DeploymentStatus{ReadyReplicas: 1, UpdatedReplicas: 1}}
	}
	pod := func(name string) *corev1.Pod {
		return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "shop"}, Spec: corev1.PodSpec{NodeName: "w1", Volumes: dep(name).Spec.Template.Spec.Volumes}, Status: corev1.PodStatus{Phase: corev1.PodRunning}}
	}
	pvc := func(name string) *corev1.PersistentVolumeClaim {
		return &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "shop-" + name, Namespace: "shop"}}
	}
	cache := dep("cache") // stores nothing and is left alone
	cache.Spec.Template.Spec.Volumes = nil
	w.c = fake.NewClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "shop"}}, dep("db"), dep("web"), cache, pod("db"), pod("web"), pvc("db"), pvc("web"),
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "shop-secrets", Namespace: "shop"}, Type: corev1.SecretTypeOpaque, Data: map[string][]byte{"DB_PASSWORD": []byte("now")}})
	w.c.PrependReactor("patch", "deployments", func(a k8stesting.Action) (bool, runtime.Object, error) {
		p := a.(k8stesting.PatchAction)
		var body struct {
			Spec *struct{ Replicas int32 } `json:"spec"`
		}
		_ = json.Unmarshal(p.GetPatch(), &body)
		if body.Spec == nil {
			return false, nil, nil
		}
		w.log = append(w.log, fmt.Sprintf("scale %s %d", p.GetName(), body.Spec.Replicas))
		pods := corev1.SchemeGroupVersion.WithResource("pods")
		_ = w.c.Tracker().Delete(pods, "shop", p.GetName())
		if body.Spec.Replicas > 0 || w.revive {
			_ = w.c.Tracker().Add(pod(p.GetName()))
		}
		return false, nil, nil
	})
	w.c.PrependReactor("create", "jobs", func(a k8stesting.Action) (bool, runtime.Object, error) {
		j := a.(k8stesting.CreateAction).GetObject().(*batchv1.Job)
		args := j.Spec.Template.Spec.Containers[0].Args
		all := strings.Join(args, " ")
		cond := batchv1.JobCondition{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}
		claim := j.Spec.Template.Spec.Volumes[0].PersistentVolumeClaim.ClaimName
		if w.fail != "" && strings.Contains(claim+" "+all, w.fail) {
			cond = batchv1.JobCondition{Type: batchv1.JobFailed, Status: corev1.ConditionTrue, Message: "disk full"}
		} else if args[1] == "backup" {
			s := snapshot{ID: fmt.Sprintf("id%d", len(w.snaps)), Time: time.Unix(int64(len(w.snaps)), 0)}
			for i, x := range args {
				if x == "--tag" {
					s.Tags = append(s.Tags, args[i+1])
				}
			}
			w.snaps = append(w.snaps, s)
		}
		what := args[1]
		if slices.Contains(args, tagLive) {
			what = "live"
			if j.Spec.Template.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution == nil {
				t.Error("the live copy is not bound to the node of the app")
			}
		}
		w.log = append(w.log, what+" "+claim)
		j.Status.Conditions = []batchv1.JobCondition{cond}
		return false, nil, nil
	})
	n := 0
	w.r = &Runner{Client: w.c, Poll: time.Millisecond, Say: t.Logf, Settings: Settings{Image: "x", Apps: []string{"shop"}, Daily: 7, Target: Target{Kind: SFTP}},
		Creds: map[string][]byte{"RESTIC_PASSWORD": []byte("p"), settingsKey: []byte("{}")},
		Now:   func() time.Time { n++; return time.Date(2027, 1, 1, 0, 0, n, 0, time.UTC) },
		Restic: func(_ context.Context, args ...string) ([]byte, error) {
			switch args[0] {
			case "snapshots":
				return json.Marshal(w.snaps)
			case "dump":
				return json.Marshal(meta{App: "shop", Secrets: map[string]map[string][]byte{"shop-secrets": {"DB_PASSWORD": []byte("then")}}})
			}
			return nil, nil
		}}
	return w
}

func (w *world) replicas() string {
	out := ""
	l, _ := w.c.AppsV1().Deployments("shop").List(context.Background(), metav1.ListOptions{})
	for _, d := range l.Items {
		out += fmt.Sprintf("%s=%d ", d.Name, *d.Spec.Replicas)
		if d.Annotations[replicasKept] != "" {
			out += "(kept) "
		}
	}
	return strings.TrimSpace(out)
}

const running = "cache=1 db=1 web=1"

func (w *world) order(want ...string) {
	w.t.Helper()
	if !slices.Equal(w.log, want) {
		w.t.Errorf("order:\n got %q\nwant %q", w.log, want)
	}
	w.log = nil
}

func TestBackupStopsTheAppOnlyForTheRest(t *testing.T) {
	w := newWorld(t)
	if err := w.r.Run(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	w.order("live shop-db", "live shop-web", "scale db 0", "scale web 0", "backup shop-db", "backup shop-web", "scale db 1", "scale web 1")
	if w.replicas() != running {
		t.Error(w.replicas())
	}
	res, err := ReadResult(t.Context(), w.c)
	if err != nil || !res.Apps["shop"].OK || res.Ended.IsZero() {
		t.Errorf("%+v %v", res, err)
	}
	if l, _ := w.c.CoreV1().Secrets("shop").List(t.Context(), metav1.ListOptions{}); len(l.Items) != 1 {
		t.Error("the password of the backup stays in the namespace of the app")
	}
	if l, _ := w.c.BatchV1().Jobs("shop").List(t.Context(), metav1.ListOptions{}); len(l.Items) != 0 {
		t.Error("jobs are left")
	}
}

// The volumes of Vaultwarden and Uptime Kuma may be open in one pod only. A copy
// next to the running app would wait for ever.
func TestVolumeForOnePod(t *testing.T) {
	w := newWorld(t)
	c, err := w.c.CoreV1().PersistentVolumeClaims("shop").Get(t.Context(), "shop-web", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	c.Spec.AccessModes = []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOncePod}
	if _, err := w.c.CoreV1().PersistentVolumeClaims("shop").Update(t.Context(), c, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := w.r.Run(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	w.order("live shop-db", "scale db 0", "scale web 0", "backup shop-db", "backup shop-web", "scale db 1", "scale web 1")
}

// A copy that finds no node must not keep the app off for hours.
func TestCopyWithoutANode(t *testing.T) {
	w := newWorld(t)
	w.c.PrependReactor("create", "jobs", func(a k8stesting.Action) (bool, runtime.Object, error) {
		j := a.(k8stesting.CreateAction).GetObject().(*batchv1.Job)
		_ = w.c.Tracker().Add(&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: j.Name, Namespace: "shop", Labels: map[string]string{ours: "true", "batch.kubernetes.io/job-name": j.Name}},
			Status: corev1.PodStatus{Phase: corev1.PodPending, Conditions: []corev1.PodCondition{{Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Message: "0/3 nodes"}}}})
		return true, j, w.c.Tracker().Add(j)
	})
	err := w.r.Run(t.Context(), nil)
	res, _ := ReadResult(t.Context(), w.c)
	if err == nil || !strings.Contains(res.Apps["shop"].Error, "0/3 nodes") {
		t.Errorf("%v %+v", err, res)
	}
	w.order("scale db 0", "scale web 0", "scale db 1", "scale web 1")
	if w.replicas() != running {
		t.Error(w.replicas())
	}
}

func TestAppRunsAgainAfterAFailure(t *testing.T) {
	w := newWorld(t)
	w.fail = "--tag volume:shop-web --tag run"
	w.r.Restic = func(r Restic) Restic { return r }(w.r.Restic)
	if err := w.r.Run(t.Context(), nil); err == nil {
		t.Fatal("no error")
	}
	if w.replicas() != running {
		t.Error(w.replicas())
	}
	res, _ := ReadResult(t.Context(), w.c)
	if got := res.Failed(); !slices.Equal(got, []string{"shop"}) || !strings.Contains(res.Apps["shop"].Error, "disk full") {
		t.Errorf("%+v", res)
	}
}

// A run that was killed has left the app stopped.
func TestCrashIsHealed(t *testing.T) {
	w := newWorld(t)
	if err := w.r.stop(t.Context(), "shop"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(w.replicas(), "db=0 (kept)") {
		t.Fatal(w.replicas())
	}
	w.log = nil
	w.fail = "backup" // even if the backup itself does not work now
	_ = w.r.Run(t.Context(), nil)
	if w.replicas() != running {
		t.Error(w.replicas())
	}
}

func TestSomethingStartsTheAppAgain(t *testing.T) {
	w := newWorld(t)
	quiet := true
	w.c.PrependReactor("create", "jobs", func(a k8stesting.Action) (bool, runtime.Object, error) {
		args := a.(k8stesting.CreateAction).GetObject().(*batchv1.Job).Spec.Template.Spec.Containers[0].Args
		if quiet && args[1] == "backup" && !slices.Contains(args, tagLive) { // Argo CD
			quiet = false
			_ = w.c.Tracker().Add(&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "db2", Namespace: "shop"}, Spec: corev1.PodSpec{Volumes: []corev1.Volume{{VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "shop-db"}}}}}})
		}
		return false, nil, nil
	})
	if _, err := w.r.Backup(t.Context(), "shop", "r", ""); err == nil || !strings.Contains(err.Error(), "started the app again") {
		t.Error(err)
	}
}

func TestRestore(t *testing.T) {
	w := newWorld(t)
	if _, err := w.r.Backup(t.Context(), "shop", "one", ""); err != nil {
		t.Fatal(err)
	}
	w.log = nil
	if err := w.r.Restore(t.Context(), "shop", "", true); err != nil {
		t.Fatal(err)
	}
	if got := w.log[len(w.log)-6:]; !slices.Equal(got, []string{"scale db 0", "scale web 0", "restore shop-db", "restore shop-web", "scale db 1", "scale web 1"}) {
		t.Errorf("%q", got)
	}
	s, _ := w.c.CoreV1().Secrets("shop").Get(t.Context(), "shop-secrets", metav1.GetOptions{})
	if string(s.Data["DB_PASSWORD"]) != "then" {
		t.Error("the database does not get its old password")
	}
	list, _ := List(t.Context(), w.r.Restic, "shop")
	if len(list) != 2 || list[0].Before != "restore" {
		t.Errorf("the state from before is not saved: %+v", list)
	}
	if newest(w.snaps) != "one" {
		t.Error("the state from before would be taken for the newest backup")
	}
}

func TestRestoreThatFailsGoesBack(t *testing.T) {
	w := newWorld(t)
	if _, err := w.r.Backup(t.Context(), "shop", "one", ""); err != nil {
		t.Fatal(err)
	}
	w.fail = "shop-web restore"
	w.c.PrependReactor("create", "jobs", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if strings.Contains(w.log[len(w.log)-1], "restore shop-web") {
			w.fail = "" // the way back works
		}
		return false, nil, nil
	})
	w.fail = "shop-web volume restore"
	err := w.r.Restore(t.Context(), "shop", "one", true)
	if err == nil || !strings.Contains(err.Error(), "data from before again") {
		t.Fatal(err)
	}
	if w.replicas() != running {
		t.Error(w.replicas())
	}
}

// Without a way back the app must not start with half of its data.
func TestHalfARestoreStaysOff(t *testing.T) {
	w := newWorld(t)
	if _, err := w.r.Backup(t.Context(), "shop", "one", ""); err != nil {
		t.Fatal(err)
	}
	w.fail = "shop-web volume restore"
	if err := w.r.Restore(t.Context(), "shop", "one", false); err == nil || !strings.Contains(err.Error(), "stays stopped") {
		t.Fatal(err)
	}
	off := "cache=1 db=0 (kept) web=0 (kept)"
	if w.replicas() != off {
		t.Error(w.replicas())
	}
	before := len(w.snaps)
	if err := w.r.Run(t.Context(), nil); err == nil || w.replicas() != off || len(w.snaps) != before {
		t.Error("the nightly backup started it, or saved it:", err, w.replicas())
	}
	w.fail = ""
	if err := w.r.Restore(t.Context(), "shop", "one", true); err != nil || w.replicas() != running {
		t.Error("another restore does not help:", err, w.replicas())
	}
}

func TestRestoreNeedsEveryVolume(t *testing.T) {
	w := newWorld(t)
	w.snaps = []snapshot{{ID: "a", Tags: []string{"app:shop", "volume:shop-db", "run:one"}}}
	if err := w.r.Restore(t.Context(), "shop", "one", true); err == nil || !strings.Contains(err.Error(), "nothing was changed") || len(w.log) != 0 {
		t.Error(err, w.log)
	}
}

// In a whole Secret volume the file would be a link, and restic saves only that.
func TestPasswordsAreMountedAsAFile(t *testing.T) {
	w := newWorld(t)
	j := w.r.jobFor(&workspace{name: "n", app: "shop"}, volume{name: "v"}, false, []string{"backup"})
	for _, m := range j.Spec.Template.Spec.Containers[0].VolumeMounts {
		if m.Name == "meta" && m.SubPath == "" {
			t.Error("app.json is a link")
		}
	}
}

func TestOnlyTheSetupBeginsAnew(t *testing.T) {
	var calls []string
	none := func(_ context.Context, args ...string) ([]byte, error) {
		calls = append(calls, args[0])
		if args[0] == "init" {
			return nil, nil
		}
		return nil, resticExit{exitNoRepo, "x"}
	}
	if n, err := Prepare(t.Context(), none); err != nil || n != 0 || !slices.Contains(calls, "init") {
		t.Error(n, err, calls)
	}
	calls = nil
	w := newWorld(t)
	w.r.Restic = none
	if err := w.r.Run(t.Context(), nil); err == nil || slices.Contains(calls, "init") || len(w.log) != 0 {
		t.Error(err, calls, w.log)
	}
	if res, _ := ReadResult(t.Context(), w.c); res.Error == "" {
		t.Error("nobody hears about it")
	}
}

func TestFilesThatDisappear(t *testing.T) {
	gone := func(context.Context, ...string) ([]byte, error) { return nil, resticExit{exitIncomplete, "x"} }
	if err := Volume(t.Context(), gone, backupArgs("a", "v", "r", tagLive)); err != nil {
		t.Error("normal while the app runs:", err)
	}
	if err := Volume(t.Context(), gone, backupArgs("a", "v", "r", "")); err == nil {
		t.Error("not normal when it is stopped")
	}
}

func TestParseTarget(t *testing.T) {
	for _, c := range [][3]string{
		{NFS, "nas:/volume1/backup/", "/repo/proxkube-k"}, {NFS, "nas", ""}, {NFS, "nas:rel", ""},
		{SFTP, "me@10.0.0.5:/b", "sftp://me@10.0.0.5:22//b/proxkube-k"}, {SFTP, "me@h:2222/b", "sftp://me@h:2222//b/proxkube-k"}, {SFTP, "h:/b", ""}, {SFTP, "me@h:99999/b", ""}, {SFTP, "me@h:/b;reboot", ""},
		{S3, "https://s3.example.com/bucket/", "s3:https://s3.example.com/bucket/proxkube-k"}, {S3, "https://s3.example.com", ""}, {S3, "s3.example.com/b", ""}, {"ftp", "x", ""},
	} {
		got, err := ParseTarget(c[0], c[1], "k")
		if got.Repo != c[2] || (err == nil) != (c[2] != "") {
			t.Errorf("%s %s: %q %v", c[0], c[1], got.Repo, err)
		}
	}
}

func TestDisks(t *testing.T) {
	l := ParseDisks("pve1", "mounted /mnt/pve/nas nfs4 5 10 none\nmounted /mnt/my\\x20disk ext4 100 200 usb\noff /dev/sdc1 exfat 0 300 usb\nnoise\n")
	if len(l) != 3 || l[0].Path != "/mnt/my disk" || !l[0].USB || l[2].Mounted {
		t.Errorf("%+v", l)
	}
	if got := KnownHosts("10.0.0.5:2222", "ssh-ed25519 AAA\nrubbish\n"); got != "[10.0.0.5]:2222 ssh-ed25519 AAA\n" {
		t.Errorf("%q", got)
	}
	if s, err := Unpack(Pack("a\nb")); s != "a\nb" || err != nil {
		t.Error(s, err)
	}
}

func TestExplain(t *testing.T) {
	if s := explain(exitPassword, "x", nil); !strings.Contains(s, "password") {
		t.Error(s)
	}
	if s := explain(1, "", errors.New("exit 1")); s != "exit 1" {
		t.Error(s)
	}
}

func TestSetupAndRemove(t *testing.T) {
	w := newWorld(t)
	p := Plan{Settings: w.r.Settings, Password: "p", Schedule: "0 2 * * *"}
	for range 2 { // again is a change
		if err := Setup(t.Context(), w.c, p); err != nil {
			t.Fatal(err)
		}
	}
	if s, err := GetState(t.Context(), w.c); err != nil || !s.Set || s.On {
		t.Errorf("it runs before it was tried: %+v %v", s, err)
	}
	if err := Enable(t.Context(), w.c, true); err != nil {
		t.Fatal(err)
	}
	if err := SetApps(t.Context(), w.c, nil); err != nil {
		t.Fatal(err)
	}
	if l, _ := w.c.RbacV1().RoleBindings("shop").List(t.Context(), metav1.ListOptions{}); len(l.Items) != 0 {
		t.Error("it may still work in the namespace")
	}
	if err := Remove(t.Context(), w.c); err != nil {
		t.Error(err)
	}
}
