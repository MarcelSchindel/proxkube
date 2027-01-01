package appbackup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
)

// Runner does the work in the cluster.
type Runner struct {
	Client   kubernetes.Interface
	Restic   Restic
	Settings Settings
	Creds    map[string][]byte // the Secret with the target
	Say      func(string, ...any)
	Now      func() time.Time
	Poll     time.Duration
}

const (
	stopLimit  = 5 * time.Minute
	startLimit = 15 * time.Minute
	copyLimit  = 12 * time.Hour // the first time can take long
	placeLimit = 5 * time.Minute
)

// Load reads what the setup has stored.
func Load(ctx context.Context, c kubernetes.Interface) (*Runner, error) {
	s, err := c.CoreV1().Secrets(Namespace).Get(ctx, targetSecret, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("the backup is not set up: %w", err)
	}
	r := &Runner{Client: c, Restic: RunRestic, Creds: s.Data, Now: time.Now, Poll: 2 * time.Second, Say: func(f string, a ...any) { fmt.Printf(f+"\n", a...) }}
	if err := json.Unmarshal(s.Data[settingsKey], &r.Settings); err != nil {
		return nil, fmt.Errorf("the settings of the backup cannot be read: %w", err)
	}
	return r, nil
}

func (r *Runner) newRun() string { return r.Now().UTC().Format("20060102-150405") }

// ── backup of all ─────────────────────────────────────────────────────────────

var errHalf = errors.New("its data is incomplete since a restore that was cut off, so it stays stopped. Bring a backup back once more")

// Run backs up the apps, all when none is named. One that fails does not stop
// the others.
func (r *Runner) Run(ctx context.Context, apps []string) error {
	nightly := len(apps) == 0
	if nightly {
		apps = r.Settings.Apps
	}
	res := r.lastResult(ctx)
	res.Started, res.Ended, res.Error = r.Now(), time.Time{}, ""
	if nightly { // an app that is gone is no longer a problem
		maps.DeleteFunc(res.Apps, func(n string, _ AppResult) bool { return !slices.Contains(apps, n) })
	}
	if _, err := r.Restic(ctx, "unlock"); err != nil { // of a run that was cut off
		res.Error = err.Error()
		return errors.Join(err, r.save(ctx, res))
	}
	for _, app := range r.Settings.Apps { // first of all: nothing may stay off after a crash
		if err := r.start(ctx, app); err != nil {
			r.Say("✗ %s: %v", app, err)
		}
	}
	var failed []string
	for _, app := range apps {
		a, err := r.Backup(ctx, app, r.newRun(), "")
		if k8serrors.IsNotFound(err) {
			r.Say("· %s is not installed any more", app)
			delete(res.Apps, app)
			continue
		}
		if err != nil {
			r.Say("✗ %s: %v", app, err)
			a = AppResult{Error: err.Error(), LastGood: res.Apps[app].LastGood}
			failed = append(failed, app)
		}
		res.Apps[app] = a
		if serr := r.save(ctx, res); serr != nil {
			r.Say("✗ %v", serr)
		}
	}
	var cerr error
	if nightly && ctx.Err() == nil {
		r.Say("→ Deleting old backups")
		if cerr = clean(ctx, r.Restic, r.Settings); cerr != nil {
			res.Error = "old backups could not be deleted: " + cerr.Error()
			cerr = errors.New(res.Error)
		}
	}
	res.Ended = r.Now()
	err := errors.Join(cerr, r.save(ctx, res))
	if len(failed) > 0 {
		err = errors.Join(fmt.Errorf("no backup of %s", strings.Join(failed, ", ")), err)
	}
	return err
}

func (r *Runner) lastResult(ctx context.Context) Result {
	res, _ := ReadResult(ctx, r.Client)
	if res.Apps == nil {
		res.Apps = map[string]AppResult{}
	}
	return res
}

// ReadResult returns how the last run ended, all zero if there was none.
func ReadResult(ctx context.Context, c kubernetes.Interface) (Result, error) {
	var res Result
	cm, err := c.CoreV1().ConfigMaps(Namespace).Get(ctx, resultMap, metav1.GetOptions{})
	if k8serrors.IsNotFound(err) {
		return res, nil
	}
	if err != nil {
		return res, err
	}
	return res, json.Unmarshal([]byte(cm.Data[resultKey]), &res)
}

