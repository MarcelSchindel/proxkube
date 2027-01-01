package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	pi "github.com/MarcelSchindel/proxkube/internal/addon/postinstall"
	"github.com/MarcelSchindel/proxkube/internal/apps"
	installpkg "github.com/MarcelSchindel/proxkube/internal/install"
	"github.com/MarcelSchindel/proxkube/internal/manifest"
	secretspkg "github.com/MarcelSchindel/proxkube/internal/observability/secrets"
)

// app_cmd.go — `proxkube app …`: the homelab app catalog (Jellyfin, Immich,
// Paperless-ngx, …), ready-made bundles and custom containers from an image
// or a docker-compose.yml. Each app lives in its own namespace labelled
// proxkube.io/app.

const appUsage = `usage:
  proxkube app list [--json]
  proxkube app install <name> [--yes]
  proxkube app deploy --name <name> --image <image> [--port 80]... [--volume /data[=5Gi]]... [--env KEY=VALUE]... [--yes]
  proxkube app deploy --name <name> --compose docker-compose.yml [--size 5Gi] [--yes]
  proxkube app updates [--json]              apps with a newer version
  proxkube app update <name> [--without-backup]   saves it first and goes back if the new version does not work
  proxkube app login <name> [--json]
  proxkube app remove <name> [--keep-data]`

func runAppCLI(cfg runtimeConfig, _ string, args []string) error {
	rest := collectCommandArgs(args, "app")
	sub := ""
	if len(rest) > 0 {
		sub = rest[0]
	}
	name := firstPositional(rest)
	switch sub {
	case "list", "":
		return runAppList(cfg, hasFlag(rest, "--json"))
	case "install":
		if name == "" {
			return fmt.Errorf("%s", appUsage)
		}
		return runAppInstall(cfg, name)
	case "updates":
		return runAppUpdates(cfg, hasFlag(rest, "--json"))
	case "update":
		if name == "" {
			return fmt.Errorf("%s", appUsage)
		}
		return runAppUpdate(cfg, name, hasFlag(rest, "--without-backup"))
	case "deploy":
		a, err := customAppFromFlags(rest)
		if err != nil {
			return err
		}
		return installApp(cfg, a)
	case "login":
		if name == "" {
			return fmt.Errorf("%s", appUsage)
		}
		return runAppLogin(cfg, name, hasFlag(rest, "--json"))
	case "remove":
		if name == "" {
			return fmt.Errorf("%s", appUsage)
		}
		return runAppRemove(cfg, name, hasFlag(rest, "--keep-data"))
	default:
		return fmt.Errorf("unknown app subcommand %q\n%s", sub, appUsage)
	}
}

// flagStrings returns every value of a repeatable flag.
func flagStrings(args []string, flag string) []string {
	var out []string
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			out = append(out, args[i+1])
			i++
		}
	}
	return out
}

func customAppFromFlags(args []string) (apps.App, error) {
	name := flagString(args, "--name")
	if name == "" {
		return apps.App{}, fmt.Errorf("--name is required\n%s", appUsage)
	}
	if _, ok := apps.Find(apps.SanitizeName(name)); ok {
		return apps.App{}, fmt.Errorf("%q is a catalog app – use: proxkube app install %s", name, apps.SanitizeName(name))
	}
	if addonByName(apps.SanitizeName(name)) != nil {
		return apps.App{}, fmt.Errorf("%q is a proxkube addon – choose another name", name)
	}
	opts := apps.CustomOptions{VolumeSize: flagString(args, "--size")}
	if file := flagString(args, "--compose"); file != "" {
		data, err := os.ReadFile(file)
		if err != nil {
			return apps.App{}, err
		}
		a, warns, err := apps.FromCompose(name, data, opts)
		for _, w := range warns {
			fmt.Println("  note: " + w)
		}
		return a, err
	}
	image := flagString(args, "--image")
	if image == "" {
		return apps.App{}, fmt.Errorf("--image or --compose is required\n%s", appUsage)
	}
	var ports []int
	for _, p := range flagStrings(args, "--port") {
		n, err := strconv.Atoi(p)
		if err != nil {
			return apps.App{}, fmt.Errorf("--port %q: not a number", p)
		}
		ports = append(ports, n)
	}
	return apps.FromImage(name, image, ports, flagStrings(args, "--volume"), flagStrings(args, "--env"), opts)
}

