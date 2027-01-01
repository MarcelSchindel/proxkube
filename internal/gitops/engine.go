package gitops

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/yaml"

	"github.com/MarcelSchindel/proxkube/internal/addon"
	"github.com/MarcelSchindel/proxkube/internal/core"
)

// Deps are what the rest of proxkube knows better.
type Deps struct {
	Installed func(cfg core.Config) ([]addon.Row, error)
	HelmRepos map[string]string
	// Exec runs a program in the pod of Gitea.
	Exec func(cfg core.Config, ns, selector string, argv []string, stdin io.Reader) (string, string, error)
	// Ignore are differences of an add-on that are wanted.
	Ignore func(addon string) []any
	Say    func(string)
}

type engine struct {
	cfg  core.Config
	d    Deps
	kube kubernetes.Interface
	dyn  dynamic.Interface
	git  *repo
}

func open(cfg core.Config, d Deps) (*engine, error) {
	rc, err := clientcmd.BuildConfigFromFlags("", cfg.KubeconfigPath)
	if err != nil {
		return nil, err
	}
	kube, err := kubernetes.NewForConfig(rc)
	if err != nil {
		return nil, err
	}
	dyn, err := dynamic.NewForConfig(rc)
	if err != nil {
		return nil, err
	}
	if d.Say == nil {
		d.Say = func(s string) { fmt.Println(s) }
	}
	e := &engine{cfg: cfg, d: d, kube: kube, dyn: dyn}
	e.git = &repo{exec: e.inGitea}
	return e, nil
}

func (e *engine) inGitea(_ context.Context, stdin io.Reader, argv ...string) (string, error) {
	out, stderr, err := e.d.Exec(e.cfg, "gitea", "app.kubernetes.io/name=gitea", argv, stdin)
	if err != nil {
		return out, fmt.Errorf("%w %s", err, strings.TrimSpace(stderr))
	}
	return out, nil
}

// ── access to Gitea ───────────────────────────────────────────────────────────

const (
	tokenSecret = "proxkube-gitops-token" //nolint:gosec // the name of a Secret
	reader      = "proxkube-argocd"
)

// loggedIn reports whether the token from last time still works.
func (e *engine) loggedIn(ctx context.Context) bool {
	s, err := e.kube.CoreV1().Secrets("gitea").Get(ctx, tokenSecret, metav1.GetOptions{})
	if err != nil {
		return false
	}
	e.git.token = string(s.Data["token"])
	return e.git.token != "" && e.git.call(ctx, "GET", "/user", nil, nil) == nil
}

// login finds the token of proxkube for Gitea, or makes one.
func (e *engine) login(ctx context.Context) error {
	if e.loggedIn(ctx) {
		return nil
	}
	secrets := e.kube.CoreV1().Secrets("gitea")
	admin := "gitea_admin"
	if s, err := secrets.Get(ctx, "gitea-admin-secret", metav1.GetOptions{}); err == nil && len(s.Data["username"]) > 0 {
		admin = string(s.Data["username"])
	}
	token, err := e.newToken(ctx, admin, "write:organization,write:repository,write:user")
	if err != nil {
		return err
	}
	e.git.token = token
	return e.putSecret(ctx, "gitea", tokenSecret, map[string]string{"token": token}, nil)
}

func (e *engine) newToken(ctx context.Context, user, scopes string) (string, error) {
	out, err := e.inGitea(ctx, nil, "gitea", "admin", "user", "generate-access-token", "--raw", "--username", user, "--token-name", fmt.Sprintf("proxkube-%d", time.Now().Unix()), "--scopes", scopes)
	if err != nil {
		return "", fmt.Errorf("access for %s in Gitea: %w", user, err)
	}
	lines := strings.Fields(out)
	if len(lines) == 0 || len(lines[len(lines)-1]) < 40 {
		return "", fmt.Errorf("access for %s in Gitea: no token came back", user)
	}
	return lines[len(lines)-1], nil
}

