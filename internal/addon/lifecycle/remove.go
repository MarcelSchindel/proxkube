package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/core"
	kctl "github.com/MarcelSchindel/proxkube/internal/kubectl"
	"k8s.io/apiextensions-api/pkg/client/clientset/clientset"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/clientcmd"
)

// httpClientTimeout is the default timeout for external HTTP API calls.
const httpClientTimeout = 15 * time.Second

// RunAddonRemoveNoConfirm removes an addon without interactive confirmation.
// Use from TUI contexts where confirmation is handled separately.
func RunAddonRemoveNoConfirm(deps *Deps, cfg core.Config, addonName string) error {
	if err := deps.BlockIfGitopsEnforced(cfg, "remove", addonName); err != nil {
		return err
	}
	if !AddonNameValid(addonName) {
		return fmt.Errorf("unknown addon '%s'", addonName)
	}
	return execAddonRemove(deps, cfg, addonName)
}

// ErrAborted means that the user did not confirm and nothing was removed.
var ErrAborted = errors.New("aborted")

// RunAddonRemove removes an addon, prompting for confirmation when dangerous.
func RunAddonRemove(deps *Deps, cfg core.Config, addonName string, hasAddon bool) error {
	if !hasAddon {
		return fmt.Errorf("usage: proxkube --config <env> addon remove <name>")
	}
	if err := deps.BlockIfGitopsEnforced(cfg, "remove", addonName); err != nil {
		return err
	}
	if !AddonNameValid(addonName) {
		return fmt.Errorf("unknown addon '%s'", addonName)
	}
	if NeedsDangerConfirm(addonName) {
		if !ConfirmYes(fmt.Sprintf("Remove addon '%s' and related data? Type 'yes' to continue: ", addonName)) {
			return ErrAborted
		}
	}
	return execAddonRemove(deps, cfg, addonName)
}

func execAddonRemove(deps *Deps, cfg core.Config, addonName string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()

	release, ns, isHelm := AddonHelmInfo(addonName)
	if isHelm {
		if addonName == "longhorn" {
			if err := prepareLonghornRemoval(cfg); err != nil {
				return err
			}
		}
		if err := RunHelm(ctx, "uninstall", release, "-n", ns, "--ignore-not-found"); err != nil {
			return fmt.Errorf("%s was not removed completely: helm uninstall: %w", addonName, err)
		}
		switch addonName {
		case "external-dns":
			// Keep kube-system namespace.
		case "tailscale":
			_ = DeleteNamespace(cfg, ns)
			_ = cleanupTailscaleClusterResources(cfg)
			_ = cleanupTailscaleOperatorDevices(deps, cfg)
		default:
			if ShouldDeleteNamespaceOnRemove(addonName, ns) {
				_ = DeleteNamespace(cfg, ns)
			}
		}
		fmt.Printf("Addon '%s' removed.\n", addonName)
		return nil
	}

	switch addonName {
	case "vaultwarden":
		return DeleteNamespace(cfg, "vaultwarden")
	case "uptime-kuma":
		return DeleteNamespace(cfg, "uptime-kuma")
	case "mobile":
		deps.MobileCleanup(cfg)
		return DeleteNamespace(cfg, "proxkube-mobile")
	case "hubble-ui":
		return deps.HubbleUIRemove(cfg)
	case "alertmanager":
		return fmt.Errorf("alertmanager is part of monitoring; remove 'monitoring' instead")
	case "renovate":
		return DeleteNamespace(cfg, "renovate")
	case "flux":
		return DeleteNamespace(cfg, "flux-system")
	case "local-path":
		return removeLocalPath(cfg)
	default:
		return fmt.Errorf("native remove not implemented for addon '%s'", addonName)
	}
}