// runAppCatalog prints catalog and bundles without touching a cluster (setup
// wizard of proxkube Desktop, before the first cluster exists).
func runAppCatalog() error {
	b, err := json.MarshalIndent(map[string]any{"apps": apps.Catalog(), "bundles": apps.Bundles()}, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}

// ── list ──────────────────────────────────────────────────────────────────────

type appListEntry struct {
	apps.App
	Installed bool   `json:"installed"`
	Ready     bool   `json:"ready"`
	Pods      string `json:"pods,omitempty"` // "2/3" ready deployments
	URL       string `json:"url,omitempty"`
}

type appListJSON struct {
	Apps    []appListEntry `json:"apps"`
	Bundles []apps.Bundle  `json:"bundles"`
	FreeMiB int64          `json:"freeMiB"` // free node memory (-1 = unknown)
}

func runAppList(cfg runtimeConfig, asJSON bool) error {
	out := gatherApps(cfg)
	if asJSON {
		b, err := json.MarshalIndent(out, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(b))
		return nil
	}
	for _, a := range out.Apps {
		state := "-"
		if a.Installed {
			state = "installed"
			if !a.Ready {
				state = "starting " + a.Pods
			}
		}
		fmt.Printf("%-16s %-12s %5d MiB  %-18s %s\n", a.Name, a.Category, a.MemMiB, state, a.URL)
	}
	fmt.Println()
	for _, b := range out.Bundles {
		fmt.Printf("bundle %-14s %s\n", b.Name, strings.Join(b.Items, ", "))
	}
	if out.FreeMiB >= 0 {
		fmt.Printf("\nfree cluster memory: %d MiB\n", out.FreeMiB)
	}
	return nil
}

func gatherApps(cfg runtimeConfig) appListJSON {
	out := appListJSON{Bundles: apps.Bundles(), FreeMiB: -1}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client, err := newKubernetesClient(cfg)
	if err != nil {
		for _, a := range apps.Catalog() {
			out.Apps = append(out.Apps, appListEntry{App: a})
		}
		return out
	}
	out.FreeMiB = freeNodeMiB(ctx, client)
	installed := installedApps(ctx, client)
	for _, a := range apps.Catalog() {
		e := appListEntry{App: a}
		switch {
		case a.Addon:
			e.Installed = addonAlreadyRunning(ctx, client, a.Name)
			e.Ready = e.Installed
		case installed[a.Name].Name != "":
			fillAppStatus(ctx, cfg, client, &e)
		}
		out.Apps = append(out.Apps, e)
		delete(installed, a.Name)
	}
	for _, a := range installed { // custom apps
		e := appListEntry{App: a}
		fillAppStatus(ctx, cfg, client, &e)
		out.Apps = append(out.Apps, e)
	}
	return out
}

// freeNodeMiB is the free memory of all nodes together, -1 when unknown.
func freeNodeMiB(ctx context.Context, client kubernetes.Interface) int64 {
	nodes, err := collectNodeMemory(ctx, client)
	if err != nil {
		return -1
	}
	var free int64
	for _, n := range nodes {
		if f := n.Allocatable - n.Used; f > 0 {
			free += f / mib
		}
	}
	return free
}

// installedApps returns the apps whose namespace carries proxkube.io/app.
// Custom apps come back from the spec stored on the namespace.
func installedApps(ctx context.Context, client kubernetes.Interface) map[string]apps.App {
	res := map[string]apps.App{}
	nss, err := client.CoreV1().Namespaces().List(ctx, metav1.ListOptions{LabelSelector: apps.LabelApp})
	if err != nil {
		return res
	}
	for _, ns := range nss.Items {
		if a, ok := apps.Find(ns.Name); ok {
			res[ns.Name] = a
			continue
		}
		var a apps.App
		if spec := ns.Annotations[apps.AnnotationCustom]; spec != "" && json.Unmarshal([]byte(spec), &a) == nil {
			res[ns.Name] = a
		} else {
			res[ns.Name] = apps.App{Name: ns.Name, Label: ns.Name, Category: "Eigene", Custom: true}
		}
	}
	return res
}

func fillAppStatus(ctx context.Context, cfg runtimeConfig, client kubernetes.Interface, e *appListEntry) {
	e.Installed = true
	deps, err := client.AppsV1().Deployments(e.Name).List(ctx, metav1.ListOptions{LabelSelector: apps.LabelApp + "=" + e.Name})
	if err == nil {
		ready := 0
		for _, d := range deps.Items {
			if d.Status.ReadyReplicas > 0 {
				ready++
			}
		}
		e.Pods = fmt.Sprintf("%d/%d", ready, len(deps.Items))
		e.Ready = len(deps.Items) > 0 && ready == len(deps.Items)
	}
	if host, err := kubectlRun(cfg, "get", "ingress", e.Name, "-n", e.Name, "-o", "jsonpath={.spec.rules[0].host}"); err == nil && strings.TrimSpace(host) != "" {
		e.URL = "https://" + strings.TrimSpace(host)
	}
}

// ── install ───────────────────────────────────────────────────────────────────

func runAppInstall(cfg runtimeConfig, name string) error {
	a, ok := apps.Find(name)
	if !ok {
		if addonByName(name) != nil {
			return runAddonInstall(cfg, name, true) // bundles also name addons
		}
		return fmt.Errorf("unknown app %q – see: proxkube app list", name)
	}
	if a.Addon {
		return runAddonInstall(cfg, a.Name, true)
	}
	return installApp(cfg, a)
}

// openForNodes: an isolated app must still answer when proxkube asks it through
// the API server, for example after an update.
func openForNodes(cfg runtimeConfig, app string, isolated bool) {
	if !isolated {
		return
	}
	if err := pi.AllowNodes(cfg); err != nil {
		fmt.Printf("  %s: warn: network rule for the nodes: %v\n", app, err)
	}
}

func installApp(cfg runtimeConfig, a apps.App) error {
	if err := apps.Validate(a); err != nil {
		return err
	}
	if err := checkAppFits(cfg, a); err != nil {
		return err
	}

	a = keepMajor(cfg, a)
	deps := buildPostInstallDeps()
	opts := apps.Options{StorageClass: pi.StorageClassForAddon(deps, cfg, "APPS_STORAGE_CLASS"),
		Isolate: installpkg.Hardened(cfg) && envBool(cfg, "NETWORK_POLICIES_ENABLED", true)}
	if domain := pi.ClusterDomain(cfg); domain != "" && a.Web != "" {
		opts.FQDN = a.Name + "." + domain
	}
	out, err := apps.Render(a, opts)
	if err != nil {
		return err
	}
	// the secret first, so the containers find it on their first start
	pi.EnsureNamespace(cfg, a.Name)
	if _, err := ensureAppSecrets(cfg, a); err != nil {
		return err
	}
	fmt.Printf("  %s: applying namespace, volumes, deployments, services\n", a.Name)
	if err := pi.KubectlApply(cfg, out); err != nil {
		return fmt.Errorf("apply %s: %w", a.Name, err)
	}
	openForNodes(cfg, a.Name, opts.Isolate)
	if opts.FQDN != "" {
		applyAppIngress(cfg, deps, a, opts.FQDN)
	}
	// images like Immich are ~1 GB: give the first pull time
	for _, d := range apps.Deployments(a) {
		fmt.Printf("  %s: waiting for %s …\n", a.Name, d)
		if err := pi.WaitForDeploymentReady(cfg, a.Name, d, 15*time.Minute); err != nil {
			return fmt.Errorf("%s did not become ready: %w (details: proxkube Desktop → Architektur, or kubectl -n %s get pods)", d, err, a.Name)
		}
	}
	fmt.Printf("  %s: ready\n", a.Name)
	syncBackupApps(cfg)
	if opts.FQDN != "" {
		fmt.Printf("  URL: https://%s\n", opts.FQDN)
	}
	if a.Login != "" {
		fmt.Println("  Login: " + apps.LoginHint(a))
	}
	if uptimeKumaInstalled(cfg) && a.Web != "" {
		if err := pi.UptimeKumaSyncMonitors(deps, cfg); err != nil {
			fmt.Printf("  uptime-kuma: warn: monitor sync: %v\n", err)
		}
	}
	return nil
}

// checkAppFits refuses a name taken by a foreign namespace and a new app that
// would not fit into the free node memory.
func checkAppFits(cfg runtimeConfig, a apps.App) error {
	client, err := newKubernetesClient(cfg)
	if err != nil {
		return fmt.Errorf("cluster not reachable: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if ns, err := client.CoreV1().Namespaces().Get(ctx, a.Name, metav1.GetOptions{}); err == nil {
		if ns.Labels[apps.LabelApp] != a.Name {
			return fmt.Errorf("namespace %q already exists and does not belong to an app – choose another name", a.Name)
		}
		return nil // reinstall/update: its memory is already in use
	}
	if os.Getenv("PKGO_SKIP_MEMORY_CHECK") == "1" {
		return nil
	}
	nodes, err := collectNodeMemory(ctx, client)
	if err != nil {
		return nil
	}
	if reason := memoryShortfall(a.Name, a.MemMiB, nodes); reason != "" {
		return fmt.Errorf("%s", reason)
	}
	return nil
}

func applyAppIngress(cfg runtimeConfig, deps *pi.Deps, a apps.App, fqdn string) {
	fmt.Printf("  %s: creating Ingress for %s\n", a.Name, fqdn)
	if err := pi.ManifestApply(cfg, manifest.SimpleIngress, manifest.IngressVars{
		Name: a.Name, Namespace: a.Name, FQDN: fqdn, ServiceName: a.Web, ServicePort: a.WebPort,
		IngressClassName: pi.AddonIngressClassFor(deps, cfg, a.Name),
		IssuerAnnotation: pi.IssuerAnnotation(cfg),
		EDNSAnnotation:   pi.ExternalDNSAnnotationFor(deps, cfg, fqdn, a.Name),
		TLSSection:       pi.TLSSection(cfg, fqdn),
	}); err != nil {
		fmt.Printf("  %s: warn: ingress: %v\n", a.Name, err)
	}
}

// ensureAppSecrets keeps existing values (the database already uses them)
// and generates the missing ones.
func ensureAppSecrets(cfg runtimeConfig, a apps.App) (map[string]string, error) {
	vals := readAppSecrets(cfg, a.Name)
	if len(a.Secrets) == 0 {
		return vals, nil
	}
	changed := false
	for _, k := range a.Secrets {
		if vals[k] == "" {
			vals[k] = pi.RandPass(24)
			changed = true
		}
	}
	if changed {
		if err := pi.CreateOrUpdateSecret(cfg, a.Name, apps.SecretName(a.Name), vals); err != nil {
			return vals, fmt.Errorf("secret %s: %w", apps.SecretName(a.Name), err)
		}
	}
	return vals, nil
}

func readAppSecrets(cfg runtimeConfig, name string) map[string]string {
	vals := map[string]string{}
	raw, err := kubectlRun(cfg, "get", "secret", apps.SecretName(name), "-n", name, "-o", "jsonpath={.data}")
	if err != nil || strings.TrimSpace(raw) == "" {
		return vals
	}
	var data map[string]string
	if json.Unmarshal([]byte(raw), &data) != nil {
		return vals
	}
	for k, v := range data {
		if b, err := base64.StdEncoding.DecodeString(v); err == nil {
			vals[k] = string(b)
		}
	}
	return vals
}

// appLogins returns how to get into each installed app.
func appLogins(cfg runtimeConfig) []secretspkg.App {
	client, err := newKubernetesClient(cfg)
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	installed := installedApps(ctx, client)
	out := make([]secretspkg.App, 0, len(installed))
	for name, a := range installed {
		if a.Addon {
			continue
		}
		l := secretspkg.App{Name: name, Label: a.Label, Service: a.Web, Port: a.WebPort}
		if strings.Contains(a.Login, "{") {
			vals := readAppSecrets(cfg, name)
			if l.User, l.Password = apps.Credentials(a, vals); l.Password == "" {
				l.Login = apps.LoginText(a, vals)
			}
		} else {
			l.Login = a.Login
		}
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Label < out[j].Label })
	return out
}

// ── login / remove ────────────────────────────────────────────────────────────

func runAppLogin(cfg runtimeConfig, name string, asJSON bool) error {
	a, ok := apps.Find(name)
	if !ok {
		client, err := newKubernetesClient(cfg)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if a, ok = installedApps(ctx, client)[name]; !ok {
			return fmt.Errorf("app %q is not installed", name)
		}
	}
	secrets := readAppSecrets(cfg, name)
	text := apps.LoginText(a, secrets)
	if asJSON {
		user, password := apps.Credentials(a, secrets)
		b, _ := json.Marshal(map[string]string{"app": name, "login": text, "user": user, "password": password})
		fmt.Println(string(b))
		return nil
	}
	fmt.Println(text)
	return nil
}

func runAppRemove(cfg runtimeConfig, name string, keepData bool) error {
	if a, ok := apps.Find(name); ok && a.Addon {
		return runAddonRemoveNoConfirm(cfg, name)
	}
	label, err := kubectlRun(cfg, "get", "namespace", name, "-o", "jsonpath={.metadata.labels.proxkube\\.io/app}")
	if err != nil || strings.TrimSpace(label) != name {
		return fmt.Errorf("app %q is not installed", name)
	}
	return withoutMonitors(cfg, name, func() error { return deleteApp(cfg, name, keepData) })
}

func deleteApp(cfg runtimeConfig, name string, keepData bool) error {
	if keepData {
		// volumes and the secret stay: a later install picks them up again
		fmt.Printf("  %s: removing deployments, services and ingress (volumes are kept)\n", name)
		if out, err := kubectlRun(cfg, "delete", "deployment,service,ingress", "-n", name, "-l", apps.LabelApp+"="+name, "--ignore-not-found"); err != nil {
			return fmt.Errorf("%w: %s", err, out)
		}
		_, _ = kubectlRun(cfg, "delete", "ingress", name, "-n", name, "--ignore-not-found")
		return nil
	}
	fmt.Printf("  %s: deleting namespace with all data\n", name)
	if out, err := kubectlRunTimeout(cfg, 5*time.Minute, "delete", "namespace", name, "--wait=true"); err != nil {
		return fmt.Errorf("%w: %s", err, out)
	}
	syncBackupApps(cfg)
	fmt.Printf("  %s: removed\n", name)
	return nil
}

// appMonitors gives every installed app with a web port a Uptime Kuma monitor.
func appMonitors(cfg runtimeConfig, domain string) []pi.UKMonitor {
	client, err := newKubernetesClient(cfg)
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var out []pi.UKMonitor
	for name, a := range installedApps(ctx, client) {
		if a.Web == "" || a.WebPort == 0 {
			continue
		}
		label := a.Label
		if label == "" {
			label = name
		}
		m := pi.UKMonitor{Name: label, Addon: name, Intern: fmt.Sprintf("http://%s.%s.svc.cluster.local:%d", a.Web, name, a.WebPort)}
		if domain != "" {
			m.Extern = "https://" + name + "." + domain
		}
		out = append(out, m)
	}
	return out
}
