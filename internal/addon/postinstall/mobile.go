package postinstall

// mobile.go — the "mobile" add-on: the proxkube web app for phones
// (internal/mobile), reachable over Tailscale or behind Authentik.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/manifest"
	"github.com/MarcelSchindel/proxkube/internal/mobile"
)

const (
	MobileNamespace    = "proxkube-mobile"
	mobileAccessSecret = "mobile-access"
	mobileStateSecret  = "mobile-state" // same name in internal/mobile
	mobileImage        = "ghcr.io/marcelschindel/proxkube-mobile:latest"
	mobileTailnetIng   = "proxkube-mobile-tailnet"
	mobileDomainIng    = "proxkube-mobile"
	mobileAPIIng       = "proxkube-mobile-api"
	mobileAPIHash      = "API_KEY_HASH"
	mobileDomainPrefix = "app."
)

// MobileUsesDomain reports whether the app is published on the cluster domain
// (behind Authentik) instead of the tailnet.
func MobileUsesDomain(cfg core.Config) bool {
	return strings.EqualFold(strings.TrimSpace(envString(cfg, "MOBILE_ACCESS")), "domain")
}

// MobileInstall deploys the app. engineVersion makes an update of proxkube roll the pod.
func MobileInstall(deps *Deps, cfg core.Config, engineVersion string) error {
	hostname := strings.TrimSpace(envString(cfg, "MOBILE_HOSTNAME"))
	if hostname == "" {
		hostname = "proxkube"
	}
	if err := mobileCheck(deps, cfg, hostname); err != nil {
		return err
	}
	actions := envBool(cfg, "MOBILE_ACTIONS", false)

	ensureNamespace(cfg, MobileNamespace)
	ApplyPodSecurityLabels(cfg, MobileNamespace, "mobile")
	if err := mobileEnsureState(cfg); err != nil {
		return fmt.Errorf("mobile: state secret: %w", err)
	}

	access := map[string]string{"CLUSTER_NAME": cfg.ClusterName, "ACCESS_CODE": existingSecretValue(cfg, MobileNamespace, mobileAccessSecret, "ACCESS_CODE")}
	if access["ACCESS_CODE"] == "" {
		access["ACCESS_CODE"] = newAccessCode()
	}
	if h := existingSecretValue(cfg, MobileNamespace, mobileAccessSecret, mobileAPIHash); h != "" {
		access[mobileAPIHash] = h
	}
	fmt.Println("  mobile: creating a read-only Proxmox user for the app")
	if token, ca, err := mobileProxmoxAccess(deps, cfg, actions); err != nil {
		fmt.Printf("  mobile: warn: no Proxmox access, the app will show the cluster only: %v\n", err)
	} else {
		access["PVE_URL"], access["PVE_TOKEN"], access["PVE_CA"] = cfg.ProxmoxAPIURL, token, ca
	}
	if err := createOrUpdateSecret(cfg, MobileNamespace, mobileAccessSecret, access); err != nil {
		return fmt.Errorf("mobile: access secret: %w", err)
	}

	fmt.Println("  mobile: applying deployment, service and read-only role")
	if err := mobileStack(cfg, engineVersion, access); err != nil {
		return err
	}

	if err := mobileExpose(deps, cfg, hostname); err != nil {
		return err
	}
	if err := mobileExposeAPI(deps, cfg, access[mobileAPIHash] != ""); err != nil {
		return err
	}
	if err := waitForDeploymentReady(cfg, MobileNamespace, "proxkube-mobile", 3*time.Minute); err != nil {
		return fmt.Errorf("mobile: %w", err)
	}
	fmt.Println("  mobile: ready – `proxkube mobile` shows the address and the access code (Desktop: Zugänge)")
	return nil
}

func mobileStack(cfg core.Config, engineVersion string, access map[string]string) error {
	image := strings.TrimSpace(envString(cfg, "MOBILE_IMAGE"))
	if image == "" {
		image = mobileImage
	}
	if err := manifestApply(cfg, manifest.MobileStack, manifest.MobileVars{
		Image: image, Actions: envBool(cfg, "MOBILE_ACTIONS", false), ConfigHash: mobileHash(engineVersion, access),
	}); err != nil {
		return fmt.Errorf("mobile: %w", err)
	}
	return nil
}

// ── status API ────────────────────────────────────────────────────────────────

// MobileAPIAddress is where the status API answers, "" while it is off.
func MobileAPIAddress(cfg core.Config) string {
	if existingSecretValue(cfg, MobileNamespace, mobileAccessSecret, mobileAPIHash) == "" {
		return ""
	}
	return MobileURL(cfg) + "/api/v1/status"
}