// readOnly gives Argo CD an account of its own that can read this one
// repository and nothing else.
func (e *engine) readOnly(ctx context.Context) error {
	data := map[string]string{"type": "git", "url": RepoURL, "username": reader, "forceHttpBasicAuth": "true"}
	if s, err := e.kube.CoreV1().Secrets(argoNS).Get(ctx, repoSecret, metav1.GetOptions{}); err == nil {
		old := &repo{exec: e.inGitea, token: string(s.Data["password"])}
		if old.token != "" && old.call(ctx, "GET", repoAPI, nil, nil) == nil {
			return nil
		}
	}
	err := e.git.call(ctx, "GET", "/users/"+reader, nil, nil)
	if errors.Is(err, errNotFound) {
		_, err = e.inGitea(ctx, nil, "gitea", "admin", "user", "create", "--username", reader, "--email", reader+"@localhost.local", "--random-password", "--must-change-password=false", "--restricted")
	}
	if err != nil {
		return fmt.Errorf("account of Argo CD in Gitea: %w", err)
	}
	if err := e.git.call(ctx, "PUT", repoAPI+"/collaborators/"+reader, map[string]any{"permission": "read"}, nil); err != nil {
		return err
	}
	if data["password"], err = e.newToken(ctx, reader, "read:repository"); err != nil {
		return err
	}
	return e.putSecret(ctx, argoNS, repoSecret, data, map[string]string{"argocd.argoproj.io/secret-type": "repository"})
}

func (e *engine) putSecret(ctx context.Context, ns, name string, data, labels map[string]string) error {
	s := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, Labels: map[string]string{managedBy: ours}}, StringData: data}
	for k, v := range labels {
		s.Labels[k] = v
	}
	c := e.kube.CoreV1().Secrets(ns)
	_, err := c.Create(ctx, s, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		_, err = c.Update(ctx, s, metav1.UpdateOptions{})
	}
	return err
}

// ── plan and set up ───────────────────────────────────────────────────────────

func (e *engine) ready(ctx context.Context) error {
	for ns, name := range map[string]string{"gitea": "Gitea", argoNS: "Argo CD"} {
		if _, err := e.kube.CoreV1().Namespaces().Get(ctx, ns, metav1.GetOptions{}); apierrors.IsNotFound(err) {
			return fmt.Errorf("%s is not installed: proxkube addon install %s", name, ns)
		} else if err != nil {
			return err
		}
	}
	return nil
}

// Plan tells what Set up would do, and changes nothing.
func Plan(ctx context.Context, cfg core.Config, d Deps) ([]Item, error) {
	e, err := open(cfg, d)
	if err != nil {
		return nil, err
	}
	if err := e.ready(ctx); err != nil {
		return nil, err
	}
	items, err := e.collect(ctx)
	if err != nil {
		return nil, err
	}
	apps, err := e.ourApps(ctx)
	if err != nil {
		return nil, err
	}
	keepGroups(items, apps)
	have := map[string]string{}
	if len(apps) > 0 && e.loggedIn(ctx) { // a preview makes no token
		if have, err = e.git.tree(ctx, branch); err != nil && !errors.Is(err, errNotFound) {
			return nil, err
		}
	}
	for i := range items {
		items[i].Changes = len(diff(have, items[i].Addon, items[i].Files))
	}
	return items, nil
}

// keepGroups respects what the user has chosen before.
func keepGroups(items []Item, apps map[string]unstructured.Unstructured) {
	for i, it := range items {
		if app, ok := apps[it.Addon]; ok && it.Group != Outside {
			items[i].Group = groupOf(app)
		}
	}
}

// Setup writes the repository and connects Argo CD. It can be repeated.
func Setup(ctx context.Context, cfg core.Config, d Deps) error {
	e, err := open(cfg, d)
	if err != nil {
		return err
	}
	if err := e.ready(ctx); err != nil {
		return err
	}
	e.d.Say("→ Looking at the add-ons")
	items, err := e.collect(ctx)
	if err != nil {
		return err
	}
	apps, err := e.ourApps(ctx)
	if err != nil {
		return err
	}
	keepGroups(items, apps)
	e.d.Say("→ Repository " + org + "/" + repoName + " in Gitea")
	if err := e.login(ctx); err != nil {
		return err
	}
	if err := e.git.ensure(ctx); err != nil {
		return err
	}
	if err := e.write(ctx, items, apps); err != nil {
		return err
	}
	e.d.Say("→ Argo CD may read it, and nothing else")
	if err := e.readOnly(ctx); err != nil {
		return err
	}
	for _, p := range projects(items) {
		if err := e.upsert(ctx, projectsGVR, p); err != nil {
			return err
		}
	}
	if err := e.connect(ctx, items, apps); err != nil {
		return err
	}
	return e.wait(ctx, items)
}

