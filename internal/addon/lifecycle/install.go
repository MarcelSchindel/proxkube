package lifecycle

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	addonpkg "github.com/MarcelSchindel/proxkube/internal/addon"
	"github.com/MarcelSchindel/proxkube/internal/addon/values"
	"github.com/MarcelSchindel/proxkube/internal/core"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apiextensions-api/pkg/client/clientset/clientset"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

// RunAddonInstall installs the named addon via Helm or raw manifests.
func RunAddonInstall(deps *Deps, cfg core.Config, addonName string, hasAddon bool) error {
	if !hasAddon {
		return fmt.Errorf("usage: proxkube --config <env> addon install <name>")
	}
	if err := deps.BlockIfGitopsEnforced(cfg, "install", addonName); err != nil {
		return err
	}
	if !AddonNameValid(addonName) {
		return fmt.Errorf("unknown addon '%s'", addonName)
	}

	if handled, err := deps.RunManifestOnlyAddon(cfg, addonName); handled {
		return err
	}

	release, ns, ok := AddonHelmInfo(addonName)
	if !ok {
		return fmt.Errorf("native addon install for '%s' is not implemented yet (non-helm/manual addon)", addonName)
	}
	chart := ChartRefForAddon(addonName)
	if chart == "" {
		return fmt.Errorf("missing chart reference for addon '%s'", addonName)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()

	args, cleanup, err := PrepareHelmInstallArgs(deps, ctx, cfg, addonName, release, ns, chart)
	if cleanup != nil {
		defer cleanup()
	}
	if err != nil {
		return err
	}

	if addonName == "tailscale" {
		return installTailscaleWithRetry(deps, ctx, cfg, addonName, ns, args)
	}
	return installAddonViaHelmStream(deps, ctx, cfg, addonName, ns, args)
}

// PrepareHelmInstallArgs sets up the Helm repo, runs pre-install hooks, and
// builds the full argument slice for `helm upgrade --install`. cleanup (if
// non-nil) removes any temp files created for --values.
func PrepareHelmInstallArgs(deps *Deps, ctx context.Context, cfg core.Config, addonName, release, ns, chart string) (args []string, cleanup func(), err error) {
	if err = EnsureHelmRepo(ctx, chart); err != nil {
		return nil, nil, err
	}
	if err = RunHelm(ctx, "repo", "update"); err != nil {
		return nil, nil, err
	}
	if err = deps.AddonPreInstall(cfg, addonName); err != nil {
		return nil, nil, err
	}

	fmt.Printf("Installing addon: %s\n", addonName)
	gen, err := GeneratedValues(cfg, addonName)
	if err != nil {
		return nil, nil, err
	}
	args = make([]string, 0, 12+len(gen.OtherArgs))
	args = append(args,
		"upgrade", "--install", release, chart,
		"-n", ns, "--create-namespace",
		"--wait", "--timeout", "10m",
	)
	args = append(args, gen.OtherArgs...)

	// 1. generierte Werte, 2. die früheren --set-Argumente (gewannen schon immer), 3. eigene Werte des Nutzers
	var cleanups []func()
	cleanup = func() {
		for _, c := range cleanups {
			c()
		}
	}
	for _, doc := range []string{gen.ValuesYAML, gen.SetYAML} {
		if doc == "" {
			continue
		}
		var c func()
		args, c, err = appendHelmValuesFile(args, doc)
		if c != nil {
			cleanups = append(cleanups, c)
		}
		if err != nil {
			return nil, cleanup, err
		}
	}
	if gen.OverrideFile != "" {
		fmt.Printf("  own values: %s\n", gen.OverrideFile)
		args = append(args, "--values", gen.OverrideFile)
	}

	if addonName == "tailscale" {
		_ = cleanupTailscaleStaleResources(cfg)
	}
	return args, cleanup, nil
}

func appendHelmValuesFile(args []string, valuesYAML string) ([]string, func(), error) {
	vf, err := os.CreateTemp("", "pkgo-helm-values-*.yaml")
	if err != nil {
		return args, nil, fmt.Errorf("could not create helm values temp file: %w", err)
	}
	valuesPath := vf.Name()
	cleanup := func() { os.Remove(valuesPath) }
	if _, err := vf.WriteString(valuesYAML); err != nil {
		vf.Close()
		return args, cleanup, fmt.Errorf("could not write helm values: %w", err)
	}
	vf.Close()
	return append(args, "--values", valuesPath), cleanup, nil
}

func installAddonViaHelmStream(deps *Deps, ctx context.Context, cfg core.Config, addonName, ns string, args []string) error {
	if err := RunHelmStream(ctx, args); err != nil {
		return err
	}
	if err := AfterHelm(deps, cfg, addonName, ns); err != nil {
		return err
	}
	deps.MaybeGitopsOnboard(cfg, addonName)
	return nil
}

// AfterHelm sets up what belongs to an add-on besides its chart: logins,
// certificates, addresses, rules. An upgrade needs it as well, else fixes there
// would never reach a cluster that already has the add-on.
func AfterHelm(deps *Deps, cfg core.Config, addonName, ns string) error {
	deps.ApplyPodSecurityLabels(cfg, ns, addonName)
	deps.ApplyNetworkPolicies(cfg, ns, addonName)
	return deps.AddonPostInstall(cfg, addonName)
}

func installTailscaleWithRetry(deps *Deps, ctx context.Context, cfg core.Config, addonName, ns string, args []string) error {
	helmOut, err := RunHelmCapture(ctx, args, false)
	if err == nil {
		printIfNonEmpty(helmOut)
		if err := AfterHelm(deps, cfg, addonName, ns); err != nil {
			return err
		}
		deps.MaybeGitopsOnboard(cfg, addonName)
		return nil
	}

	for attempt := 0; attempt < 30; attempt++ {
		kind, name, namespace := parseOwnershipConflict(helmOut)
		if kind == "" || name == "" {
			printIfNonEmpty(helmOut)
			break
		}
		if isNamespacedConflictKind(kind) && namespace != "tailscale" {
			printIfNonEmpty(helmOut)
			break
		}
		targetNS := namespace
		if isClusterScopedConflictKind(kind) {
			targetNS = "tailscale"
		}
		fmt.Printf("adopting existing resource for Helm ownership: %s/%s\n", kind, name)
		if adoptErr := adoptResourceToHelm(cfg, kind, namespace, name, "tailscale-operator", targetNS); adoptErr != nil {
			printIfNonEmpty(helmOut)
			break
		}
		helmOut, err = RunHelmCapture(ctx, args, false)
		if err == nil {
			printIfNonEmpty(helmOut)
			return AfterHelm(deps, cfg, addonName, ns)
		}
	}
	return err
}

func printIfNonEmpty(s string) {
	if strings.TrimSpace(s) != "" {
		fmt.Print(s)
	}
}

func isClusterScopedConflictKind(kind string) bool {
	switch kind {
	case "CustomResourceDefinition", "ClusterRole", "ClusterRoleBinding", "IngressClass":
		return true
	default:
		return false
	}
}

func isNamespacedConflictKind(kind string) bool {
	return !isClusterScopedConflictKind(kind)
}

// EnsureHelmRepo adds the Helm repo for chart if it is not already present.
func EnsureHelmRepo(ctx context.Context, chart string) error {
	if strings.HasPrefix(chart, "oci://") {
		return nil
	}
	parts := strings.Split(chart, "/")
	if len(parts) < 2 {
		return nil
	}
	repo := parts[0]
	url := addonpkg.HelmRepoURLs[repo]
	if strings.TrimSpace(url) == "" {
		return fmt.Errorf("missing repo URL mapping for helm repo '%s'", repo)
	}
	return RunHelm(ctx, "repo", "add", repo, url)
}

// RunHelm runs `helm <args>` with stdout/stderr forwarded to os.Stdout.
func RunHelm(ctx context.Context, args ...string) error {
	cmd := exec.CommandContext(ctx, "helm", args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	err := cmd.Run()
	if err == nil {
		return nil
	}
	if len(args) >= 4 && args[0] == "repo" && args[1] == "add" {
		return nil
	}
	return err
}

// RunHelmStream runs helm and writes stdout+stderr directly to os.Stdout.
func RunHelmStream(ctx context.Context, args []string) error {
	cmd := exec.CommandContext(ctx, "helm", args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stdout
	return cmd.Run()
}

// RunHelmCapture runs helm and captures combined stdout+stderr.
func RunHelmCapture(ctx context.Context, args []string, printOutput bool) (string, error) {
	cmd := exec.CommandContext(ctx, "helm", args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	if printOutput && out.Len() > 0 {
		fmt.Print(out.String())
	}
	return out.String(), err
}

// Generated is the complete set of Helm values proxkube passes for an addon.
type Generated struct {
	ValuesYAML   string   // from the addon's ValuesYAML hook
	SetYAML      string   // the addon's --set arguments, as YAML
	OtherArgs    []string // extra helm arguments that are not values
	OverrideFile string   // the user's own values ("" if none)
}

// GeneratedValues builds the values proxkube would install addonName with.
func GeneratedValues(cfg core.Config, addonName string) (Generated, error) {
	var g Generated
	setMap, rest, err := values.SetArgsToMap(addonInstallExtraArgs(cfg, addonName))
	if err != nil {
		return g, fmt.Errorf("addon %s: %w", addonName, err)
	}
	g.OtherArgs = rest
	if g.SetYAML, err = values.ToYAML(setMap); err != nil {
		return g, err
	}
	g.ValuesYAML = addonHelmValuesYAML(cfg, addonName)
	if g.OverrideFile, err = values.OverrideFile(addonName); err != nil {
		return g, err
	}
	return g, nil
}

// Combined merges generated values and --set values into one document (for display).
func (g Generated) Combined() (map[string]any, error) {
	m, err := values.Parse(g.ValuesYAML)
	if err != nil {
		return nil, fmt.Errorf("generated values: %w", err)
	}
	s, err := values.Parse(g.SetYAML)
	if err != nil {
		return nil, err
	}
	return values.Merge(m, s), nil
}

func addonInstallExtraArgs(cfg core.Config, addonName string) []string {
	if d := addonpkg.ByName(addonName); d != nil && d.ExtraArgs != nil {
		return d.ExtraArgs(cfg)
	}
	return nil
}

func addonHelmValuesYAML(cfg core.Config, addonName string) string {
	if d := addonpkg.ByName(addonName); d != nil && d.ValuesYAML != nil {
		return d.ValuesYAML(cfg)
	}
	return ""
}

func cleanupTailscaleStaleResources(cfg core.Config) error {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_ = client.CoreV1().ServiceAccounts("tailscale").Delete(ctx, "operator", metav1.DeleteOptions{})
	return nil
}

func adoptResourceToHelm(cfg core.Config, kind, namespace, name, release, releaseNamespace string) error {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	switch kind {
	case "ServiceAccount":
		return adoptServiceAccount(ctx, client, namespace, name, release, releaseNamespace)
	case "Secret":
		return adoptSecret(ctx, client, namespace, name, release, releaseNamespace)
	case "Role":
		return adoptRole(ctx, client, namespace, name, release, releaseNamespace)
	case "RoleBinding":
		return adoptRoleBinding(ctx, client, namespace, name, release, releaseNamespace)
	case "Deployment":
		return adoptDeployment(ctx, client, namespace, name, release, releaseNamespace)
	case "IngressClass":
		return adoptIngressClass(ctx, client, name, release, releaseNamespace)
	case "CustomResourceDefinition":
		return adoptCRD(cfg, name, release, releaseNamespace)
	case "ClusterRole":
		return adoptClusterRole(ctx, client, name, release, releaseNamespace)
	case "ClusterRoleBinding":
		return adoptClusterRoleBinding(ctx, client, name, release, releaseNamespace)
	default:
		return fmt.Errorf("unsupported ownership adopt kind: %s", kind)
	}
}

func adoptServiceAccount(ctx context.Context, client *kubernetes.Clientset, namespace, name, release, releaseNamespace string) error {
	sa, err := client.CoreV1().ServiceAccounts(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	setHelmOwnershipMeta(&sa.ObjectMeta, releaseNamespace, release)
	_, err = client.CoreV1().ServiceAccounts(namespace).Update(ctx, sa, metav1.UpdateOptions{})
	return err
}

func adoptSecret(ctx context.Context, client *kubernetes.Clientset, namespace, name, release, releaseNamespace string) error {
	sec, err := client.CoreV1().Secrets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	setHelmOwnershipMeta(&sec.ObjectMeta, releaseNamespace, release)
	_, err = client.CoreV1().Secrets(namespace).Update(ctx, sec, metav1.UpdateOptions{})
	return err
}

func adoptRole(ctx context.Context, client *kubernetes.Clientset, namespace, name, release, releaseNamespace string) error {
	obj, err := client.RbacV1().Roles(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	setHelmOwnershipMeta(&obj.ObjectMeta, releaseNamespace, release)
	_, err = client.RbacV1().Roles(namespace).Update(ctx, obj, metav1.UpdateOptions{})
	return err
}

func adoptRoleBinding(ctx context.Context, client *kubernetes.Clientset, namespace, name, release, releaseNamespace string) error {
	obj, err := client.RbacV1().RoleBindings(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	setHelmOwnershipMeta(&obj.ObjectMeta, releaseNamespace, release)
	_, err = client.RbacV1().RoleBindings(namespace).Update(ctx, obj, metav1.UpdateOptions{})
	return err
}

func adoptDeployment(ctx context.Context, client *kubernetes.Clientset, namespace, name, release, releaseNamespace string) error {
	obj, err := client.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	setHelmOwnershipMeta(&obj.ObjectMeta, releaseNamespace, release)
	_, err = client.AppsV1().Deployments(namespace).Update(ctx, obj, metav1.UpdateOptions{})
	return err
}

func adoptIngressClass(ctx context.Context, client *kubernetes.Clientset, name, release, releaseNamespace string) error {
	obj, err := client.NetworkingV1().IngressClasses().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	setHelmOwnershipMeta(&obj.ObjectMeta, releaseNamespace, release)
	_, err = client.NetworkingV1().IngressClasses().Update(ctx, obj, metav1.UpdateOptions{})
	return err
}

func adoptCRD(cfg core.Config, name, release, releaseNamespace string) error {
	restCfg, err := clientcmd.BuildConfigFromFlags("", cfg.KubeconfigPath)
	if err != nil {
		return err
	}
	apix, err := clientset.NewForConfig(restCfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	crd, err := apix.ApiextensionsV1().CustomResourceDefinitions().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	setHelmOwnershipMeta(&crd.ObjectMeta, releaseNamespace, release)
	_, err = apix.ApiextensionsV1().CustomResourceDefinitions().Update(ctx, crd, metav1.UpdateOptions{})
	return err
}

func adoptClusterRole(ctx context.Context, client *kubernetes.Clientset, name, release, releaseNamespace string) error {
	obj, err := client.RbacV1().ClusterRoles().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	setHelmOwnershipMeta(&obj.ObjectMeta, releaseNamespace, release)
	_, err = client.RbacV1().ClusterRoles().Update(ctx, obj, metav1.UpdateOptions{})
	return err
}

func adoptClusterRoleBinding(ctx context.Context, client *kubernetes.Clientset, name, release, releaseNamespace string) error {
	obj, err := client.RbacV1().ClusterRoleBindings().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	setHelmOwnershipMeta(&obj.ObjectMeta, releaseNamespace, release)
	_, err = client.RbacV1().ClusterRoleBindings().Update(ctx, obj, metav1.UpdateOptions{})
	return err
}

func setHelmOwnershipMeta(meta *metav1.ObjectMeta, namespace, release string) {
	if meta.Labels == nil {
		meta.Labels = map[string]string{}
	}
	if meta.Annotations == nil {
		meta.Annotations = map[string]string{}
	}
	meta.Labels["app.kubernetes.io/managed-by"] = "Helm"
	meta.Annotations["meta.helm.sh/release-name"] = release
	meta.Annotations["meta.helm.sh/release-namespace"] = namespace
}

func parseOwnershipConflict(msg string) (kind, name, namespace string) {
	pat := regexp.MustCompile(`(ServiceAccount|Secret|Role|RoleBinding|Deployment|CustomResourceDefinition|ClusterRole|ClusterRoleBinding|IngressClass) "([^"]+)" in namespace "([^"]*)" exists and cannot be imported`)
	m := pat.FindStringSubmatch(msg)
	if len(m) != 4 {
		return "", "", ""
	}
	return strings.TrimSpace(m[1]), strings.TrimSpace(m[2]), strings.TrimSpace(m[3])
}

// EnsureCloudflareSecret creates or updates the cloudflare-api-token Secret in kube-system.
func EnsureCloudflareSecret(cfg core.Config) error {
	token := strings.TrimSpace(envString(cfg, "CLOUDFLARE_API_TOKEN"))
	if token == "" {
		fmt.Println("  ⚠  CLOUDFLARE_API_TOKEN is not set — external-dns will not be able to manage DNS records.")
		fmt.Println("     Set CLOUDFLARE_API_TOKEN in your .env and re-install to enable Cloudflare DNS.")
		return nil
	}

	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "cloudflare-api-token",
			Namespace: "kube-system",
			Labels:    map[string]string{"app.kubernetes.io/managed-by": "proxkube"},
		},
		StringData: map[string]string{
			"cloudflare_api_token": token,
		},
	}

	_, err = client.CoreV1().Secrets("kube-system").Create(ctx, secret, metav1.CreateOptions{})
	if err != nil {
		if !k8serrors.IsAlreadyExists(err) {
			return fmt.Errorf("could not create cloudflare-api-token secret: %w", err)
		}
		existing, getErr := client.CoreV1().Secrets("kube-system").Get(ctx, "cloudflare-api-token", metav1.GetOptions{})
		if getErr != nil {
			return fmt.Errorf("could not fetch cloudflare-api-token secret: %w", getErr)
		}
		if existing.StringData == nil {
			existing.StringData = map[string]string{}
		}
		existing.StringData["cloudflare_api_token"] = token
		if _, err = client.CoreV1().Secrets("kube-system").Update(ctx, existing, metav1.UpdateOptions{}); err != nil {
			return fmt.Errorf("could not update cloudflare-api-token secret: %w", err)
		}
		fmt.Println("  ✓ cloudflare-api-token secret updated in kube-system")
		return nil
	}

	fmt.Println("  ✓ cloudflare-api-token secret created in kube-system")
	return nil
}

func envString(cfg core.Config, key string) string {
	return cfg.RawEnv[key]
}
