// Package vault implements homelab-friendly Vault bootstrap and auto-unseal.
//
// Commands:
//
//	proxkube vault init [--export <file>]          init + unseal + persist keys
//	proxkube vault unseal [--from <file>]          unseal using stored / exported keys
//	proxkube vault status                          print seal/init state + auto-unseal
//	proxkube vault auto-unseal enable [--schedule "*/1 * * * *"]
//	proxkube vault auto-unseal disable
//
// Design:
//   - `init` runs `vault operator init -format=json` inside vault-0, parses
//     the output and writes a K8s Secret `vault-unseal-keys` in the vault
//     namespace.  The keys are stored in plaintext — the security boundary is
//     etcd encryption-at-rest, which proxkube enables by default.
//   - `--export <file>` additionally writes a plain JSON backup for the user
//     to stash in a password manager / USB stick (secret loss = unrecoverable
//     Vault, since storage is encrypted with the unseal keys).
//   - `auto-unseal enable` deploys a small CronJob in the vault namespace that
//     mounts the Secret and runs `vault status && vault operator unseal …`
//     every minute, so a pod restart heals itself within ~60 seconds.
package vault

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/MarcelSchindel/proxkube/internal/core"
	k8shelpers "github.com/MarcelSchindel/proxkube/internal/k8s"
)

// ─── constants ────────────────────────────────────────────────────────────────

const (
	Namespace        = "vault"
	StatefulPod      = "vault-0"
	UnsealSecretName = "vault-unseal-keys"
	// InitSecretName is written by the addon post-install hook (raw
	// `vault operator init` JSON under "init.json"). Older installs only have
	// this one; AdoptInitKeys copies it into UnsealSecretName.
	InitSecretName       = "vault-init-keys"
	AutoUnsealCronName   = "vault-auto-unseal"
	AutoUnsealSAName     = "vault-auto-unseal"
	AutoUnsealDefaultImg = "hashicorp/vault:latest"
	AutoUnsealDefaultCr  = "*/1 * * * *"
	InitKeyShares        = 5
	InitKeyThreshold     = 3
)

// ─── arg types ────────────────────────────────────────────────────────────────

// Args holds the parsed flags for any `proxkube vault …` invocation.
type Args struct {
	Sub         string
	AutoSub     string // "enable" / "disable" for `auto-unseal`
	ExportPath  string
	FromPath    string
	Schedule    string
	NonInteract bool
}

// ParseArgs parses the raw os.Args slice for the vault subcommand.
func ParseArgs(args []string) Args {
	va := Args{Schedule: AutoUnsealDefaultCr}
	rest := collectCommandArgs(args, "vault")
	if len(rest) > 0 {
		va.Sub = rest[0]
	}
	if va.Sub == "auto-unseal" && len(rest) > 1 {
		va.AutoSub = rest[1]
	}
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case "--export":
			if i+1 < len(rest) {
				va.ExportPath = rest[i+1]
				i++
			}
		case "--from":
			if i+1 < len(rest) {
				va.FromPath = rest[i+1]
				i++
			}
		case "--schedule":
			if i+1 < len(rest) {
				va.Schedule = rest[i+1]
				i++
			}
		case "--yes":
			va.NonInteract = true
		}
	}
	return va
}

// collectCommandArgs returns all tokens after `command` in args, skipping
// --config <value> pairs and any other leading flags.
func collectCommandArgs(args []string, command string) []string {
	for i := 0; i < len(args); i++ {
		if args[i] == "--config" {
			i++
			continue
		}
		if strings.HasPrefix(args[i], "-") {
			continue
		}
		if args[i] == command {
			if i+1 < len(args) {
				return args[i+1:]
			}
			return nil
		}
	}
	return nil
}

// ─── JSON result types ────────────────────────────────────────────────────────

// StatusJSON mirrors the JSON output of `vault status -format=json`.
type StatusJSON struct {
	Initialized bool   `json:"initialized"`
	Sealed      bool   `json:"sealed"`
	Version     string `json:"version"`
	StorageType string `json:"storage_type"`
	HAEnabled   bool   `json:"ha_enabled"`
}

// InitResult mirrors the JSON output of `vault operator init -format=json`.
type InitResult struct {
	UnsealKeysB64 []string `json:"unseal_keys_b64"`
	UnsealKeysHex []string `json:"unseal_keys_hex"`
	RootToken     string   `json:"root_token"`
}