const readme = `# What runs in this cluster

Written by proxkube, applied by Argo CD. There is a directory for every add-on.

- **Apps** follow this repository by themselves: change a file, and the cluster
  follows within three minutes.
- **What the cluster stands on** is compared only. Argo CD shows when it differs
  and never changes it.
- **There are no passwords here**, and none may be added. They are Secrets in
  the cluster, the files only name them.
- **Nothing is deleted** in the cluster when something is missing here.

An earlier state is an older commit: GitOps → History in proxkube, or git revert.
`

// write brings the files up to date. What an app that follows Git has there
// counts more than the cluster.
func (e *engine) write(ctx context.Context, items []Item, apps map[string]unstructured.Unstructured) error {
	have, err := e.git.tree(ctx, branch)
	if err != nil {
		return err
	}
	var list []change
	if have["README.md"] != blobSHA(readme) {
		text := readme
		list = append(list, change{path: "README.md", text: &text, sha: have["README.md"]})
	}
	var names []string
	for _, it := range items {
		if _, known := apps[it.Addon]; known && it.Group == Apps || it.Group == Outside {
			continue
		}
		if c := diff(have, it.Addon, it.Files); len(c) > 0 {
			list, names = append(list, c...), append(names, it.Addon)
		}
	}
	if len(list) == 0 {
		e.d.Say("  ✓ everything is there already")
		return nil
	}
	if err := e.git.commit(ctx, "State of the cluster: "+strings.Join(names, ", "), list); err != nil {
		return err
	}
	e.d.Say(fmt.Sprintf("  ✓ %d files for %d add-ons", len(list), len(names)))
	return nil
}

// keepOut puts the passwords of an add-on into Secrets, Git only names them.
func (e *engine) keepOut(ctx context.Context, it Item) error {
	for _, r := range it.refs {
		if err := e.putSecret(ctx, r.namespace, r.secret, r.data, nil); err != nil {
			return err
		}
	}
	return nil
}

func (e *engine) connect(ctx context.Context, items []Item, apps map[string]unstructured.Unstructured) error {
	for _, it := range items {
		if it.Group == Outside {
			e.d.Say(fmt.Sprintf("  · %s stays outside: it %s", it.Addon, it.Why))
			continue
		}
		if err := e.keepOut(ctx, it); err != nil {
			return err
		}
		app := application(it, leaveAlone(e.d.Ignore(it.Addon)))
		if old, ok := apps[it.Addon]; ok && it.Group == Apps && !isAuto(old) { // stays paused
			unstructured.RemoveNestedField(app.Object, "spec", "syncPolicy", "automated")
			app.SetAnnotations(map[string]string{pausedNote: "true"})
		}
		if err := e.upsert(ctx, appsGVR, app); err != nil {
			return err
		}
		e.d.Say(fmt.Sprintf("  ✓ %s %s", it.Addon, map[Group]string{Apps: "follows Git", Base: "is compared"}[it.Group]))
	}
	return nil
}

// wait gives the apps time to settle. One that differs is no failure of the
// setup, it is shown.
func (e *engine) wait(ctx context.Context, items []Item) error {
	e.d.Say("→ Argo CD compares")
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	for {
		open := e.unsettled(ctx, items)
		if len(open) == 0 {
			e.d.Say("✓ GitOps is on")
			return nil
		}
		select {
		case <-ctx.Done():
			e.d.Say("⚠ Not settled yet: " + strings.Join(open, ", ") + ". The page GitOps shows how it goes on.")
			return nil
		case <-time.After(5 * time.Second):
		}
	}
}

