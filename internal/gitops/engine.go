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
	Ignore func(addon string) []Ignored
	Say    func(string)
}

type engine struct {
	cfg  core.Config
	d    Deps
	kube kubernetes.Interface
	dyn  dynamic.Interface
	git  *repo
	tool tool
	apps map[string]AppState // what is in GitOps, from collect
	have map[string]string   // the files in Git, from collect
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
	reader      = "proxkube-reader"
)

// loggedIn reports whether the token from last time still works.
func (e *engine) loggedIn(ctx context.Context) bool {
	s, err := e.kube.CoreV1().Secrets("gitea").Get(ctx, tokenSecret, metav1.GetOptions{})
	if err != nil {
		return false
	}
	e.git.token = string(s.Data["token"])
	if e.git.token != "" && e.git.call(ctx, "GET", "/user", nil, nil) != nil {
		e.git.token = ""
	}
	return e.git.token != ""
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

// readOnly gives the tool an account of its own that can read this one
// repository and nothing else.
func (e *engine) readOnly(ctx context.Context) error {
	ns, _, _ := e.tool.access("")
	if s, err := e.kube.CoreV1().Secrets(ns).Get(ctx, repoSecret, metav1.GetOptions{}); err == nil {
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
		return fmt.Errorf("account of %s in Gitea: %w", e.tool.title(), err)
	}
	if err := e.git.call(ctx, "PUT", repoAPI+"/collaborators/"+reader, map[string]any{"permission": "read"}, nil); err != nil {
		return err
	}
	token, err := e.newToken(ctx, reader, "read:repository")
	if err != nil {
		return err
	}
	_, data, labels := e.tool.access(token)
	return e.putSecret(ctx, ns, repoSecret, data, labels)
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

// start finds the tool and checks that everything is there.
func (e *engine) start(ctx context.Context, want string) error {
	if _, err := e.kube.CoreV1().Namespaces().Get(ctx, "gitea", metav1.GetOptions{}); apierrors.IsNotFound(err) {
		return errors.New("Gitea is not installed: proxkube addon install gitea") //nolint:staticcheck // a name
	} else if err != nil {
		return err
	}
	_, err := e.pick(ctx, want)
	return err
}

// Preview is what Setup would do.
type Preview struct {
	Tool  string   `json:"tool"`  // argocd or flux
	Tools []string `json:"tools"` // the ones that are installed
	On    bool     `json:"on"`
	Items []Item   `json:"items"`
}

// Plan tells what Setup would do, and changes nothing.
func Plan(ctx context.Context, cfg core.Config, d Deps, want string) (Preview, error) {
	p := Preview{Tools: []string{}, Items: []Item{}}
	e, err := open(cfg, d)
	if err != nil {
		return p, err
	}
	if err := e.start(ctx, want); err != nil {
		return p, err
	}
	e.loggedIn(ctx) // a preview makes no token, without one everything counts as new
	if p.Items, err = e.collect(ctx); err != nil {
		return p, err
	}
	for i, it := range p.Items {
		if e.apps[it.Addon].Group != Apps {
			p.Items[i].Changes = len(diff(e.have, it.Addon, it.Files))
		}
	}
	p.Tool, p.On = e.tool.addon(), len(e.apps) > 0
	for _, t := range []tool{&argoTool{e}, &fluxTool{e}} {
		if _, err := e.kube.CoreV1().Namespaces().Get(ctx, t.ns(), metav1.GetOptions{}); err == nil {
			p.Tools = append(p.Tools, t.addon())
		}
	}
	return p, nil
}

// Setup writes the repository and connects the tool. It can be repeated.
func Setup(ctx context.Context, cfg core.Config, d Deps, want string) error {
	e, err := open(cfg, d)
	if err != nil {
		return err
	}
	if err := e.start(ctx, want); err != nil {
		return err
	}
	e.d.Say("→ Repository " + org + "/" + repoName + " in Gitea")
	if err := e.login(ctx); err != nil {
		return err
	}
	if err := e.git.ensure(ctx); err != nil {
		return err
	}
	e.d.Say("→ Looking at the add-ons")
	items, err := e.collect(ctx)
	if err != nil {
		return err
	}
	if err := e.write(ctx, items); err != nil {
		return err
	}
	e.d.Say("→ " + e.tool.title() + " may read it, and nothing else")
	if err := e.readOnly(ctx); err != nil {
		return err
	}
	if err := e.tool.prepare(ctx, items); err != nil {
		return err
	}
	if err := e.connect(ctx, items); err != nil {
		return err
	}
	return e.wait(ctx, items)
}

const readme = `# What runs in this cluster

Written by proxkube, applied by Argo CD or Flux. There is a directory for every add-on.

- **Apps** follow this repository by themselves: change a file, and the cluster
  follows within three minutes.
- **What the cluster stands on** is compared only. You see when it differs, and
  nothing here changes it.
- **There are no passwords here**, and none may be added. They are Secrets in
  the cluster, the files only name them.
- **Nothing is deleted** in the cluster when something is missing here.

An earlier state is an older commit: GitOps → History in proxkube, or git revert.
`

// Messages of changes that proxkube made by itself, not for somebody.
const (
	wholeState = "State of the cluster: "
	recorded   = ": changed with proxkube"
)

// write brings the files up to date. What an app that follows Git has there
// counts more than the cluster.
func (e *engine) write(ctx context.Context, items []Item) error {
	have := e.have
	var list []change
	if have["README.md"] != blobSHA(readme) {
		text := readme
		list = append(list, change{path: "README.md", text: &text, sha: have["README.md"]})
	}
	var names []string
	for _, it := range items {
		if e.apps[it.Addon].Group == Apps || it.Group == Outside {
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
	if err := e.git.commit(ctx, wholeState+strings.Join(names, ", "), list); err != nil {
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

func (e *engine) connect(ctx context.Context, items []Item) error {
	for _, it := range items {
		if it.Group == Outside {
			e.d.Say(fmt.Sprintf("  · %s stays outside, it %s", it.Addon, it.Why))
			continue
		}
		if err := e.keepOut(ctx, it); err != nil {
			return err
		}
		was, known := e.apps[it.Addon]
		if err := e.tool.put(ctx, it, known && was.Group == Apps && !was.Auto); err != nil { // paused stays paused
			return err
		}
		e.d.Say(fmt.Sprintf("  ✓ %s %s", it.Addon, map[Group]string{Apps: "follows Git", Base: "is compared"}[it.Group]))
	}
	return nil
}

// wait gives the apps time to settle. One that differs is no failure of the
// setup, it is shown.
func (e *engine) wait(ctx context.Context, items []Item) error {
	e.d.Say("→ " + e.tool.title() + " compares")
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
	apps, err := e.tool.list(ctx)
	if err != nil {
		return []string{err.Error()}
	}
	var open []string
	for _, it := range items {
		s, ok := apps[it.Addon]
		if ok && it.Group == Apps && s.Auto && (s.Sync != "Synced" || s.Health != "Healthy") {
			open = append(open, it.Addon)
		}
	}
	return open
}

// Off disconnects the tool. All apps keep running as they are, and the
// repository stays.
func Off(ctx context.Context, cfg core.Config, d Deps) error {
	e, err := open(cfg, d)
	if err != nil {
		return err
	}
	on, err := e.pick(ctx, "")
	if !on {
		if errors.As(err, new(errMissing)) || err == nil {
			e.d.Say("GitOps is off already")
			return nil
		}
		return err
	}
	apps, err := e.tool.list(ctx)
	if err != nil {
		return err
	}
	for name := range apps {
		if err := e.tool.drop(ctx, name); err != nil {
			return err
		}
	}
	if err := e.tool.end(ctx); err != nil {
		return err
	}
	ns, _, _ := e.tool.access("")
	if err := e.kube.CoreV1().Secrets(ns).Delete(ctx, repoSecret, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	e.d.Say(fmt.Sprintf("✓ GitOps is off. %d add-ons keep running as they are, the repository stays in Gitea.", len(apps)))
	return nil
}

// ── what it looks like now ────────────────────────────────────────────────────

// AppState is an add-on as the tool sees it.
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
	Tool    string     `json:"tool"` // argocd or flux
	Apps    []AppState `json:"apps"`
	Outside []Item     `json:"outside"`
}

func text(o map[string]any, path ...string) string {
	s, _, _ := unstructured.NestedString(o, path...)
	return s
}

// GetStatus returns what follows Git, what is compared and what is outside.
func GetStatus(ctx context.Context, cfg core.Config, d Deps) (Status, error) {
	st := Status{Apps: []AppState{}, Outside: []Item{}}
	e, err := open(cfg, d)
	if err != nil {
		return st, err
	}
	on, err := e.pick(ctx, "")
	if errors.As(err, new(errMissing)) {
		return st, nil
	}
	if err != nil || !on {
		return st, err
	}
	st.On, st.Tool = true, e.tool.addon()
	e.loggedIn(ctx)
	items, err := e.collect(ctx)
	if err != nil {
		return st, err
	}
	for _, it := range items {
		s, in := e.apps[it.Addon]
		if !in {
			if it.Group != Outside {
				it.Why = "is new, set up GitOps again to take it in"
			}
			st.Outside = append(st.Outside, it)
			continue
		}
		if s.Group == Base && s.Sync == "" && it.Group != Outside && e.git.token != "" { // Flux does not compare it
			s.Sync = map[bool]string{true: "Synced", false: "OutOfSync"}[it.same]
		}
		st.Apps = append(st.Apps, s)
	}
	return st, nil
}

// ── one add-on ────────────────────────────────────────────────────────────────

// with opens the engine for an add-on that is in GitOps.
func with(ctx context.Context, cfg core.Config, d Deps, name string) (*engine, AppState, error) {
	e, err := open(cfg, d)
	if err != nil {
		return nil, AppState{}, err
	}
	if _, err := e.pick(ctx, ""); err != nil {
		return nil, AppState{}, err
	}
	if e.apps, err = e.tool.list(ctx); err != nil {
		return nil, AppState{}, err
	}
	app, ok := e.apps[name]
	if !ok && name != "" {
		return nil, app, fmt.Errorf("%s is not in Git", name)
	}
	return e, app, e.login(ctx)
}

// Look compares an add-on at once, or all of them.
func Look(ctx context.Context, cfg core.Config, d Deps, name string) error {
	e, _, err := with(ctx, cfg, d, name)
	if err != nil {
		return err
	}
	for a := range e.apps {
		if name == "" || a == name {
			if err := e.tool.look(ctx, a); err != nil {
				return err
			}
		}
	}
	return nil
}

// Pause stops an app from following Git until it is switched off again.
func Pause(ctx context.Context, cfg core.Config, d Deps, name string, on bool) error {
	e, app, err := with(ctx, cfg, d, name)
	if err != nil {
		return err
	}
	if app.Group != Apps {
		return fmt.Errorf("%s does not follow Git, it is compared only", name)
	}
	return e.tool.pause(ctx, name, on)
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
	items, err := e.collect(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(items, func(it Item) bool { return it.Addon == name })
	if i < 0 {
		return fmt.Errorf("%s is not installed", name)
	}
	if items[i].Group == Outside {
		return fmt.Errorf("%s %s", name, items[i].Why)
	}
	if on { // it starts with what runs now
		if err := e.write(ctx, items[i:i+1]); err != nil {
			return err
		}
	}
	items[i].Group = map[bool]Group{true: Apps, false: Base}[on]
	if err := e.tool.prepare(ctx, items); err != nil {
		return err
	}
	return e.tool.put(ctx, items[i], false)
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
// in Git. The tool does the rest.
func Back(ctx context.Context, cfg core.Config, d Deps, name, rev string) error {
	e, app, err := with(ctx, cfg, d, name)
	if err != nil {
		return err
	}
	if app.Group != Apps {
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
	if old, ok := readChart(files); ok { // the state of Helm did not go back
		main := mainFile(files)
		text, _, err := e.git.file(ctx, name+"/"+main, branch)
		if err != nil {
			return err
		}
		if cur, ok := readChart(map[string]string{main: text, "values.yaml": "{}"}); ok && old.stamp != "" {
			files[main] = strings.Replace(files[main], old.stamp, cur.stamp, 1)
		}
	}
	list := diff(now, name, files)
	if len(list) == 0 {
		return fmt.Errorf("%s has exactly this state already", name)
	}
	if err := e.git.commit(ctx, fmt.Sprintf("%s: back to %.8s", name, rev), list); err != nil {
		return err
	}
	return e.tool.look(ctx, name)
}

func mainFile(files map[string]string) string {
	if _, ok := files[releaseFile]; ok {
		return releaseFile
	}
	return "Chart.yaml"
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
		if a, b := names[i] == "values.yaml", names[j] == "values.yaml"; a != b { // the one people want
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
	if app.Group != Apps {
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
	return e.tool.look(ctx, name)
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

// Values are what an add-on has in Git, for an update. What somebody has changed
// there counts more than what proxkube brings, the rest may be renewed.
type Values struct {
	In      bool   // it follows Git and has a chart
	Ours    string // as proxkube wrote them
	Changed string // what was changed since
}

// Around runs something that changes an add-on directly, such as an update.
// GitOps would undo it, so it waits, and afterwards the new state is in Git.
func Around(ctx context.Context, cfg core.Config, d Deps, name string, do func(v Values) error) error {
	e, err := open(cfg, d)
	if err != nil {
		return err
	}
	on, err := e.pick(ctx, "")
	if errors.As(err, new(errMissing)) || err == nil && !on { // GitOps is off
		return do(Values{})
	}
	if err == nil {
		e.apps, err = e.tool.list(ctx)
	}
	if err != nil {
		return fmt.Errorf("gitops: %w", err)
	}
	app, in := e.apps[name]
	git := e.login(ctx)
	if !in || app.Group != Apps {
		// not being in Git is no reason to fail: it may be Gitea that is repaired
		if err := do(Values{}); err != nil {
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
	return e.aroundFollower(ctx, name, app.Auto, do)
}

func (e *engine) aroundFollower(ctx context.Context, name string, auto bool, do func(v Values) error) error {
	vals, err := e.valuesInGit(ctx, name)
	if err != nil {
		return fmt.Errorf("values of %s in Git: %w", name, err)
	}
	if auto {
		if err := e.tool.pause(ctx, name, true); err != nil {
			return fmt.Errorf("gitops: %w", err)
		}
	}
	if err := e.helmDone(ctx, name); err != nil {
		return err
	}
	err = do(vals)
	if err == nil {
		if bad := e.record(name, true); bad != nil {
			e.d.Say(fmt.Sprintf("  gitops: warn: the new state of %s is not in Git: %v", name, bad))
			e.d.Say("  gitops: warn: it is paused, so that " + e.tool.title() + " does not undo the change")
			return nil
		}
	}
	if auto { // after a failure too: then the tool brings back what worked
		c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if bad := e.tool.pause(c, name, false); bad != nil {
			e.d.Say(fmt.Sprintf("  gitops: warn: %s does not follow Git at the moment: %v", name, bad))
		}
		_ = e.tool.look(c, name)
	}
	return err
}

// helmDone waits for an upgrade that Flux has begun before it was paused. Helm
// refuses a second one at the same time.
func (e *engine) helmDone(ctx context.Context, name string) error {
	d := addon.ByName(name)
	if d == nil || d.HelmRelease == "" || e.tool.addon() != "flux" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	for quiet := 0; quiet < 3; { // it may be about to begin
		select {
		case <-ctx.Done():
			return fmt.Errorf("an upgrade of %s is still running: %w", name, ctx.Err())
		case <-time.After(time.Second):
		}
		list, err := e.kube.CoreV1().Secrets(d.HelmNamespace).List(ctx, metav1.ListOptions{LabelSelector: "owner=helm,name=" + d.HelmRelease + ",status in (pending-install,pending-upgrade,pending-rollback)"})
		if err != nil {
			return err
		}
		if quiet++; len(list.Items) > 0 {
			quiet = 0
		}
	}
	return nil
}

// valuesInGit splits the values of the chart into what proxkube wrote and what
// was changed since.
func (e *engine) valuesInGit(ctx context.Context, name string) (v Values, err error) {
	now, ok, err := e.chartAt(ctx, name, branch)
	if err != nil || !ok {
		return v, err
	}
	list, err := e.git.history(ctx, name)
	if err != nil {
		return v, err
	}
	was := map[string]any{} // without a state of proxkube all of it is from somebody
	for _, h := range list {
		if h.Message == name+recorded || strings.HasPrefix(h.Message, wholeState) {
			if c, ok, err := e.chartAt(ctx, name, h.Rev); err != nil {
				return v, err
			} else if ok {
				was = c.values
			}
			break
		}
	}
	ours, changed := split(was, now.values)
	a, err1 := yaml.Marshal(ours)
	b, err2 := yaml.Marshal(changed)
	return Values{In: true, Ours: string(a), Changed: string(b)}, errors.Join(err1, err2)
}

func (e *engine) chartAt(ctx context.Context, name, rev string) (c chartState, ok bool, err error) {
	if e.have, err = e.git.tree(ctx, rev); err != nil {
		return c, false, err
	}
	files, err := e.filesInGit(ctx, name, rev)
	if err != nil {
		return c, false, err
	}
	c, ok = readChart(files)
	return c, ok, nil
}

// split divides now into what is still as it was, and what is different or new.
// What is gone is in neither: then the default of the chart counts again.
func split(was, now map[string]any) (same, changed map[string]any) {
	same, changed = map[string]any{}, map[string]any{}
	for k, n := range now {
		w, there := was[k]
		wm, ok1 := w.(map[string]any)
		nm, ok2 := n.(map[string]any)
		switch {
		case there && ok1 && ok2 && len(nm) > 0:
			s, c := split(wm, nm)
			if len(s) > 0 {
				same[k] = s
			}
			if len(c) > 0 {
				changed[k] = c
			}
		case there && equal(map[string]any{"": w}, map[string]any{"": n}):
			same[k] = n
		default:
			changed[k] = n
		}
	}
	return same, changed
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
	if list := diff(e.have, name, it.Files); len(list) > 0 {
		if err := e.git.commit(ctx, name+recorded, list); err != nil {
			return err
		}
		e.d.Say("  gitops: the new state of " + name + " is in Git")
	}
	if in {
		return nil
	}
	if err := e.tool.prepare(ctx, items); err != nil {
		return err
	}
	return e.connect(ctx, []Item{it})
}

// Forget takes an add-on out before it is removed.
func Forget(ctx context.Context, cfg core.Config, d Deps, name string) error {
	e, err := open(cfg, d)
	if err != nil {
		return err
	}
	on, err := e.pick(ctx, "")
	if errors.As(err, new(errMissing)) || err == nil && !on {
		return nil
	}
	if err != nil {
		return err
	}
	if name == "gitea" || name == e.tool.addon() {
		return fmt.Errorf("GitOps needs %s. Switch that off first: proxkube gitops off", name)
	}
	apps, err := e.tool.list(ctx)
	if err != nil {
		return err
	}
	if _, ok := apps[name]; !ok {
		return nil
	}
	if err := e.tool.drop(ctx, name); err != nil {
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