func (r *Runner) save(ctx context.Context, res Result) error {
	b, err := json.Marshal(res)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: resultMap, Namespace: Namespace}, Data: map[string]string{resultKey: string(b)}}
	_, err = r.Client.CoreV1().ConfigMaps(Namespace).Update(ctx, cm, metav1.UpdateOptions{})
	if k8serrors.IsNotFound(err) {
		_, err = r.Client.CoreV1().ConfigMaps(Namespace).Create(ctx, cm, metav1.CreateOptions{})
	}
	return err
}

// ── one app ───────────────────────────────────────────────────────────────────

// Backup saves one app under the name of a run. The app is stopped only for the
// second pass, which copies what has changed since the first.
func (r *Runner) Backup(ctx context.Context, app, run, before string) (AppResult, error) {
	vols, err := r.volumes(ctx, app)
	if err != nil {
		return AppResult{}, err
	}
	if err := r.start(ctx, app); err != nil { // left over from a run that was cut off
		return AppResult{}, err
	}
	if len(vols) == 0 {
		r.Say("✓ %s stores nothing", app)
		return AppResult{OK: true, LastGood: r.Now()}, nil
	}
	w, err := r.workspace(ctx, app, run)
	if err != nil {
		return AppResult{}, err
	}
	defer w.remove()
	if err := w.copyLive(ctx, vols, run); err != nil {
		return AppResult{}, err
	}
	gone := r.Now()
	r.Say("→ %s: stopped for a moment, copying the rest", app)
	err = r.stop(ctx, app)
	if err == nil {
		err = w.copyAll(ctx, vols, func(v volume) []string { return backupArgs(app, v.name, run, beforeTag(before)) })
	}
	if serr := r.start(ctx, app); serr != nil {
		return AppResult{}, errors.Join(err, fmt.Errorf("the app could not be started again: %w", serr))
	}
	away := int(r.Now().Sub(gone).Seconds())
	if err != nil {
		return AppResult{}, err
	}
	res := AppResult{OK: true, LastGood: r.Now(), Stopped: away}
	if list, lerr := List(ctx, r.Restic, app); lerr == nil {
		for _, b := range list {
			if b.Run == run {
				res.Bytes = b.Bytes
			}
		}
	}
	if err := r.ready(ctx, app); err != nil {
		return res, fmt.Errorf("the backup is there, but the app does not run again: %w", err)
	}
	r.Say("✓ %s, it was away for %d seconds", app, away)
	return res, nil
}

func beforeTag(s string) string {
	if s == "" {
		return ""
	}
	return tagBefore + s
}

func backupArgs(app, vol, run, extra string) []string {
	args := []string{"backup", "--host", app + "." + vol, "--tag", tagApp + app, "--tag", tagVolume + vol, "--tag", tagRun + run, "--exclude", "/data/lost+found", "--quiet"}
	if extra != "" {
		args = append(args, "--tag", extra)
	}
	return append(args, "/data", "/meta/app.json")
}

// Save backs up one app under a name given from outside, with the reason.
func (r *Runner) Save(ctx context.Context, app, run, before string) error {
	_, err := r.Backup(ctx, app, run, before)
	return err
}

// ── bring back ────────────────────────────────────────────────────────────────

// Restore brings an app back to the state of a run, the newest if none is
// named. The present state is saved before, unless there is nothing to save.
func (r *Runner) Restore(ctx context.Context, app, run string, saveFirst bool) error {
	vols, err := r.volumes(ctx, app)
	if err != nil {
		return err
	}
	if len(vols) == 0 {
		return fmt.Errorf("%s stores nothing", app)
	}
	all, err := snapshots(ctx, r.Restic, "snapshots", "--json", "--no-lock", "--tag", tagApp+app)
	if err != nil {
		return err
	}
	if run == "" {
		run = newest(all)
	}
	ids, err := pick(all, run, vols)
	if err != nil {
		return err
	}
	m, err := r.meta(ctx, ids[vols[0].name]) // before anything is changed
	if err != nil {
		return err
	}
	undo := ""
	if saveFirst {
		if undo, err = r.saveBefore(ctx, app); err != nil {
			return err
		}
	}
	w, err := r.workspace(ctx, app, "restore-"+r.newRun())
	if err != nil {
		return err
	}
	defer w.remove()
	r.Say("→ %s: stopped", app)
	if err := r.stop(ctx, app); err != nil {
		return errors.Join(err, r.start(ctx, app))
	}
	if err := r.damaged(ctx, app, true); err != nil {
		return errors.Join(err, r.start(ctx, app))
	}
	r.Say("→ %s: bringing back the state of %s", app, run)
	if err := r.replace(ctx, w, app, vols, ids, m); err != nil {
		return r.undo(ctx, w, app, vols, undo, err)
	}
	if err := errors.Join(r.damaged(ctx, app, false), r.start(ctx, app)); err != nil {
		return err
	}
	if err := r.ready(ctx, app); err != nil {
		return fmt.Errorf("the data is back, but the app does not run: %w", err)
	}
	r.Say("✓ %s is back", app)
	return nil
}

