package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	lc "github.com/MarcelSchindel/proxkube/internal/addon/lifecycle"
	pi "github.com/MarcelSchindel/proxkube/internal/addon/postinstall"
	"github.com/MarcelSchindel/proxkube/internal/appbackup"
	"github.com/MarcelSchindel/proxkube/internal/apps"
)

// app_update.go – `proxkube app update`: save the app, bring the new version,
// look whether it works, and go back to the version and the data from before if
// it does not.

// appUpdate is an app with a newer version.
type appUpdate struct {
	App   string `json:"app"`
	Label string `json:"label"`
	From  string `json:"from"`
	To    string `json:"to"`
	Error string `json:"error,omitempty"`
	New   bool   `json:"new"`
}

// liveApp is what runs now.
type liveApp struct {
	images  map[string]string // component → image
	digests map[string]string // component → what was really loaded
	major   string
}

func readLiveApp(ctx context.Context, cfg runtimeConfig, client kubernetes.Interface, a apps.App) (liveApp, error) {
	l := liveApp{images: map[string]string{}, digests: map[string]string{}}
	deps, err := client.AppsV1().Deployments(a.Name).List(ctx, metav1.ListOptions{})
	if err != nil {
		return l, err
	}
	for _, d := range deps.Items {
		if len(d.Spec.Template.Spec.Containers) > 0 {
			l.images[d.Name] = d.Spec.Template.Spec.Containers[0].Image
		}
	}
	pods, err := client.CoreV1().Pods(a.Name).List(ctx, metav1.ListOptions{LabelSelector: apps.LabelApp + "=" + a.Name})
	if err != nil {
		return l, err
	}
	for _, p := range pods.Items {
		for _, s := range p.Status.ContainerStatuses {
			if _, digest, ok := strings.Cut(s.ImageID, "@"); ok && p.Status.Phase == corev1.PodRunning {
				l.digests[p.Labels["app.kubernetes.io/name"]] = digest
			}
		}
	}
	for _, c := range a.Components {
		if len(c.MajorCmd) == 0 || l.images[c.Name] == "" {
			continue
		}
		out, err := kubectlRunTimeout(cfg, 30*time.Second, append([]string{"exec", "-n", a.Name, "deploy/" + c.Name, "--"}, c.MajorCmd...)...)
		if l.major = strings.TrimSpace(out); err != nil || whole(l.major) != "" {
			return l, fmt.Errorf("the version of %s that runs now cannot be found out, it must be running for an update (%s)", a.Name, firstLineOf(errors.Join(err, errors.New("no number"))))
		}
	}
	return l, nil
}

func tagOf(image string) string {
	image, _, _ = strings.Cut(image, "@")
	if i := strings.LastIndex(image, ":"); i > strings.LastIndex(image, "/") {
		return image[i+1:]
	}
	return image
}

var imageDigest = lc.ImageDigest // replaced in tests

// compareApp says whether the catalog has something newer. The same tag can
// point to a newer image than the one that was loaded.
func compareApp(a apps.App, l liveApp) appUpdate {
	u := appUpdate{App: a.Name, Label: a.Label}
	var from, to []string
	for _, c := range a.Components {
		now, _, _ := strings.Cut(l.images[c.Name], "@")
		if now == "" {
			continue
		}
		if now != c.Image {
			u.New = true
			from, to = append(from, tagOf(now)), append(to, tagOf(c.Image))
			continue
		}
		d, err := imageDigest(c.Image)
		switch {
		case err != nil:
			u.Error = err.Error()
		case l.digests[c.Name] != "" && d != l.digests[c.Name]:
			u.New = true
			from, to = append(from, tagOf(now)), append(to, tagOf(c.Image)+" (newer build)")
		}
	}
	u.From, u.To = strings.Join(from, ", "), strings.Join(to, ", ")
	if !u.New && u.From == "" && a.Web != "" {
		u.From = tagOf(l.images[a.Web])
	}
	return u
}

// gatherAppUpdates looks at every installed app.
func gatherAppUpdates(cfg runtimeConfig) ([]appUpdate, error) {
	client, err := newKubernetesClient(cfg)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out := []appUpdate{}
	installed := installedApps(ctx, client)
	for _, n := range slices.Sorted(maps.Keys(installed)) {
		a := installed[n]
		if a.Addon || len(a.Components) == 0 {
			continue
		}
		l, err := readLiveApp(ctx, cfg, client, a)
		u := appUpdate{App: a.Name, Label: a.Label}
		if err != nil {
			u.Error = err.Error()
		} else {
			u = compareApp(a, l)
		}
		out = append(out, u)
	}
	return out, nil
}