// MobileAPI switches the status API on with a new key, which it returns, or off.
// Only a checksum of the key stays in the cluster.
func MobileAPI(deps *Deps, cfg core.Config, engineVersion string, on bool) (key string, err error) {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	sec, err := client.CoreV1().Secrets(MobileNamespace).Get(ctx, mobileAccessSecret, metav1.GetOptions{})
	if err != nil {
		return "", err
	}
	if sec.Data == nil {
		sec.Data = map[string][]byte{}
	}
	delete(sec.Data, mobileAPIHash)
	if on {
		b := make([]byte, 24)
		if _, err := rand.Read(b); err != nil {
			return "", err
		}
		key = "pk_" + hex.EncodeToString(b)
		sec.Data[mobileAPIHash] = []byte(mobile.HashKey(key))
	}
	if _, err := client.CoreV1().Secrets(MobileNamespace).Update(ctx, sec, metav1.UpdateOptions{}); err != nil {
		return "", err
	}
	access := map[string]string{}
	for k, v := range sec.Data {
		access[k] = string(v)
	}
	if err := mobileStack(cfg, engineVersion, access); err != nil { // the checksum in it restarts the app
		return "", err
	}
	if err := mobileExposeAPI(deps, cfg, on); err != nil {
		return "", err
	}
	return key, waitForDeploymentReady(cfg, MobileNamespace, "proxkube-mobile", 3*time.Minute)
}

// mobileExposeAPI lets programs past Authentik, which would send them to a login
// page. Only the status API is reachable this way, and it asks for its key. In
// the tailnet there is nothing in front.
func mobileExposeAPI(deps *Deps, cfg core.Config, on bool) error {
	if !on || !MobileUsesDomain(cfg) {
		_, err := kubectlRun(cfg, "delete", "ingress", mobileAPIIng, "-n", MobileNamespace, "--ignore-not-found")
		return err
	}
	fqdn := mobileDomainPrefix + clusterDomain(cfg)
	if err := manifestApply(cfg, manifest.SimpleIngress, manifest.IngressVars{
		Name: mobileAPIIng, Namespace: MobileNamespace, FQDN: fqdn, Path: "/api/v1/",
		ServiceName: "proxkube-mobile", ServicePort: 80,
		IngressClassName: deps.AddonIngressClass(cfg, "mobile"),
		TLSSection:       tlsSection(cfg, fqdn),
	}); err != nil {
		return fmt.Errorf("mobile: ingress of the status API: %w", err)
	}
	return nil
}

var dnsLabelRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func mobileCheck(deps *Deps, cfg core.Config, hostname string) error {
	if !MobileUsesDomain(cfg) {
		if !dnsLabelRe.MatchString(hostname) {
			return fmt.Errorf("mobile: MOBILE_HOSTNAME %q must be a single name (a-z, 0-9, -)", hostname)
		}
		if !isAddonInstalled(deps, cfg, "tailscale") {
			return errors.New("mobile: install the tailscale add-on first – the app is only published inside your tailnet (or set MOBILE_ACCESS=domain to use your domain behind Authentik)")
		}
		return nil
	}
	if clusterDomain(cfg) == "" || authentikForwardAuthAnnotation(cfg) == "" ||
		!isAddonInstalled(deps, cfg, "authentik") || !isAddonInstalled(deps, cfg, "traefik") {
		return errors.New("mobile: MOBILE_ACCESS=domain needs a domain and the traefik and authentik add-ons (ADDON_AUTHENTIK=true) – the app is not published without a login in front")
	}
	return nil
}