// saveBefore saves the present state and returns its name. Half a state is not
// worth saving, and there is no way back to it.
func (r *Runner) saveBefore(ctx context.Context, app string) (string, error) {
	loads, err := r.workloads(ctx, app)
	if err != nil || slices.ContainsFunc(loads, func(w workload) bool { return w.damaged }) {
		return "", err
	}
	run := r.newRun()
	r.Say("→ Saving the present state of %s first", app)
	if _, err := r.Backup(ctx, app, run, "restore"); err != nil {
		return "", fmt.Errorf("the present state could not be saved, so nothing was changed: %w", err)
	}
	return run, nil
}

// undo is for a restore that stopped halfway: half a state is no state.
func (r *Runner) undo(ctx context.Context, w *workspace, app string, vols []volume, run string, cause error) error {
	if run == "" {
		return fmt.Errorf("%w. The app stays stopped, its data is incomplete. Please try it again", cause)
	}
	r.Say("✗ %v", cause)
	r.Say("→ Going back to the state from before")
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), copyLimit)
	defer cancel()
	all, err := snapshots(ctx, r.Restic, "snapshots", "--json", "--no-lock", "--tag", tagApp+app)
	var ids map[string]string
	if err == nil {
		ids, err = pick(all, run, vols)
	}
	if err == nil {
		err = r.replace(ctx, w, app, vols, ids, w.meta)
	}
	if err == nil {
		err = r.damaged(ctx, app, false)
	}
	if err != nil {
		return fmt.Errorf("%w. Going back did not work either: %w. The app stays stopped. Its state from before is saved as %s", cause, err, run)
	}
	return errors.Join(fmt.Errorf("%w. The app has its data from before again", cause), r.start(ctx, app))
}

// newest is the last ordinary backup.
func newest(all []snapshot) string {
	for _, b := range backups(all) {
		if b.Before == "" {
			return b.Run
		}
	}
	return ""
}

// pick finds the snapshot of every volume in a run.
func pick(all []snapshot, run string, vols []volume) (map[string]string, error) {
	if run == "" {
		return nil, errors.New("there is no backup of this app")
	}
	ids := map[string]string{}
	for _, s := range all {
		if s.tag(tagRun) == run && !slices.Contains(s.Tags, tagLive) {
			ids[s.tag(tagVolume)] = s.ID
		}
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("there is no backup %s of this app", run)
	}
	for _, v := range vols {
		if ids[v.name] == "" {
			return nil, fmt.Errorf("the backup %s has no data for the volume %s, so nothing was changed", run, v.name)
		}
	}
	return ids, nil
}

func (r *Runner) replace(ctx context.Context, w *workspace, app string, vols []volume, ids map[string]string, m meta) error {
	if err := w.copyAll(ctx, vols, func(v volume) []string {
		return []string{"restore", ids[v.name] + ":/data", "--target", "/data", "--delete", "--exclude", "/lost+found", "--quiet"}
	}); err != nil {
		return err
	}
	return r.restoreSecrets(ctx, app, m)
}

// ── what belongs to an app besides its volumes ────────────────────────────────

// meta is saved with every volume. The passwords are needed: a database keeps
// the one it was created with.
type meta struct {
	App         string                       `json:"app"`
	Annotations map[string]string            `json:"annotations,omitempty"`
	Labels      map[string]string            `json:"labels,omitempty"`
	Secrets     map[string]map[string][]byte `json:"secrets,omitempty"`
	Images      map[string]map[string]string `json:"images,omitempty"` // workload → container → image
}

func (r *Runner) gatherMeta(ctx context.Context, app string) (meta, error) {
	m := meta{App: app, Secrets: map[string]map[string][]byte{}, Images: map[string]map[string]string{}}
	ns, err := r.Client.CoreV1().Namespaces().Get(ctx, app, metav1.GetOptions{})
	if err != nil {
		return m, err
	}
	m.Annotations, m.Labels = ns.Annotations, ns.Labels
	list, err := r.Client.CoreV1().Secrets(app).List(ctx, metav1.ListOptions{})
	if err != nil {
		return m, err
	}
	for _, s := range list.Items {
		if s.Type == corev1.SecretTypeOpaque && s.Labels[ours] == "" {
			m.Secrets[s.Name] = s.Data
		}
	}
	loads, err := r.workloads(ctx, app)
	for _, l := range loads {
		m.Images[l.key()] = map[string]string{}
		for _, c := range l.pod.Containers {
			m.Images[l.key()][c.Name] = c.Image
		}
	}
	return m, err
}