// ─── dispatch ─────────────────────────────────────────────────────────────────

// Run dispatches the vault subcommand identified by va.
func Run(cfg core.Config, va Args, proxkubeVersion string) error {
	switch va.Sub {
	case "", "status":
		return RunStatus(cfg)
	case "init":
		return RunInit(cfg, va, proxkubeVersion)
	case "unseal":
		return RunUnseal(cfg, va)
	case "export":
		return RunExport(cfg, va)
	case "auto-unseal":
		switch va.AutoSub {
		case "enable":
			return RunAutoUnsealEnable(cfg, va)
		case "disable":
			return RunAutoUnsealDisable(cfg)
		default:
			return fmt.Errorf("usage: proxkube vault auto-unseal <enable|disable> [--schedule \"*/1 * * * *\"]")
		}
	default:
		return fmt.Errorf("usage: proxkube vault <init|unseal|status|export|auto-unseal> …")
	}
}

// ─── status ───────────────────────────────────────────────────────────────────

// RunStatus prints the current Vault seal/init state and auto-unseal CronJob
// status to stdout.
func RunStatus(cfg core.Config) error {
	fmt.Println("Vault Status")
	fmt.Println(strings.Repeat("─", 60))
	st, err := FetchStatus(cfg)
	if err != nil {
		fmt.Printf("  ✗ %v\n", err)
	} else {
		marker := "sealed"
		if !st.Sealed {
			marker = "unsealed"
		}
		fmt.Printf("  Initialized: %t\n", st.Initialized)
		fmt.Printf("  Sealed:      %t  (%s)\n", st.Sealed, marker)
		fmt.Printf("  Version:     %s\n", st.Version)
		fmt.Printf("  Storage:     %s\n", st.StorageType)
	}

	client, cerr := core.NewK8sClient(cfg)
	if cerr == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := client.BatchV1().CronJobs(Namespace).Get(ctx, AutoUnsealCronName, metav1.GetOptions{})
		if err == nil {
			fmt.Println("  Auto-Unseal: enabled (CronJob present)")
		} else {
			fmt.Println("  Auto-Unseal: disabled")
		}
		err = ensureKeysSecret(ctx, client, cfg)
		if err == nil {
			fmt.Println("  Keys Secret: present (vault/" + UnsealSecretName + ")")
		} else {
			fmt.Println("  Keys Secret: absent — run 'proxkube vault init'")
		}
	}
	return nil
}

// FetchStatus executes `vault status -format=json` inside vault-0 and returns
// the parsed result.
func FetchStatus(cfg core.Config) (StatusJSON, error) {
	out, _, err := k8shelpers.ExecInPod(cfg, Namespace, StatefulPod, "",
		[]string{"vault", "status", "-format=json"}, nil)
	// `vault status` exits 2 when sealed, which SPDY surfaces as err — JSON is still valid.
	if strings.TrimSpace(out) == "" {
		return StatusJSON{}, fmt.Errorf("vault status: %w", err)
	}
	var st StatusJSON
	if jerr := json.Unmarshal([]byte(out), &st); jerr != nil {
		return StatusJSON{}, fmt.Errorf("parse status json: %w (out=%q)", jerr, out)
	}
	return st, nil
}

// ─── init ─────────────────────────────────────────────────────────────────────