func runAppUpdates(cfg runtimeConfig, asJSON bool) error {
	list, err := gatherAppUpdates(cfg)
	if err != nil {
		return err
	}
	if asJSON {
		return printJSON(list)
	}
	for _, u := range list {
		state := "up to date"
		switch {
		case u.New:
			state = u.From + " → " + u.To
		case u.Error != "":
			state = "? " + u.Error
		}
		fmt.Printf("%-16s %s\n", u.App, state)
	}
	return nil
}

// ── update ────────────────────────────────────────────────────────────────────

func runAppUpdate(cfg runtimeConfig, name string, withoutBackup bool) error {
	client, err := newKubernetesClient(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Hour) // the backup can take long
	defer cancel()
	a, ok := installedApps(ctx, client)[name]
	if !ok {
		return fmt.Errorf("the app %q is not installed", name)
	}
	if len(a.Components) == 0 {
		return fmt.Errorf("proxkube does not know how %s was installed", name)
	}
	live, err := readLiveApp(ctx, cfg, client, a)
	if err != nil {
		return err
	}
	u := updater{cfg: cfg, client: client, app: a, live: live, say: func(f string, x ...any) { fmt.Printf(f+"\n", x...) }}
	u.answered = u.answers(ctx)
	if !withoutBackup {
		if err := u.save(ctx); err != nil {
			return err
		}
	}
	return u.run(ctx)
}

type updater struct {
	cfg      runtimeConfig
	client   kubernetes.Interface
	app      apps.App
	live     liveApp
	run1     string // name of the backup, empty without one
	answered bool   // the page of the app could be opened before
	say      func(string, ...any)
}

func (u *updater) save(ctx context.Context) error {
	s, err := appbackup.GetState(ctx, u.client)
	if err != nil {
		return err
	}
	if !s.On || !slices.Contains(s.Settings.Apps, u.app.Name) {
		return errors.New("there is no backup of this app, so an update that goes wrong could not be undone. Set it up first (proxkube app-backup setup), or go without one: --without-backup")
	}
	u.run1 = time.Now().UTC().Format("20060102-150405")
	u.say("→ Saving %s first", u.app.Label)
	if err := appbackup.Do(ctx, u.client, func(l string) { u.say("  %s", l) }, "save", u.app.Name, u.run1, "update"); err != nil {
		return fmt.Errorf("the app could not be saved, so nothing was changed: %w", err)
	}
	return nil
}

// stepsOf lists the images to go through; most apps have one step.
func stepsOf(a apps.App, major string) []map[string]string {
	steps := []map[string]string{{}}
	for _, c := range a.Components {
		for i, img := range apps.Path(c, major) {
			if i == len(steps) {
				steps = append(steps, map[string]string{})
			}
			steps[i][c.Name] = img
		}
	}
	return steps
}

func (u *updater) run(ctx context.Context) error {
	for _, images := range stepsOf(u.app, u.live.major) {
		u.say("→ Updating: %s", u.changes(images))
		if err := u.bring(ctx, images); err != nil {
			return u.back(ctx, err)
		}
	}
	u.say("✓ %s is updated and works", u.app.Label)
	return nil
}

func (u *updater) changes(images map[string]string) string {
	var out []string
	for _, c := range u.app.Components {
		now, to := tagOf(u.live.images[c.Name]), tagOf(images[c.Name])
		if to != now && images[c.Name] != "" {
			out = append(out, c.Name+" "+now+" → "+to)
		}
	}
	return firstNonEmpty(strings.Join(out, ", "), "a newer build of the same version")
}

// bring starts the app with these images and looks whether it works.
func (u *updater) bring(ctx context.Context, images map[string]string) error {
	stamp := time.Now().UTC().Format(time.RFC3339)
	for _, c := range u.app.Components {
		img := firstNonEmpty(images[c.Name], u.live.images[c.Name])
		// Always: the same tag can point to a newer image. The stamp starts it anew.
		patch := fmt.Sprintf(`{"spec":{"template":{"metadata":{"annotations":{"proxkube.io/updated":%q}},"spec":{"containers":[{"name":%q,"image":%q,"imagePullPolicy":"Always"}]}}}}`, stamp, c.Name, img)
		if out, err := kubectlRun(u.cfg, "patch", "deployment", c.Name, "-n", u.app.Name, "--type=strategic", "-p", patch); err != nil {
			return fmt.Errorf("%s: %w %s", c.Name, err, strings.TrimSpace(out))
		}
	}
	for _, d := range apps.Deployments(u.app) {
		u.say("  waiting for %s …", d)
		if err := pi.WaitForDeploymentReady(u.cfg, u.app.Name, d, 15*time.Minute); err != nil {
			return fmt.Errorf("%s does not start: %w", d, err)
		}
	}
	return u.works(ctx)
}