func (r *Runner) meta(ctx context.Context, id string) (meta, error) {
	var m meta
	out, err := r.Restic(ctx, "dump", "--no-lock", id, "/meta/app.json")
	if err != nil {
		return m, err
	}
	return m, json.Unmarshal(out, &m)
}

func (r *Runner) restoreSecrets(ctx context.Context, app string, m meta) error {
	c := r.Client.CoreV1().Secrets(app)
	for name, data := range m.Secrets {
		s, err := c.Get(ctx, name, metav1.GetOptions{})
		if k8serrors.IsNotFound(err) {
			_, err = c.Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: app}, Data: data}, metav1.CreateOptions{})
		} else if err == nil {
			s.Data = data
			_, err = c.Update(ctx, s, metav1.UpdateOptions{})
		}
		if err != nil {
			return fmt.Errorf("the passwords of the app (%s): %w", name, err)
		}
	}
	return nil
}

// Spec stores how a custom app was defined, so that proxkube can install it on
// a new cluster before its data comes back. It can contain passwords.
func (r *Runner) Spec(ctx context.Context, app, run, annotation string) error {
	list, err := snapshots(ctx, r.Restic, "snapshots", "--json", "--no-lock", "--tag", tagApp+app)
	if err != nil {
		return err
	}
	slices.SortFunc(list, func(a, b snapshot) int { return b.Time.Compare(a.Time) })
	for _, s := range list {
		if run != "" && s.tag(tagRun) != run {
			continue
		}
		m, err := r.meta(ctx, s.ID)
		if err != nil {
			return err
		}
		sec := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: specSecret, Namespace: Namespace}, Data: map[string][]byte{app: []byte(m.Annotations[annotation])}}
		c := r.Client.CoreV1().Secrets(Namespace)
		_, err = c.Update(ctx, sec, metav1.UpdateOptions{})
		if k8serrors.IsNotFound(err) {
			_, err = c.Create(ctx, sec, metav1.CreateOptions{})
		}
		return err
	}
	return fmt.Errorf("there is no backup of %s", app)
}

// ── workloads ─────────────────────────────────────────────────────────────────

type workload struct {
	kind, name string
	replicas   int32
	kept       string
	damaged    bool
	pod        corev1.PodSpec
	claims     []string // templates of a StatefulSet
	observed   bool
	ready      int32
}

func (w workload) key() string { return w.kind + "/" + w.name }

func (w workload) stores() bool {
	return len(w.claims) > 0 || slices.ContainsFunc(w.pod.Volumes, func(v corev1.Volume) bool { return v.PersistentVolumeClaim != nil })
}

func one(n *int32) int32 {
	if n == nil {
		return 1
	}
	return *n
}

func (r *Runner) workloads(ctx context.Context, app string) ([]workload, error) {
	deps, err := r.Client.AppsV1().Deployments(app).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	sets, err := r.Client.AppsV1().StatefulSets(app).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	var out []workload
	for _, d := range deps.Items {
		out = append(out, workload{kind: "deployment", name: d.Name, replicas: one(d.Spec.Replicas), kept: d.Annotations[replicasKept], damaged: d.Annotations[halfDone] != "", pod: d.Spec.Template.Spec,
			observed: d.Status.ObservedGeneration >= d.Generation && d.Status.UpdatedReplicas >= one(d.Spec.Replicas), ready: d.Status.ReadyReplicas})
	}
	for _, s := range sets.Items {
		w := workload{kind: "statefulset", name: s.Name, replicas: one(s.Spec.Replicas), kept: s.Annotations[replicasKept], damaged: s.Annotations[halfDone] != "", pod: s.Spec.Template.Spec,
			observed: s.Status.ObservedGeneration >= s.Generation, ready: s.Status.ReadyReplicas}
		for _, c := range s.Spec.VolumeClaimTemplates {
			w.claims = append(w.claims, c.Name)
		}
		out = append(out, w)
	}
	return out, nil
}