// RunInit initializes Vault, persists unseal keys, optionally exports them,
// and unseals with the threshold number of keys.
func RunInit(cfg core.Config, va Args, proxkubeVersion string) error {
	st, err := FetchStatus(cfg)
	if err != nil {
		return err
	}
	if st.Initialized {
		return fmt.Errorf("vault is already initialized — use 'proxkube vault unseal' if sealed")
	}

	fmt.Printf("Initializing Vault (%d-of-%d shares)…\n", InitKeyThreshold, InitKeyShares)
	out, stderr, err := k8shelpers.ExecInPod(cfg, Namespace, StatefulPod, "",
		[]string{"vault", "operator", "init",
			"-format=json",
			fmt.Sprintf("-key-shares=%d", InitKeyShares),
			fmt.Sprintf("-key-threshold=%d", InitKeyThreshold),
		}, nil)
	if err != nil {
		return fmt.Errorf("vault init: %w\n%s\n%s", err, out, stderr)
	}

	var res InitResult
	if jerr := json.Unmarshal([]byte(out), &res); jerr != nil {
		return fmt.Errorf("parse init output: %w\nraw: %s", jerr, out)
	}
	if len(res.UnsealKeysB64) == 0 || res.RootToken == "" {
		return fmt.Errorf("init output missing keys/token:\n%s", out)
	}

	fmt.Println("\n✓ Vault initialized.")
	fmt.Println("\n── UNSEAL KEYS (store these SECURELY offline too) ──")
	for i, k := range res.UnsealKeysB64 {
		fmt.Printf("  [%d] %s\n", i+1, k)
	}
	fmt.Printf("\nRoot Token: %s\n", res.RootToken)
	fmt.Println(strings.Repeat("─", 60))

	// Persist keys + token in a K8s Secret so auto-unseal and 'vault unseal'
	// can read them without the operator re-typing anything.  etcd encryption
	// at rest is the security boundary.
	if err := WriteKeysSecret(cfg, res, proxkubeVersion); err != nil {
		return fmt.Errorf("write keys secret: %w", err)
	}
	fmt.Printf("\n• Stored in K8s Secret vault/%s (protected by etcd encryption-at-rest)\n", UnsealSecretName)

	if va.ExportPath != "" {
		if err := ExportKeysJSON(res, va.ExportPath); err != nil {
			return fmt.Errorf("export: %w", err)
		}
		fmt.Printf("• Backup written to %s — keep it offline!\n", va.ExportPath)
	}

	fmt.Println("\n• Unsealing Vault with threshold keys…")
	if err := ApplyUnseal(cfg, res.UnsealKeysB64[:InitKeyThreshold]); err != nil {
		return fmt.Errorf("unseal: %w", err)
	}
	fmt.Println("✓ Vault unsealed.")
	fmt.Println("\nNext step: 'proxkube vault auto-unseal enable' to survive pod restarts.")
	return nil
}

// WriteKeysSecret creates or updates the K8s Secret holding the unseal keys and
// root token.
func WriteKeysSecret(cfg core.Config, res InitResult, proxkubeVersion string) error {
	data, err := keysSecretData(res, proxkubeVersion)
	if err != nil {
		return err
	}
	return createOrUpdateSecret(cfg, Namespace, UnsealSecretName, data)
}

func keysSecretData(res InitResult, proxkubeVersion string) (map[string]string, error) {
	if len(res.UnsealKeysB64) < InitKeyShares {
		return nil, fmt.Errorf("init result has %d unseal keys, expected %d", len(res.UnsealKeysB64), InitKeyShares)
	}
	return map[string]string{
		"unseal-key-1":  res.UnsealKeysB64[0],
		"unseal-key-2":  res.UnsealKeysB64[1],
		"unseal-key-3":  res.UnsealKeysB64[2],
		"unseal-key-4":  res.UnsealKeysB64[3],
		"unseal-key-5":  res.UnsealKeysB64[4],
		"root-token":    res.RootToken,
		"threshold":     fmt.Sprintf("%d", InitKeyThreshold),
		"generated-at":  time.Now().UTC().Format(time.RFC3339),
		"generated-by":  "proxkube " + proxkubeVersion,
		"keys-json":     EncodeInitJSON(res),
		"keys-required": "3",
	}, nil
}

// EncodeInitJSON marshals res as indented JSON, returning the empty string on
// error (callers treat this as a best-effort field).
func EncodeInitJSON(res InitResult) string {
	b, _ := json.MarshalIndent(res, "", "  ")
	return string(b)
}