// prepareLonghornRemoval refuses as long as an app stores something there, and
// then says yes to the question Longhorn asks: without it the uninstallation
// stops in the middle.
func prepareLonghornRemoval(cfg core.Config) error {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	classes := map[string]bool{}
	scs, err := client.StorageV1().StorageClasses().List(ctx, metav1.ListOptions{})
	if err != nil {
		return err
	}
	for _, sc := range scs.Items {
		classes[sc.Name] = sc.Provisioner == "driver.longhorn.io"
	}
	pvcs, err := client.CoreV1().PersistentVolumeClaims("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return err
	}
	var used []string
	for _, p := range pvcs.Items {
		if p.Spec.StorageClassName != nil && classes[*p.Spec.StorageClassName] {
			used = append(used, p.Namespace+"/"+p.Name)
		}
	}
	if len(used) > 0 {
		return fmt.Errorf("these apps store their data on Longhorn, remove them first: %s", strings.Join(used, ", "))
	}
	if out, err := kctl.Run(cfg, "-n", "longhorn-system", "patch", "settings.longhorn.io", "deleting-confirmation-flag", "--type=merge", "-p", `{"value":"true"}`); err != nil && !strings.Contains(out, "not found") && !strings.Contains(out, "the server doesn't have a resource type") {
		return fmt.Errorf("allow the removal of Longhorn: %w: %s", err, strings.TrimSpace(out))
	}
	return nil
}

// NeedsDangerConfirm reports whether removing the addon requires an explicit "yes" prompt.
func NeedsDangerConfirm(addonName string) bool {
	if d := addonByName(addonName); d != nil {
		return d.DangerRemove
	}
	return false
}

// ShouldDeleteNamespaceOnRemove reports whether the addon's namespace should be
// deleted when the addon is removed.
func ShouldDeleteNamespaceOnRemove(addonName, ns string) bool {
	if d := addonByName(addonName); d != nil {
		return d.DeleteNSOnRemove
	}
	return strings.TrimSpace(ns) != ""
}

// ConfirmYes prints a prompt and returns true only if the user types "yes".
func ConfirmYes(prompt string) bool {
	fmt.Print(prompt)
	var in string
	_, _ = fmt.Fscanln(os.Stdin, &in)
	return strings.TrimSpace(strings.ToLower(in)) == "yes"
}

const namespaceGone = 2 * time.Minute

// DeleteNamespace deletes a Kubernetes namespace by name. Not-found errors are ignored.
func DeleteNamespace(cfg core.Config, ns string) error {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	err = client.CoreV1().Namespaces().Delete(ctx, ns, metav1.DeleteOptions{})
	if err != nil && !strings.Contains(strings.ToLower(err.Error()), "not found") {
		return err
	}
	// an installation right after that would fail as long as it is still going away
	wait, stop := context.WithTimeout(context.Background(), namespaceGone)
	defer stop()
	for {
		if _, err := client.CoreV1().Namespaces().Get(wait, ns, metav1.GetOptions{}); apierrors.IsNotFound(err) {
			fmt.Printf("Namespace '%s' removed.\n", ns)
			return nil
		}
		select {
		case <-wait.Done():
			fmt.Printf("  warn: namespace '%s' is still being removed, something in it does not go away: kubectl get namespace %s -o yaml\n", ns, ns)
			return nil
		case <-time.After(time.Second):
		}
	}
}

func cleanupTailscaleClusterResources(cfg core.Config) error {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return err
	}
	restCfg, err := clientcmd.BuildConfigFromFlags("", cfg.KubeconfigPath)
	if err != nil {
		return err
	}
	apix, err := clientset.NewForConfig(restCfg)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	crds := []string{
		"connectors.tailscale.com",
		"dnsconfigs.tailscale.com",
		"proxyclasses.tailscale.com",
		"proxygroups.tailscale.com",
		"proxygrouppolicies.tailscale.com",
		"recorders.tailscale.com",
	}
	for _, name := range crds {
		_ = apix.ApiextensionsV1().CustomResourceDefinitions().Delete(ctx, name, metav1.DeleteOptions{})
	}

	_ = client.RbacV1().ClusterRoles().Delete(ctx, "tailscale-operator", metav1.DeleteOptions{})
	_ = client.RbacV1().ClusterRoleBindings().Delete(ctx, "tailscale-operator", metav1.DeleteOptions{})
	_ = client.NetworkingV1().IngressClasses().Delete(ctx, "tailscale", metav1.DeleteOptions{})

	return nil
}