func (e *engine) unsettled(ctx context.Context, items []Item) []string {
	apps, err := e.ourApps(ctx)
	if err != nil {
		return []string{err.Error()}
	}
	var open []string
	for _, it := range items {
		app, ok := apps[it.Addon]
		if !ok || it.Group == Outside {
			continue
		}
		s := stateOf(it.Addon, app)
		if it.Group == Apps && s.Auto && (s.Sync != "Synced" || s.Health != "Healthy") || s.Sync == "" {
			open = append(open, it.Addon)
		}
	}
	return open
}

// Off disconnects Argo CD. All apps keep running as they are, and the
// repository stays.
func Off(ctx context.Context, cfg core.Config, d Deps) error {
	e, err := open(cfg, d)
	if err != nil {
		return err
	}
	apps, err := e.ourApps(ctx)
	if err != nil {
		return err
	}
	for name, app := range apps {
		if len(app.GetFinalizers()) > 0 { // one of these would delete the app itself
			if err := e.patchApp(ctx, name, map[string]any{"metadata": map[string]any{"finalizers": nil}}); err != nil {
				return err
			}
		}
		if err := e.dyn.Resource(appsGVR).Namespace(argoNS).Delete(ctx, app.GetName(), metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}
	for _, p := range []string{projApps, projBase} {
		if err := e.dyn.Resource(projectsGVR).Namespace(argoNS).Delete(ctx, p, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}
	if err := e.kube.CoreV1().Secrets(argoNS).Delete(ctx, repoSecret, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	e.d.Say(fmt.Sprintf("✓ GitOps is off. %d apps keep running as they are, the repository stays in Gitea.", len(apps)))
	return nil
}

// ── what it looks like now ────────────────────────────────────────────────────

// AppState is an add-on as Argo CD sees it.
type AppState struct {
	Addon     string   `json:"addon"`
	Group     Group    `json:"group"`
	Sync      string   `json:"sync"`
	Health    string   `json:"health"`
	Auto      bool     `json:"auto"`
	MayFollow bool     `json:"mayFollow"`
	Message   string   `json:"message,omitempty"`
	Differs   []string `json:"differs,omitempty"`
}

// Status is the state of GitOps.
type Status struct {
	On      bool       `json:"on"`
	Apps    []AppState `json:"apps"`
	Outside []Item     `json:"outside"`
}

func text(o map[string]any, path ...string) string {
	s, _, _ := unstructured.NestedString(o, path...)
	return s
}

func stateOf(name string, app unstructured.Unstructured) AppState {
	s := AppState{Addon: name, Group: groupOf(app), Auto: isAuto(app), MayFollow: MayFollow(name),
		Sync: text(app.Object, "status", "sync", "status"), Health: text(app.Object, "status", "health", "status")}
	conds, _, _ := unstructured.NestedSlice(app.Object, "status", "conditions")
	for _, c := range conds {
		if m, ok := c.(map[string]any); ok && strings.HasSuffix(fmt.Sprint(m["type"]), "Error") {
			s.Message = fmt.Sprint(m["message"])
		}
	}
	if s.Message == "" {
		if p := text(app.Object, "status", "operationState", "phase"); p == "Failed" || p == "Error" {
			s.Message = text(app.Object, "status", "operationState", "message")
		}
	}
	res, _, _ := unstructured.NestedSlice(app.Object, "status", "resources")
	for _, r := range res {
		if m, ok := r.(map[string]any); ok && m["status"] == "OutOfSync" {
			s.Differs = append(s.Differs, fmt.Sprint(m["kind"], "/", m["name"]))
		}
	}
	return s
}

// GetStatus returns what follows Git, what is compared and what is outside.
func GetStatus(ctx context.Context, cfg core.Config, d Deps) (Status, error) {
	st := Status{Apps: []AppState{}, Outside: []Item{}}
	e, err := open(cfg, d)
	if err != nil {
		return st, err
	}
	apps, err := e.ourApps(ctx)
	if err != nil || len(apps) == 0 {
		return st, err
	}
	st.On = true
	for name, app := range apps {
		st.Apps = append(st.Apps, stateOf(name, app))
	}
	sort.Slice(st.Apps, func(i, j int) bool { return st.Apps[i].Addon < st.Apps[j].Addon })
	items, err := e.collect(ctx)
	for _, it := range items {
		if _, in := apps[it.Addon]; !in {
			if it.Group != Outside {
				it.Why = "is new, set up GitOps again to take it in"
			}
			st.Outside = append(st.Outside, it)
		}
	}
	return st, err
}

// ── one add-on ────────────────────────────────────────────────────────────────

// with opens the engine for an add-on that is in GitOps.
func with(ctx context.Context, cfg core.Config, d Deps, name string) (*engine, unstructured.Unstructured, error) {
	e, err := open(cfg, d)
	if err != nil {
		return nil, unstructured.Unstructured{}, err
	}
	apps, err := e.ourApps(ctx)
	if err != nil {
		return nil, unstructured.Unstructured{}, err
	}
	app, ok := apps[name]
	if !ok {
		return nil, app, fmt.Errorf("%s is not in Git", name)
	}
	return e, app, e.login(ctx)
}

// Look compares an add-on at once.
func Look(ctx context.Context, cfg core.Config, d Deps, name string) error {
	e, err := open(cfg, d)
	if err != nil {
		return err
	}
	apps, err := e.ourApps(ctx)
	if err != nil {
		return err
	}
	for a := range apps {
		if name == "" || a == name {
			if err := e.look(ctx, a); err != nil {
				return err
			}
		}
	}
	if _, ok := apps[name]; name != "" && !ok {
		return fmt.Errorf("%s is not in Git", name)
	}
	return nil
}

// Pause stops an app from following Git until Resume.
func Pause(ctx context.Context, cfg core.Config, d Deps, name string, on bool) error {
	e, app, err := with(ctx, cfg, d, name)
	if err != nil {
		return err
	}
	if groupOf(app) != Apps {
		return fmt.Errorf("%s does not follow Git, it is compared only", name)
	}
	return e.setAuto(ctx, name, !on)
}

// Follow lets an add-on follow Git, or only be compared with it.
func Follow(ctx context.Context, cfg core.Config, d Deps, name string, on bool) error {
	if on && !MayFollow(name) {
		return fmt.Errorf("the cluster stands on %s: a mistake in Git would take it down, so it is compared only", name)
	}
	e, _, err := with(ctx, cfg, d, name)
	if err != nil {
		return err
	}
	apps, err := e.ourApps(ctx)
	if err != nil {
		return err
	}
	items, err := e.collect(ctx)
	if err != nil {
		return err
	}
	keepGroups(items, apps)
	for i, it := range items {
		if it.Addon != name {
			continue
		}
		if it.Group == Outside {
			return fmt.Errorf("%s %s", name, it.Why)
		}
		items[i].Group = map[bool]Group{true: Apps, false: Base}[on]
		if err := e.write(ctx, []Item{{Addon: name, Group: Base, Files: it.Files}}, nil); err != nil {
			return err
		}
		for _, p := range projects(items) { // it may write into the namespace from now on
			if err := e.upsert(ctx, projectsGVR, p); err != nil {
				return err
			}
		}
		return e.upsert(ctx, appsGVR, application(items[i], leaveAlone(e.d.Ignore(name))))
	}
	return fmt.Errorf("%s is not installed", name)
}

// History returns the changes of an add-on in Git, the newest first.
func History(ctx context.Context, cfg core.Config, d Deps, name string) ([]State, error) {
	e, _, err := with(ctx, cfg, d, name)
	if err != nil {
		return nil, err
	}
	return e.git.history(ctx, name)
}

// Back brings the files of an add-on back to an earlier state, as a new change
// in Git. Argo CD does the rest.
func Back(ctx context.Context, cfg core.Config, d Deps, name, rev string) error {
	e, app, err := with(ctx, cfg, d, name)
	if err != nil {
		return err
	}
	if groupOf(app) != Apps {
		return fmt.Errorf("%s does not follow Git, going back there would change nothing", name)
	}
	then, err := e.git.tree(ctx, rev)
	if err != nil {
		return fmt.Errorf("state %s: %w", rev, err)
	}
	now, err := e.git.tree(ctx, branch)
	if err != nil {
		return err
	}
	files := map[string]string{}
	for path := range then {
		if f, ok := strings.CutPrefix(path, name+"/"); ok {
			if files[f], _, err = e.git.file(ctx, path, rev); err != nil {
				return err
			}
		}
	}
	if len(files) == 0 {
		return fmt.Errorf("%s was not in Git at %s", name, rev)
	}
	list := diff(now, name, files)
	if len(list) == 0 {
		return fmt.Errorf("%s has exactly this state already", name)
	}
	if err := e.git.commit(ctx, fmt.Sprintf("%s: back to %.8s", name, rev), list); err != nil {
		return err
	}
	return e.look(ctx, name)
}

// File returns the settings of an add-on in Git: its values, or the objects.
func File(ctx context.Context, cfg core.Config, d Deps, name, file string) (content, sha string, names []string, err error) {
	e, _, err := with(ctx, cfg, d, name)
	if err != nil {
		return "", "", nil, err
	}
	have, err := e.git.tree(ctx, branch)
	if err != nil {
		return "", "", nil, err
	}
	for path := range have {
		if f, ok := strings.CutPrefix(path, name+"/"); ok {
			names = append(names, f)
		}
	}
	sort.Slice(names, func(i, j int) bool {
		if a, b := names[i] == "values.yaml", names[j] == "values.yaml"; a != b {
			return a
		}
		return names[i] < names[j]
	})
	if file == "" && len(names) > 0 {
		file = names[0]
	}
	content, sha, err = e.git.file(ctx, name+"/"+file, branch)
	return content, sha, names, err
}

// Save writes a changed file, unless a password is in it.
func Save(ctx context.Context, cfg core.Config, d Deps, name, file, content, sha string) error {
	e, app, err := with(ctx, cfg, d, name)
	if err != nil {
		return err
	}
	if groupOf(app) != Apps {
		return fmt.Errorf("%s does not follow Git, a change there would do nothing. Change it with proxkube", name)
	}
	if strings.ContainsAny(file, `/\`) || !strings.HasSuffix(file, ".yaml") {
		return fmt.Errorf("%q is not a file of %s", file, name)
	}
	pw, err := passwords(ctx, e.kube)
	if err != nil {
		return err
	}
	if err := clean(content, pw); err != nil {
		return err
	}
	if err := e.git.commit(ctx, name+": "+file+" changed with proxkube", []change{{path: name + "/" + file, text: &content, sha: sha}}); err != nil {
		return err
	}
	return e.look(ctx, name)
}

// clean refuses a file that is not valid or has a password in it.
func clean(content string, pw known) error {
	for _, doc := range strings.Split(content, "\n---") {
		var v any
		if err := yaml.Unmarshal([]byte(doc), &v); err != nil {
			return fmt.Errorf("the file is not valid: %w", err)
		}
		if bad := findSecrets(v); len(bad) > 0 {
			return fmt.Errorf("not saved, this looks like a password: %s. In Git it would stay readable for ever. Put it into a Secret and name that", short(bad))
		}
	}
	if where := pw.in(content); where != "" {
		return fmt.Errorf("not saved, the password from %s stands in it", where)
	}
	return nil
}

// Around runs something that changes an add-on directly, such as an update.
// Argo CD would undo it, so it waits, and afterwards the new state is in Git.
func Around(ctx context.Context, cfg core.Config, d Deps, name string, do func(values string) error) error {
	e, err := open(cfg, d)
	if err != nil {
		return err
	}
	apps, err := e.ourApps(ctx)
	if err != nil {
		return fmt.Errorf("gitops: %w", err)
	}
	if len(apps) == 0 { // GitOps is off
		return do("")
	}
	app, in := apps[name]
	git := e.login(ctx)
	if !in || groupOf(app) != Apps {
		// not being in Git is no reason to fail: it may be Gitea that is repaired
		if err := do(""); err != nil {
			return err
		}
		if git == nil {
			git = e.record(name, in)
		}
		if git != nil {
			e.d.Say(fmt.Sprintf("  gitops: warn: the new state of %s is not in Git: %v", name, git))
		}
		return nil
	}
	if git != nil { // nobody knows what was changed there
		return fmt.Errorf("%s follows Git, and that is not reachable: %w", name, git)
	}
	return e.aroundFollower(ctx, name, isAuto(app), do)
}

func (e *engine) aroundFollower(ctx context.Context, name string, auto bool, do func(values string) error) error {
	vals, err := e.valuesInGit(ctx, name)
	if err != nil {
		return fmt.Errorf("values of %s in Git: %w", name, err)
	}
	if auto {
		if err := e.setAuto(ctx, name, false); err != nil {
			return fmt.Errorf("gitops: %w", err)
		}
	}
	err = do(vals)
	if err == nil {
		if bad := e.record(name, true); bad != nil {
			e.d.Say(fmt.Sprintf("  gitops: warn: the new state of %s is not in Git: %v", name, bad))
			e.d.Say("  gitops: warn: it is paused, so that Argo CD does not undo the change")
			return nil
		}
	}
	if auto { // after a failure too: then Argo CD brings back what worked
		c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if bad := e.setAuto(c, name, true); bad != nil {
			e.d.Say(fmt.Sprintf("  gitops: warn: %s does not follow Git at the moment: %v", name, bad))
		}
		_ = e.look(c, name)
	}
	return err
}

// valuesInGit are the values of the chart, without the level of our own chart.
func (e *engine) valuesInGit(ctx context.Context, name string) (string, error) {
	content, _, err := e.git.file(ctx, name+"/values.yaml", branch)
	if errors.Is(err, errNotFound) { // no chart
		return "", nil
	}
	if err != nil {
		return "", err
	}
	v := map[string]any{}
	if err := yaml.Unmarshal([]byte(content), &v); err != nil {
		return "", err
	}
	for _, inner := range v {
		b, err := yaml.Marshal(inner)
		return string(b), err
	}
	return "", nil
}

// record writes the state an add-on has now. One that is new is taken in.
func (e *engine) record(name string, in bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	items, err := e.collect(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(items, func(it Item) bool { return it.Addon == name })
	if i < 0 {
		return fmt.Errorf("%s is not installed", name)
	}
	it := items[i]
	if it.Group == Outside {
		if in {
			return errors.New(it.Why)
		}
		return nil
	}
	if err := e.keepOut(ctx, it); err != nil {
		return err
	}
	have, err := e.git.tree(ctx, branch)
	if err != nil {
		return err
	}
	if list := diff(have, name, it.Files); len(list) > 0 {
		if err := e.git.commit(ctx, name+": changed with proxkube", list); err != nil {
			return err
		}
		e.d.Say("  gitops: the new state of " + name + " is in Git")
	}
	if in {
		return nil
	}
	apps, err := e.ourApps(ctx)
	if err != nil {
		return err
	}
	keepGroups(items, apps)
	for _, p := range projects(items) {
		if err := e.upsert(ctx, projectsGVR, p); err != nil {
			return err
		}
	}
	return e.connect(ctx, []Item{it}, nil)
}

// Forget takes an add-on out before it is removed.
func Forget(ctx context.Context, cfg core.Config, d Deps, name string) error {
	e, err := open(cfg, d)
	if err != nil {
		return err
	}
	apps, err := e.ourApps(ctx)
	if err != nil || len(apps) == 0 {
		return err
	}
	if name == "gitea" || name == "argocd" {
		return fmt.Errorf("GitOps needs %s. Switch that off first: proxkube gitops off", name)
	}
	app, ok := apps[name]
	if !ok {
		return nil
	}
	if err := e.dyn.Resource(appsGVR).Namespace(argoNS).Delete(ctx, app.GetName(), metav1.DeleteOptions{}); err != nil {
		return err
	}
	err = e.login(ctx)
	if err == nil {
		var have map[string]string
		if have, err = e.git.tree(ctx, branch); err == nil {
			err = e.git.commit(ctx, name+": removed", diff(have, name, nil))
		}
	}
	if err != nil { // the files alone change nothing
		e.d.Say(fmt.Sprintf("  gitops: warn: the files of %s are still in Git: %v", name, err))
	}
	return nil
}