// ExportKeysJSON writes res as indented JSON to path with mode 0600.
func ExportKeysJSON(res InitResult, path string) error {
	b, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

// ─── unseal ───────────────────────────────────────────────────────────────────

// RunUnseal loads keys (from a file or the K8s Secret) and unseals Vault.
func RunUnseal(cfg core.Config, va Args) error {
	keys, err := LoadUnsealKeys(cfg, va)
	if err != nil {
		return err
	}
	st, err := FetchStatus(cfg)
	if err != nil {
		return err
	}
	if !st.Initialized {
		return fmt.Errorf("vault is not initialized — run 'proxkube vault init' first")
	}
	if !st.Sealed {
		fmt.Println("✓ Vault is already unsealed.")
		return nil
	}
	fmt.Printf("Unsealing Vault with %d keys…\n", InitKeyThreshold)
	if err := ApplyUnseal(cfg, keys); err != nil {
		return err
	}
	fmt.Println("✓ Vault unsealed.")
	return nil
}

// LoadUnsealKeys returns the unseal keys from va.FromPath (JSON backup) or
// from the vault-unseal-keys K8s Secret.
func LoadUnsealKeys(cfg core.Config, va Args) ([]string, error) {
	if va.FromPath != "" {
		b, err := os.ReadFile(va.FromPath)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", va.FromPath, err)
		}
		var res InitResult
		if jerr := json.Unmarshal(b, &res); jerr != nil {
			return nil, fmt.Errorf("parse %s: %w", va.FromPath, jerr)
		}
		if len(res.UnsealKeysB64) < InitKeyThreshold {
			return nil, fmt.Errorf("%s has only %d keys (need %d)", va.FromPath, len(res.UnsealKeysB64), InitKeyThreshold)
		}
		return res.UnsealKeysB64[:InitKeyThreshold], nil
	}

	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := ensureKeysSecret(ctx, client, cfg); err != nil {
		return nil, fmt.Errorf("read %s/%s: %w — run 'proxkube vault init' or pass --from <backup.json>",
			Namespace, UnsealSecretName, err)
	}
	sec, err := client.CoreV1().Secrets(Namespace).Get(ctx, UnsealSecretName, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("read %s/%s: %w", Namespace, UnsealSecretName, err)
	}
	keys := make([]string, 0, InitKeyThreshold)
	for i := 1; i <= InitKeyShares; i++ {
		k := strings.TrimSpace(string(sec.Data[fmt.Sprintf("unseal-key-%d", i)]))
		if k != "" {
			keys = append(keys, k)
		}
		if len(keys) >= InitKeyThreshold {
			break
		}
	}
	if len(keys) < InitKeyThreshold {
		return nil, fmt.Errorf("secret %s has only %d unseal keys", UnsealSecretName, len(keys))
	}
	return keys, nil
}

// RunExport writes the unseal keys and root token (the `vault operator init`
// JSON) to va.ExportPath with mode 0600, or to stdout when no path is given.
func RunExport(cfg core.Config, va Args) error {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := ensureKeysSecret(ctx, client, cfg); err != nil {
		return fmt.Errorf("keys secret vault/%s missing — run 'proxkube vault init' first", UnsealSecretName)
	}
	sec, err := client.CoreV1().Secrets(Namespace).Get(ctx, UnsealSecretName, metav1.GetOptions{})
	if err != nil {
		return err
	}
	raw := sec.Data["keys-json"]
	if len(raw) == 0 {
		return fmt.Errorf("secret vault/%s has no keys-json field", UnsealSecretName)
	}
	if va.ExportPath == "" {
		fmt.Println(string(raw))
		return nil
	}
	if err := os.WriteFile(va.ExportPath, raw, 0o600); err != nil {
		return err
	}
	fmt.Printf("✓ Vault keys written to %s — store them in a password manager, then delete the file.\n", va.ExportPath)
	return nil
}

// ensureKeysSecret makes sure vault-unseal-keys exists, adopting the keys from
// vault-init-keys (written by the addon post-install hook) when only that one
// is present. Returns the lookup error when neither secret exists.
func ensureKeysSecret(ctx context.Context, client kubernetes.Interface, _ core.Config) error {
	_, err := client.CoreV1().Secrets(Namespace).Get(ctx, UnsealSecretName, metav1.GetOptions{})
	if err == nil || !apierrors.IsNotFound(err) {
		return err
	}
	legacy, lerr := client.CoreV1().Secrets(Namespace).Get(ctx, InitSecretName, metav1.GetOptions{})
	if lerr != nil {
		return err
	}
	res, perr := ParseInitJSON(legacy.Data["init.json"])
	if perr != nil {
		return fmt.Errorf("%s/%s: %w", Namespace, InitSecretName, perr)
	}
	data, derr := keysSecretData(res, "(adopted from "+InitSecretName+")")
	if derr != nil {
		return derr
	}
	sec := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: UnsealSecretName, Namespace: Namespace},
		Type:       corev1.SecretTypeOpaque,
		StringData: data,
	}
	if _, cerr := client.CoreV1().Secrets(Namespace).Create(ctx, sec, metav1.CreateOptions{}); cerr != nil {
		return cerr
	}
	fmt.Printf("  adopted unseal keys from vault/%s into vault/%s\n", InitSecretName, UnsealSecretName)
	return nil
}