// scale sets the number of pods and remembers the old one in the same step, so
// that it is never lost.
func (r *Runner) scale(ctx context.Context, app string, w workload, n int32, kept any) error {
	patch, err := json.Marshal(map[string]any{"metadata": map[string]any{"annotations": map[string]any{replicasKept: kept}}, "spec": map[string]any{"replicas": n}})
	if err != nil {
		return err
	}
	return r.patch(ctx, app, w, patch)
}

func (r *Runner) patch(ctx context.Context, app string, w workload, patch []byte) error {
	var err error
	if w.kind == "deployment" {
		_, err = r.Client.AppsV1().Deployments(app).Patch(ctx, w.name, types.MergePatchType, patch, metav1.PatchOptions{})
	} else {
		_, err = r.Client.AppsV1().StatefulSets(app).Patch(ctx, w.name, types.MergePatchType, patch, metav1.PatchOptions{})
	}
	return err
}

// damaged marks an app whose data is half of one state and half of another. It
// must not start, and not be backed up, until a restore has worked.
func (r *Runner) damaged(ctx context.Context, app string, yes bool) error {
	loads, err := r.workloads(ctx, app)
	if err != nil {
		return err
	}
	var mark any
	if yes {
		mark = "true"
	}
	patch, err := json.Marshal(map[string]any{"metadata": map[string]any{"annotations": map[string]any{halfDone: mark}}})
	if err != nil {
		return err
	}
	for _, w := range loads {
		if w.stores() {
			err = errors.Join(err, r.patch(ctx, app, w, patch))
		}
	}
	return err
}

// stop ends everything that writes to a volume and waits until it is gone.
func (r *Runner) stop(ctx context.Context, app string) error {
	loads, err := r.workloads(ctx, app)
	if err != nil {
		return err
	}
	for _, w := range loads {
		if w.stores() && w.replicas > 0 {
			if err := r.scale(ctx, app, w, 0, strconv.Itoa(int(w.replicas))); err != nil {
				return err
			}
		}
	}
	return r.until(ctx, stopLimit, "the app did not stop", func() (bool, error) { return r.quiet(ctx, app) })
}

// quiet reports whether no pod of the app uses a volume.
func (r *Runner) quiet(ctx context.Context, app string) (bool, error) {
	pods, err := r.Client.CoreV1().Pods(app).List(ctx, metav1.ListOptions{})
	if err != nil {
		return false, err
	}
	for _, p := range pods.Items {
		if p.Labels[ours] == "" && p.Status.Phase != corev1.PodSucceeded && p.Status.Phase != corev1.PodFailed && len(claimsOf(p.Spec)) > 0 {
			return false, nil
		}
	}
	return true, nil
}

// start brings back what stop has ended. It also works when ctx is over: an app
// must never stay off because a backup was cancelled.
func (r *Runner) start(ctx context.Context, app string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	var err error
	for range 5 {
		if err = r.startOnce(ctx, app); err == nil || errors.Is(err, errHalf) || ctx.Err() != nil {
			return err
		}
		time.Sleep(r.Poll)
	}
	return err
}

func (r *Runner) startOnce(ctx context.Context, app string) error {
	loads, err := r.workloads(ctx, app)
	if err != nil {
		return err
	}
	for _, w := range loads {
		if w.kept == "" {
			continue
		}
		if w.damaged {
			return errHalf
		}
		n, perr := strconv.Atoi(w.kept)
		if perr != nil || n < 1 {
			n = 1
		}
		err = errors.Join(err, r.scale(ctx, app, w, int32(n), nil)) //nolint:gosec // a number of pods
	}
	return err
}

func (r *Runner) ready(ctx context.Context, app string) error {
	return r.until(ctx, startLimit, "it is not ready after 15 minutes", func() (bool, error) {
		loads, err := r.workloads(ctx, app)
		for _, w := range loads {
			if w.stores() && (!w.observed || w.ready < w.replicas) {
				return false, err
			}
		}
		return true, err
	})
}

func (r *Runner) until(ctx context.Context, limit time.Duration, problem string, done func() (bool, error)) error {
	outer := ctx
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	for {
		ok, err := done()
		if ok && err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			if outer.Err() != nil {
				return errors.New("cancelled")
			}
			if err != nil {
				return fmt.Errorf("%s: %w", problem, err)
			}
			return errors.New(problem)
		case <-time.After(r.Poll):
		}
	}
}

// ── volumes ───────────────────────────────────────────────────────────────────

type volume struct {
	name        string
	node        string // where a pod uses it now
	tolerations []corev1.Toleration
	onePod      bool // no second pod may open it while the app runs
}