const (
	answerTime = 10 * time.Minute // changing a large database takes its time
	calmTime   = 40 * time.Second
)

// works waits until the page of the app answers and nothing restarts any more:
// a program that ends after some seconds was "ready" for a moment.
func (u *updater) works(ctx context.Context) error {
	limit := time.Now().Add(answerTime)
	calm, last := time.Now(), int32(-1)
	for {
		restarts, ready := u.restarts(ctx)
		if restarts != last || !ready {
			calm, last = time.Now(), restarts
		}
		ok := !u.answered || u.answers(ctx)
		if ok && time.Since(calm) >= calmTime {
			return nil
		}
		if restarts >= 4 {
			return errors.New("the new version ends again and again")
		}
		if time.Now().After(limit) {
			if !ok {
				return errors.New("the page of the app does not answer any more")
			}
			return errors.New("the new version does not come to rest")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

func (u *updater) restarts(ctx context.Context) (n int32, ready bool) {
	pods, err := u.client.CoreV1().Pods(u.app.Name).List(ctx, metav1.ListOptions{LabelSelector: apps.LabelApp + "=" + u.app.Name})
	if err != nil {
		return 0, false
	}
	ready = len(pods.Items) > 0
	for _, p := range pods.Items {
		for _, s := range p.Status.ContainerStatuses {
			n += s.RestartCount
			ready = ready && s.Ready
		}
	}
	return n, ready
}

// answers asks the page of the app through Kubernetes.
func (u *updater) answers(ctx context.Context) bool {
	if u.app.Web == "" || u.app.WebPort == 0 {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	code := 0
	u.client.CoreV1().RESTClient().Get().Namespace(u.app.Name).Resource("services").Name(fmt.Sprintf("%s:%d", u.app.Web, u.app.WebPort)).SubResource("proxy").Do(ctx).StatusCode(&code)
	return code >= 200 && code < 500 // a login page can answer 401
}

// back returns to the images and the data from before.
func (u *updater) back(ctx context.Context, cause error) error {
	u.say("✗ %v", cause)
	if u.run1 == "" {
		return fmt.Errorf("%w. There is no backup to go back to. What it says: proxkube logs, or under Logs", cause)
	}
	u.say("→ Going back to the version and the data from before")
	for c, img := range u.live.images {
		if d := u.live.digests[c]; d != "" && !strings.Contains(img, "@") {
			img += "@" + d // the tag alone may already mean the new one
		}
		// the data first would be read by the new version, so stop it by giving it the old image at once
		if out, err := kubectlRun(u.cfg, "set", "image", "-n", u.app.Name, "deployment/"+c, c+"="+img); err != nil {
			return fmt.Errorf("%w. Going back did not work: %w %s. The data from before is saved as %s", cause, err, strings.TrimSpace(out), u.run1)
		}
	}
	if err := appbackup.Do(ctx, u.client, func(l string) { u.say("  %s", l) }, "replace", u.app.Name, u.run1); err != nil {
		return fmt.Errorf("%w. Going back did not work: %w. The data from before is saved as %s", cause, err, u.run1)
	}
	return fmt.Errorf("%w. The app runs again as before the update", cause)
}

// keepMajor leaves an app on the major version it has when it is installed
// again: only an update may change that, one step after the other.
func keepMajor(cfg runtimeConfig, a apps.App) apps.App {
	if !slices.ContainsFunc(a.Components, func(c apps.Component) bool { return len(c.Majors) > 0 }) {
		return a
	}
	client, err := newKubernetesClient(cfg)
	if err != nil {
		return a
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	l, err := readLiveApp(ctx, cfg, client, a)
	images := map[string]string{}
	for _, c := range a.Components {
		if len(c.Majors) == 0 || l.images[c.Name] == "" {
			continue
		}
		images[c.Name] = apps.Pinned(c, l.major)
		if err != nil { // it does not run: then at least the same as now
			images[c.Name] = l.images[c.Name]
		}
	}
	return apps.WithImages(a, images)
}