// ParseInitJSON parses `vault operator init -format=json` output.
func ParseInitJSON(raw []byte) (InitResult, error) {
	var res InitResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return res, fmt.Errorf("parse init json: %w", err)
	}
	if len(res.UnsealKeysB64) < InitKeyThreshold {
		return res, fmt.Errorf("init json has only %d unseal keys (need %d)", len(res.UnsealKeysB64), InitKeyThreshold)
	}
	return res, nil
}

// ApplyUnseal runs `vault operator unseal` for each key sequentially.
func ApplyUnseal(cfg core.Config, keys []string) error {
	for i, k := range keys {
		out, stderr, err := k8shelpers.ExecInPod(cfg, Namespace, StatefulPod, "",
			[]string{"vault", "operator", "unseal", k}, nil)
		if err != nil {
			return fmt.Errorf("unseal key %d: %w\n%s\n%s", i+1, err, out, stderr)
		}
	}
	return nil
}

// ─── auto-unseal CronJob ──────────────────────────────────────────────────────

// RunAutoUnsealEnable creates the RBAC resources and CronJob for auto-unseal.
func RunAutoUnsealEnable(cfg core.Config, va Args) error {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Preflight: keys secret must exist.
	if err := ensureKeysSecret(ctx, client, cfg); err != nil {
		return fmt.Errorf("keys secret vault/%s missing — run 'proxkube vault init' first", UnsealSecretName)
	}

	if err := EnsureAutoUnsealRBAC(ctx, client); err != nil {
		return err
	}
	if err := EnsureAutoUnsealCronJob(ctx, client, va.Schedule); err != nil {
		return err
	}
	fmt.Printf("✓ Auto-unseal enabled — CronJob vault/%s runs %s.\n", AutoUnsealCronName, va.Schedule)
	fmt.Println("  On vault-0 restart, the pod will be re-unsealed within ~60 seconds.")
	return nil
}

// RunAutoUnsealDisable removes the CronJob and all associated RBAC resources.
func RunAutoUnsealDisable(cfg core.Config) error {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	del := func(kind string, fn func() error) {
		if err := fn(); err == nil {
			fmt.Printf("  • %s deleted\n", kind)
		} else if apierrors.IsNotFound(err) {
			fmt.Printf("  • %s not present\n", kind)
		} else {
			fmt.Printf("  • %s delete failed: %v\n", kind, err)
		}
	}
	del("CronJob", func() error {
		return client.BatchV1().CronJobs(Namespace).Delete(ctx, AutoUnsealCronName, metav1.DeleteOptions{})
	})
	del("RoleBinding", func() error {
		return client.RbacV1().RoleBindings(Namespace).Delete(ctx, AutoUnsealSAName, metav1.DeleteOptions{})
	})
	del("Role", func() error {
		return client.RbacV1().Roles(Namespace).Delete(ctx, AutoUnsealSAName, metav1.DeleteOptions{})
	})
	del("ServiceAccount", func() error {
		return client.CoreV1().ServiceAccounts(Namespace).Delete(ctx, AutoUnsealSAName, metav1.DeleteOptions{})
	})
	fmt.Println("✓ Auto-unseal disabled.")
	return nil
}

// EnsureAutoUnsealRBAC creates (or skips when already present) the
// ServiceAccount, Role, and RoleBinding used by the auto-unseal CronJob.
func EnsureAutoUnsealRBAC(ctx context.Context, client *kubernetes.Clientset) error {
	sa := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: AutoUnsealSAName, Namespace: Namespace}}
	if _, err := client.CoreV1().ServiceAccounts(Namespace).Create(ctx, sa, metav1.CreateOptions{}); err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("sa: %w", err)
	}
	role := &rbacv1.Role{
		ObjectMeta: metav1.ObjectMeta{Name: AutoUnsealSAName, Namespace: Namespace},
		Rules: []rbacv1.PolicyRule{{
			APIGroups:     []string{""},
			Resources:     []string{"secrets"},
			ResourceNames: []string{UnsealSecretName},
			Verbs:         []string{"get"},
		}},
	}
	_, err := client.RbacV1().Roles(Namespace).Create(ctx, role, metav1.CreateOptions{})
	if err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("role: %w", err)
	}
	rb := &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: AutoUnsealSAName, Namespace: Namespace},
		Subjects:   []rbacv1.Subject{{Kind: "ServiceAccount", Name: AutoUnsealSAName, Namespace: Namespace}},
		RoleRef:    rbacv1.RoleRef{Kind: "Role", Name: AutoUnsealSAName, APIGroup: "rbac.authorization.k8s.io"},
	}
	_, err = client.RbacV1().RoleBindings(Namespace).Create(ctx, rb, metav1.CreateOptions{})
	if err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("rolebinding: %w", err)
	}
	return nil
}