func claimsOf(p corev1.PodSpec) []string {
	var out []string
	for _, v := range p.Volumes {
		if v.PersistentVolumeClaim != nil {
			out = append(out, v.PersistentVolumeClaim.ClaimName)
		}
	}
	return out
}

func (r *Runner) volumes(ctx context.Context, app string) ([]volume, error) {
	if _, err := r.Client.CoreV1().Namespaces().Get(ctx, app, metav1.GetOptions{}); err != nil {
		return nil, err
	}
	list, err := r.Client.CoreV1().PersistentVolumeClaims(app).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	pods, err := r.Client.CoreV1().Pods(app).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	var out []volume
	for _, c := range list.Items {
		v := volume{name: c.Name, onePod: slices.Contains(c.Spec.AccessModes, corev1.ReadWriteOncePod)}
		for _, p := range pods.Items {
			if p.Status.Phase == corev1.PodRunning && p.Labels[ours] == "" && slices.Contains(claimsOf(p.Spec), c.Name) {
				v.node, v.tolerations = p.Spec.NodeName, p.Spec.Tolerations
			}
		}
		out = append(out, v)
	}
	slices.SortFunc(out, func(a, b volume) int { return strings.Compare(a.name, b.name) })
	return out, nil
}

// ── jobs ──────────────────────────────────────────────────────────────────────

// ours marks what a backup creates in the namespace of an app.
const ours = "proxkube.io/backup"

// workspace is a Secret in the namespace of the app, for the jobs of one run.
type workspace struct {
	r         *Runner
	app, name string
	meta      meta
	n         int
}

func (r *Runner) workspace(ctx context.Context, app, run string) (*workspace, error) {
	m, err := r.gatherMeta(ctx, app)
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	w := &workspace{r: r, app: app, name: "proxkube-backup-" + run, meta: m}
	if err := r.sweep(ctx, app); err != nil {
		return nil, err
	}
	data := map[string][]byte{"app.json": b}
	for k, v := range r.Creds {
		if k != settingsKey {
			data[k] = v
		}
	}
	_, err = r.Client.CoreV1().Secrets(app).Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: w.name, Namespace: app, Labels: map[string]string{ours: "true"}}, Data: data}, metav1.CreateOptions{})
	return w, err
}

// sweep removes what an interrupted run has left.
func (r *Runner) sweep(ctx context.Context, app string) error {
	jobs, err := r.Client.BatchV1().Jobs(app).List(ctx, metav1.ListOptions{LabelSelector: ours})
	if err != nil {
		return err
	}
	for _, j := range jobs.Items {
		if err := r.endJob(ctx, app, j.Name); err != nil {
			return fmt.Errorf("an earlier backup is still there: %w", err)
		}
	}
	secrets, err := r.Client.CoreV1().Secrets(app).List(ctx, metav1.ListOptions{LabelSelector: ours})
	if err != nil {
		return err
	}
	for _, s := range secrets.Items {
		_ = r.Client.CoreV1().Secrets(app).Delete(ctx, s.Name, metav1.DeleteOptions{})
	}
	return nil
}

// endJob deletes a job and waits until it no longer holds the volume.
func (r *Runner) endJob(ctx context.Context, app, name string) error {
	how := metav1.DeletePropagationForeground
	c := r.Client.BatchV1().Jobs(app)
	if err := c.Delete(ctx, name, metav1.DeleteOptions{PropagationPolicy: &how}); err != nil && !k8serrors.IsNotFound(err) {
		return err
	}
	return r.until(ctx, 3*time.Minute, "job "+name+" does not end", func() (bool, error) {
		_, err := c.Get(ctx, name, metav1.GetOptions{})
		return k8serrors.IsNotFound(err), nil
	})
}

func (w *workspace) remove() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_ = w.r.Client.CoreV1().Secrets(w.app).Delete(ctx, w.name, metav1.DeleteOptions{})
}

// copyLive is the first pass, while the app runs. A volume that cannot be read
// then is left for the second one.
func (w *workspace) copyLive(ctx context.Context, vols []volume, run string) error {
	said := false
	for _, v := range vols {
		if v.onePod {
			continue
		}
		if !said {
			w.r.Say("→ %s: copying while it runs", w.app)
			said = true
		}
		if err := w.job(ctx, v, true, backupArgs(w.app, v.name, run, tagLive)); err != nil && !errors.Is(err, errNoPlace) {
			return fmt.Errorf("%s: %w", v.name, err)
		}
	}
	return nil
}