func cleanupTailscaleOperatorDevices(deps *Deps, cfg core.Config) error {
	id := strings.TrimSpace(envString(cfg, "TAILSCALE_OAUTH_CLIENT_ID"))
	secret := strings.TrimSpace(envString(cfg, "TAILSCALE_OAUTH_CLIENT_SECRET"))
	if id == "" || secret == "" {
		return nil
	}

	token, err := tailscaleAccessToken(id, secret)
	if err != nil || token == "" {
		return nil //nolint:nilerr
	}
	devices, err := tailscaleDevices(token)
	if err != nil {
		return nil //nolint:nilerr
	}

	removed := 0
	for _, d := range devices {
		h := strings.ToLower(strings.TrimSpace(d.Hostname))
		base := strings.SplitN(h, ".", 2)[0]
		if base == "tailscale-operator" || strings.HasPrefix(base, "tailscale-operator-") {
			if err := tailscaleDeleteDevice(token, d.ID); err == nil {
				removed++
			}
		}
	}
	if removed > 0 {
		fmt.Printf("Removed %d Tailscale operator device(s).\n", removed)
	}
	return nil
}

func tailscaleAccessToken(clientID, clientSecret string) (string, error) {
	form := "client_id=" + clientID + "&client_secret=" + clientSecret + "&grant_type=client_credentials"
	req, err := http.NewRequest(http.MethodPost, "https://api.tailscale.com/api/v2/oauth/token", strings.NewReader(form))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	c := http.Client{Timeout: httpClientTimeout}
	resp, err := c.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("tailscale token status: %s", resp.Status)
	}
	var payload struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return "", err
	}
	return strings.TrimSpace(payload.AccessToken), nil
}

type tailscaleDevice struct {
	ID       string `json:"id"`
	Hostname string `json:"hostname"`
}

func tailscaleDevices(token string) ([]tailscaleDevice, error) {
	req, err := http.NewRequest(http.MethodGet, "https://api.tailscale.com/api/v2/tailnet/-/devices", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	c := http.Client{Timeout: httpClientTimeout}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		b, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("tailscale devices status: %s %s", resp.Status, strings.TrimSpace(string(b)))
	}
	var payload struct {
		Devices []tailscaleDevice `json:"devices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	return payload.Devices, nil
}

func tailscaleDeleteDevice(token, deviceID string) error {
	req, err := http.NewRequest(http.MethodDelete, "https://api.tailscale.com/api/v2/device/"+deviceID, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	c := http.Client{Timeout: httpClientTimeout}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("tailscale delete status: %s", resp.Status)
	}
	return nil
}

// removeLocalPath deletes the local-path provisioner and its cluster-scoped
// objects. Volume data stays on the nodes under /opt/local-path-provisioner.
func removeLocalPath(cfg core.Config) error {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	steps := []func() error{
		func() error {
			return client.StorageV1().StorageClasses().Delete(ctx, "local-path", metav1.DeleteOptions{})
		},
		func() error {
			return client.RbacV1().ClusterRoleBindings().Delete(ctx, "local-path-provisioner-bind", metav1.DeleteOptions{})
		},
		func() error {
			return client.RbacV1().ClusterRoles().Delete(ctx, "local-path-provisioner-role", metav1.DeleteOptions{})
		},
	}
	for _, step := range steps {
		if err := step(); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("local-path: remove: %w", err)
		}
	}
	if err := DeleteNamespace(cfg, "local-path-storage"); err != nil {
		return err
	}
	fmt.Println("Addon 'local-path' removed (volume data remains under /opt/local-path-provisioner on the nodes).")
	return nil
}