const autoUnsealScript = `set -eu
VAULT_ADDR="${VAULT_ADDR:-http://vault.vault.svc:8200}"
export VAULT_ADDR

# 'vault status' exits 2 when sealed, 0 when unsealed, 1 on error.
vault status >/dev/null 2>&1 && exit 0
rc=$?
if [ "$rc" != "2" ]; then
  echo "vault status rc=$rc — not sealed, not reachable; skipping"
  exit 0
fi

for i in 1 2 3; do
  k="$(cat /keys/unseal-key-$i 2>/dev/null || true)"
  if [ -z "$k" ]; then continue; fi
  vault operator unseal "$k" >/dev/null || true
done

vault status >/dev/null 2>&1 && echo "unsealed" || echo "still sealed after attempts"
`

// EnsureAutoUnsealCronJob creates or updates the auto-unseal CronJob.
func EnsureAutoUnsealCronJob(ctx context.Context, client *kubernetes.Clientset, schedule string) error {
	one := int32(1)
	hist := int32(3)
	failHist := int32(1)
	backoff := int32(2)
	job := &batchv1.CronJob{
		ObjectMeta: metav1.ObjectMeta{Name: AutoUnsealCronName, Namespace: Namespace},
		Spec: batchv1.CronJobSpec{
			Schedule:                   schedule,
			ConcurrencyPolicy:          batchv1.ForbidConcurrent,
			SuccessfulJobsHistoryLimit: &hist,
			FailedJobsHistoryLimit:     &failHist,
			JobTemplate: batchv1.JobTemplateSpec{
				Spec: batchv1.JobSpec{
					BackoffLimit: &backoff,
					Parallelism:  &one,
					Completions:  &one,
					Template: corev1.PodTemplateSpec{
						Spec: corev1.PodSpec{
							RestartPolicy:      corev1.RestartPolicyOnFailure,
							ServiceAccountName: AutoUnsealSAName,
							Containers: []corev1.Container{{
								Name:    "unseal",
								Image:   AutoUnsealDefaultImg,
								Command: []string{"/bin/sh", "-c", autoUnsealScript},
								VolumeMounts: []corev1.VolumeMount{{
									Name:      "keys",
									MountPath: "/keys",
									ReadOnly:  true,
								}},
							}},
							Volumes: []corev1.Volume{{
								Name: "keys",
								VolumeSource: corev1.VolumeSource{
									Secret: &corev1.SecretVolumeSource{
										SecretName: UnsealSecretName,
										Items: []corev1.KeyToPath{
											{Key: "unseal-key-1", Path: "unseal-key-1"},
											{Key: "unseal-key-2", Path: "unseal-key-2"},
											{Key: "unseal-key-3", Path: "unseal-key-3"},
										},
									},
								},
							}},
						},
					},
				},
			},
		},
	}

	existing, err := client.BatchV1().CronJobs(Namespace).Get(ctx, AutoUnsealCronName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err := client.BatchV1().CronJobs(Namespace).Create(ctx, job, metav1.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	job.ResourceVersion = existing.ResourceVersion
	_, err = client.BatchV1().CronJobs(Namespace).Update(ctx, job, metav1.UpdateOptions{})
	return err
}

// ─── internal helpers ─────────────────────────────────────────────────────────

// createOrUpdateSecret creates or updates a K8s StringData Secret.
func createOrUpdateSecret(cfg core.Config, namespace, name string, stringData map[string]string) error {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		StringData: stringData,
	}
	_, getErr := client.CoreV1().Secrets(namespace).Get(ctx, name, metav1.GetOptions{})
	switch {
	case apierrors.IsNotFound(getErr):
		_, err = client.CoreV1().Secrets(namespace).Create(ctx, secret, metav1.CreateOptions{})
	case getErr == nil:
		_, err = client.CoreV1().Secrets(namespace).Update(ctx, secret, metav1.UpdateOptions{})
	default:
		err = getErr
	}
	return err
}