// copyAll runs one job for every volume, while nothing else uses them.
func (w *workspace) copyAll(ctx context.Context, vols []volume, args func(volume) []string) error {
	for _, v := range vols {
		if err := w.job(ctx, v, false, args(v)); err != nil {
			return fmt.Errorf("%s: %w", v.name, err)
		}
		// something else may start the app again, such as Argo CD
		if quiet, err := w.r.quiet(ctx, w.app); err != nil || !quiet {
			return errors.Join(errors.New("something started the app again while it was copied"), err)
		}
	}
	return nil
}

func (w *workspace) job(ctx context.Context, v volume, live bool, args []string) error {
	w.n++
	j := w.r.jobFor(w, v, live, args)
	c := w.r.Client.BatchV1().Jobs(w.app)
	if _, err := c.Create(ctx, j, metav1.CreateOptions{}); err != nil {
		return err
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
		defer cancel()
		_ = w.r.endJob(ctx, w.app, j.Name)
	}()
	failed, begun := "", w.r.Now()
	var placeless error // until() would try again on an error
	err := w.r.until(ctx, copyLimit, "it took too long", func() (bool, error) {
		got, err := c.Get(ctx, j.Name, metav1.GetOptions{})
		if err != nil {
			return false, err
		}
		switch end, msg := howEnded(got); end {
		case batchv1.JobFailed:
			failed = firstOf(w.why(ctx, j.Name), msg, "it failed")
			return true, nil
		case batchv1.JobComplete:
			return true, nil
		}
		if w.r.Now().Sub(begun) > placeLimit {
			if msg := w.noPlace(ctx, j.Name); msg != "" {
				placeless = fmt.Errorf("%w: %s", errNoPlace, msg)
				return true, nil
			}
		}
		return false, nil
	})
	if failed != "" {
		return errors.New(failed)
	}
	if placeless != nil {
		return placeless
	}
	return err
}

// howEnded is how a job has ended, "" while it runs.
func howEnded(j *batchv1.Job) (batchv1.JobConditionType, string) {
	for _, c := range j.Status.Conditions {
		if c.Status == corev1.ConditionTrue && (c.Type == batchv1.JobComplete || c.Type == batchv1.JobFailed) {
			return c.Type, c.Message
		}
	}
	return "", ""
}

var errNoPlace = errors.New("the copy finds no node to run on")

// noPlace is why the pod of a job is on no node, "" if it is on one. Without
// this, an app would stay off until copyLimit.
func (w *workspace) noPlace(ctx context.Context, job string) string {
	pods, err := w.r.Client.CoreV1().Pods(w.app).List(ctx, metav1.ListOptions{LabelSelector: "batch.kubernetes.io/job-name=" + job})
	if err != nil {
		return ""
	}
	for _, p := range pods.Items {
		for _, c := range p.Status.Conditions {
			if p.Status.Phase == corev1.PodPending && c.Type == corev1.PodScheduled && c.Status == corev1.ConditionFalse {
				return firstOf(c.Message, c.Reason)
			}
		}
	}
	return ""
}

func firstOf(list ...string) string {
	for _, s := range list {
		if s != "" {
			return s
		}
	}
	return ""
}

// why returns what the container has said at its end.
func (w *workspace) why(ctx context.Context, job string) string {
	pods, err := w.r.Client.CoreV1().Pods(w.app).List(ctx, metav1.ListOptions{LabelSelector: "batch.kubernetes.io/job-name=" + job})
	if err != nil {
		return ""
	}
	for _, p := range pods.Items {
		for _, c := range p.Status.ContainerStatuses {
			if t := c.State.Terminated; t != nil && t.Message != "" {
				return strings.TrimSpace(t.Message)
			}
		}
	}
	return ""
}