func mobileExpose(deps *Deps, cfg core.Config, hostname string) error {
	if MobileUsesDomain(cfg) {
		fqdn := mobileDomainPrefix + clusterDomain(cfg)
		fmt.Printf("  mobile: creating Ingress for %s behind Authentik\n", fqdn)
		_, _ = kubectlRun(cfg, "delete", "ingress", mobileTailnetIng, "-n", MobileNamespace, "--ignore-not-found")
		if err := authentikConfigureForwardAuth(deps, cfg); err != nil {
			return fmt.Errorf("mobile: %w", err)
		}
		if err := manifestApply(cfg, manifest.SimpleIngress, manifest.IngressVars{
			Name: mobileDomainIng, Namespace: MobileNamespace, FQDN: fqdn,
			ServiceName: "proxkube-mobile", ServicePort: 80,
			IngressClassName: deps.AddonIngressClass(cfg, "mobile"),
			IssuerAnnotation: issuerAnnotation(cfg),
			EDNSAnnotation:   externalDNSAnnotationFor(deps, cfg, fqdn, "mobile"),
			AuthAnnotation:   authentikForwardAuthAnnotation(cfg),
			TLSSection:       tlsSection(cfg, fqdn),
		}); err != nil {
			return fmt.Errorf("mobile: ingress: %w", err)
		}
		return nil
	}
	fmt.Printf("  mobile: publishing %s in the tailnet\n", hostname)
	_, _ = kubectlRun(cfg, "delete", "ingress", mobileDomainIng, "-n", MobileNamespace, "--ignore-not-found")
	if err := manifestApply(cfg, manifest.MobileTailscaleIngress, manifest.MobileTailscaleIngressVars{
		Hostname: hostname, Tag: strings.TrimSpace(cfg.AddonsTailscaleTag),
	}); err != nil {
		return fmt.Errorf("mobile: tailscale ingress: %w", err)
	}
	for range 24 {
		if MobileURL(cfg) != "" {
			return nil
		}
		time.Sleep(5 * time.Second)
	}
	fmt.Println("  mobile: warn: Tailscale has not assigned an address yet. Check that MagicDNS and HTTPS certificates")
	fmt.Println("          are enabled: https://login.tailscale.com/admin/dns")
	return nil
}

// MobileURL returns the address of the installed app, or "".
func MobileURL(cfg core.Config) string {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ings, err := client.NetworkingV1().Ingresses(MobileNamespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return ""
	}
	for i := range ings.Items {
		ing := &ings.Items[i]
		if ing.Name == mobileTailnetIng {
			for _, lb := range ing.Status.LoadBalancer.Ingress {
				if lb.Hostname != "" {
					return "https://" + lb.Hostname
				}
			}
		} else if len(ing.Spec.Rules) > 0 {
			return "https://" + ing.Spec.Rules[0].Host
		}
	}
	return ""
}

// MobileAccessCode returns the code the app asks for, or "" when not installed.
func MobileAccessCode(cfg core.Config) string {
	return existingSecretValue(cfg, MobileNamespace, mobileAccessSecret, "ACCESS_CODE")
}

// MobileNewCode replaces the access code; every device has to log in again.
func MobileNewCode(cfg core.Config) error {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	sec, err := client.CoreV1().Secrets(MobileNamespace).Get(ctx, mobileAccessSecret, metav1.GetOptions{})
	if err != nil {
		return err
	}
	sec.Data["ACCESS_CODE"] = []byte(newAccessCode())
	if _, err := client.CoreV1().Secrets(MobileNamespace).Update(ctx, sec, metav1.UpdateOptions{}); err != nil {
		return err
	}
	// a lost phone must not get notifications either; the app creates new push keys
	err = client.CoreV1().Secrets(MobileNamespace).Delete(ctx, mobileStateSecret, metav1.DeleteOptions{})
	if err != nil && !k8serrors.IsNotFound(err) {
		return err
	}
	if err := mobileEnsureState(cfg); err != nil {
		return err
	}
	if _, err := kubectlRun(cfg, "rollout", "restart", "deployment/proxkube-mobile", "-n", MobileNamespace); err != nil {
		return err
	}
	_, err = kubectlRunTimeout(cfg, 3*time.Minute, "rollout", "status", "deployment/proxkube-mobile", "-n", MobileNamespace, "--timeout=2m")
	return err
}

// mobileEnsureState creates the empty Secret the app keeps its push keys in;
// the app itself may only update it.
func mobileEnsureState(cfg core.Config) error {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err = client.CoreV1().Secrets(MobileNamespace).Create(ctx, &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: mobileStateSecret, Namespace: MobileNamespace},
	}, metav1.CreateOptions{})
	if k8serrors.IsAlreadyExists(err) {
		return nil
	}
	return err
}

// newAccessCode returns 16 characters (about 79 bits) in groups of four,
// without letters and digits that look alike.
func newAccessCode() string {
	const chars = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	var out strings.Builder
	for i, c := range b {
		if i > 0 && i%4 == 0 {
			out.WriteByte('-')
		}
		out.WriteByte(chars[int(c)%len(chars)])
	}
	return out.String()
}

func mobileHash(version string, access map[string]string) string {
	keys := make([]string, 0, len(access))
	for k := range access {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	h := sha256.New()
	fmt.Fprintf(h, "%q", version)
	for _, k := range keys {
		fmt.Fprintf(h, "%q=%q", k, access[k])
	}
	return fmt.Sprintf("%x", h.Sum(nil)[:12])
}

// ── Proxmox user ──────────────────────────────────────────────────────────────

var notUserChar = regexp.MustCompile(`[^a-z0-9-]+`)

// mobilePVEUser is per cluster: several clusters can share one Proxmox.
func mobilePVEUser(cfg core.Config) string {
	return "proxkube-mobile-" + notUserChar.ReplaceAllString(strings.ToLower(cfg.ClusterName), "-") + "@pve"
}

// mobileVMIDs are the cluster VMs the app may snapshot.
func mobileVMIDs(cfg core.Config) []int {
	ids := make([]int, 0, cfg.CPCount+cfg.WorkerCount)
	for i := range cfg.CPCount {
		ids = append(ids, cfg.CPVMIDStart+i)
	}
	for i := range cfg.WorkerCount {
		ids = append(ids, cfg.WorkerVMIDStart+i)
	}
	return ids
}

// mobilePVEScript recreates the user (dropping its old token and rights) with
// read access and – with actions – the right to snapshot the cluster VMs.
func mobilePVEScript(user string, snapshotIDs []int) string {
	role := func(name, privs string) string {
		return fmt.Sprintf("pveum role modify %[1]s --privs %[2]s 2>/dev/null || pveum role add %[1]s --privs %[2]s\n", name, privs)
	}
	var b strings.Builder
	b.WriteString("set -e\n")
	b.WriteString(role("ProxkubeMobile", "VM.Audit,Sys.Audit,Datastore.Audit"))
	fmt.Fprintf(&b, "pveum user delete %s 2>/dev/null || true\n", user)
	fmt.Fprintf(&b, "pveum user add %s --comment 'proxkube Mobile (read-only)'\n", user)
	fmt.Fprintf(&b, "pveum acl modify / --users %s --roles ProxkubeMobile\n", user)
	if len(snapshotIDs) > 0 {
		b.WriteString(role("ProxkubeMobileSnapshot", "VM.Audit,VM.Snapshot"))
		for _, id := range snapshotIDs {
			fmt.Fprintf(&b, "pveum acl modify /vms/%s --users %s --roles ProxkubeMobileSnapshot\n", strconv.Itoa(id), user)
		}
	}
	fmt.Fprintf(&b, "echo @@token\npveum user token add %s app --privsep 0 --output-format json 2>/dev/null\n", user)
	b.WriteString("echo @@ca\ncat /etc/pve/pve-root-ca.pem\n")
	return b.String()
}

func mobileProxmoxAccess(deps *Deps, cfg core.Config, actions bool) (token, caPEM string, err error) {
	if strings.TrimSpace(cfg.ProxmoxAPIURL) == "" {
		return "", "", errors.New("PROXMOX_API_URL is empty")
	}
	var ids []int
	if actions {
		ids = mobileVMIDs(cfg)
	}
	out, err := deps.PVESSH(cfg, mobilePVEScript(mobilePVEUser(cfg), ids))
	if err != nil {
		return "", "", errors.New("pveum on the Proxmox host failed (SSH as root needed)") // the output may hold the token
	}
	return parseMobilePVE(out)
}

func parseMobilePVE(out string) (token, caPEM string, err error) {
	_, rest, ok := strings.Cut(out, "@@token")
	raw, ca, ok2 := strings.Cut(rest, "@@ca")
	var t struct {
		ID    string `json:"full-tokenid"`
		Value string `json:"value"`
	}
	if !ok || !ok2 || json.Unmarshal([]byte(strings.TrimSpace(raw)), &t) != nil || t.ID == "" || t.Value == "" {
		return "", "", errors.New("unexpected answer from pveum")
	}
	return t.ID + "=" + t.Value, strings.TrimSpace(ca) + "\n", nil
}

// MobileCleanup removes what lives outside the namespace.
func MobileCleanup(deps *Deps, cfg core.Config) {
	for _, kind := range []string{"clusterrolebinding", "clusterrole"} {
		if _, err := kubectlRun(cfg, "delete", kind, "proxkube-mobile-read", "proxkube-mobile-actions", "--ignore-not-found"); err != nil {
			fmt.Printf("  mobile: warn: delete %s: %v\n", kind, err)
		}
	}
	if _, err := deps.PVESSH(cfg, "pveum user delete "+mobilePVEUser(cfg)); err != nil {
		fmt.Printf("  mobile: warn: could not delete the Proxmox user %s – remove it under Datacenter › Permissions › Users\n", mobilePVEUser(cfg))
	}
}