func (r *Runner) jobFor(w *workspace, v volume, live bool, args []string) *batchv1.Job {
	no, root, zero := false, int64(0), int32(0)
	// app.json is mounted alone: in a whole Secret volume it would be a link, and
	// restic would save only that
	pod := corev1.PodSpec{
		RestartPolicy: corev1.RestartPolicyNever, AutomountServiceAccountToken: &no, EnableServiceLinks: &no, Tolerations: v.tolerations,
		Containers: []corev1.Container{{
			Name: "copy", Image: r.Settings.Image, ImagePullPolicy: pullPolicy(r.Settings.Image), Args: append([]string{"volume"}, args...), Env: resticEnv(w.name),
			TerminationMessagePolicy: corev1.TerminationMessageFallbackToLogsOnError,
			Resources:                corev1.ResourceRequirements{Requests: corev1.ResourceList{"cpu": resource.MustParse("50m"), "memory": resource.MustParse("128Mi")}},
			SecurityContext: &corev1.SecurityContext{RunAsUser: &root, SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault}, AllowPrivilegeEscalation: &no,
				Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}, Add: []corev1.Capability{"CHOWN", "DAC_OVERRIDE", "FOWNER", "FSETID"}}},
			VolumeMounts: []corev1.VolumeMount{{Name: "data", MountPath: "/data", ReadOnly: args[0] == "backup"}, {Name: "meta", MountPath: "/meta/app.json", SubPath: "app.json", ReadOnly: true}},
		}},
		Volumes: []corev1.Volume{{Name: "data", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: v.name}}},
			{Name: "meta", VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: w.name, Items: []corev1.KeyToPath{{Key: "app.json", Path: "app.json"}}}}}},
	}
	attachTarget(&pod, w.name, r.Settings.Target)
	if v.node != "" {
		term := corev1.NodeSelectorTerm{MatchExpressions: []corev1.NodeSelectorRequirement{{Key: corev1.LabelHostname, Operator: corev1.NodeSelectorOpIn, Values: []string{v.node}}}}
		a := &corev1.NodeAffinity{PreferredDuringSchedulingIgnoredDuringExecution: []corev1.PreferredSchedulingTerm{{Weight: 100, Preference: term}}}
		if live { // the volume can only be used on the node where the app runs
			a = &corev1.NodeAffinity{RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{NodeSelectorTerms: []corev1.NodeSelectorTerm{term}}}
		}
		pod.Affinity = &corev1.Affinity{NodeAffinity: a}
	}
	limit := int64(copyLimit.Seconds())
	l := map[string]string{ours: "true"}
	return &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("%s-%d", w.name, w.n), Namespace: w.app, Labels: l},
		Spec: batchv1.JobSpec{BackoffLimit: &zero, ActiveDeadlineSeconds: &limit, TTLSecondsAfterFinished: ptr(int32(600)),
			Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: l}, Spec: pod}}}
}

func ptr[T any](v T) *T { return &v }

func pullPolicy(image string) corev1.PullPolicy {
	if strings.HasSuffix(image, ":latest") || strings.HasSuffix(image, ":backup") { // tags that move
		return corev1.PullAlways
	}
	return corev1.PullIfNotPresent
}

// keys of the Secret that restic reads from the environment
var envKeys = []string{"RESTIC_REPOSITORY", "RESTIC_PASSWORD", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_DEFAULT_REGION"}

func resticEnv(secret string) []corev1.EnvVar {
	out := make([]corev1.EnvVar, 0, len(envKeys)+2)
	out = append(out, corev1.EnvVar{Name: "RESTIC_CACHE_DIR", Value: "/cache"}, corev1.EnvVar{Name: "GOGC", Value: "30"})
	for _, k := range envKeys {
		out = append(out, corev1.EnvVar{Name: k, ValueFrom: &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: secret}, Key: k, Optional: ptr(true)}}})
	}
	return out
}

// attachTarget gives a pod what it needs to reach the backups.
func attachTarget(p *corev1.PodSpec, secret string, t Target) {
	add := func(v corev1.Volume, path string, ro bool) {
		p.Volumes = append(p.Volumes, v)
		p.Containers[0].VolumeMounts = append(p.Containers[0].VolumeMounts, corev1.VolumeMount{Name: v.Name, MountPath: path, ReadOnly: ro})
	}
	add(corev1.Volume{Name: "cache", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}}, "/cache", false)
	switch t.Kind {
	case NFS:
		add(corev1.Volume{Name: "repo", VolumeSource: corev1.VolumeSource{NFS: &corev1.NFSVolumeSource{Server: t.Server, Path: t.Path}}}, "/repo", false)
	case SFTP:
		add(corev1.Volume{Name: "creds", VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: secret, DefaultMode: ptr(int32(0o400)),
			Items: []corev1.KeyToPath{{Key: "ssh-key", Path: "ssh-key"}, {Key: "known-hosts", Path: "known-hosts"}}}}}, "/creds", true)
	}
}

// Volume is the whole work of a job: one call of restic. While the app is
// running, files that disappear meanwhile are normal.
func Volume(ctx context.Context, restic Restic, args []string) error {
	_, err := restic(ctx, args...)
	if exitCode(err) == exitIncomplete && slices.Contains(args, tagLive) {
		return nil
	}
	return err
}
