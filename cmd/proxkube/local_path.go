package main

// local_path.go — "local-path" addon (Rancher local-path-provisioner) and the
// storage pre-check for addons that need a PersistentVolumeClaim.

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/manifest"

	storagev1 "k8s.io/api/storage/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const defaultClassAnnotation = "storageclass.kubernetes.io/is-default-class"

// storageClassEnvKey maps addons whose manifests/charts create a PVC to the
// env key that can pin their StorageClass.
var storageClassEnvKey = map[string]string{
	"uptime-kuma": "UPTIME_KUMA_STORAGE_CLASS",
	"vaultwarden": "VAULTWARDEN_STORAGE_CLASS",
	"gitea":       "GITEA_STORAGE_CLASS",
	"harbor":      "HARBOR_STORAGE_CLASS",
}

// hasDefaultStorageClass reports whether one of the classes is marked default.
func hasDefaultStorageClass(classes []storagev1.StorageClass) bool {
	for _, sc := range classes {
		if strings.EqualFold(sc.Annotations[defaultClassAnnotation], "true") ||
			strings.EqualFold(sc.Annotations["storageclass.beta.kubernetes.io/is-default-class"], "true") {
			return true
		}
	}
	return false
}

// storageMissingFor returns a non-empty reason when addon needs a PVC but the
// cluster cannot provision one: no explicit StorageClass configured (and
// Longhorn not installed) and no default StorageClass present. Without this
// check the install waits minutes for a pod that can never start.
func storageMissingFor(addon, explicitClass string, classes []storagev1.StorageClass) string {
	if _, needsPVC := storageClassEnvKey[addon]; !needsPVC {
		return ""
	}
	if explicitClass != "" || hasDefaultStorageClass(classes) {
		return ""
	}
	return fmt.Sprintf("addon '%s' needs persistent storage, but the cluster has no default StorageClass.\n"+
		"  Install one first: 'proxkube addon install local-path' (small/single-node clusters) or 'longhorn' (replicated, 3+ nodes)", addon)
}

// checkAddonStorage fails fast when the addon cannot get a volume.
func checkAddonStorage(cfg runtimeConfig, addon string) error {
	envKey, ok := storageClassEnvKey[addon]
	if !ok {
		return nil
	}
	explicit := storageClassForAddon(cfg, envKey)
	client, err := newKubernetesClient(cfg)
	if err != nil {
		return nil // reachability errors surface in the install itself
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	list, err := client.StorageV1().StorageClasses().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil
	}
	if reason := storageMissingFor(addon, explicit, list.Items); reason != "" {
		return fmt.Errorf("%s", reason)
	}
	return nil
}

// localPathShouldBeDefault decides whether the local-path StorageClass gets the
// default annotation: not when LOCAL_PATH_DEFAULT_CLASS=false, and not when
// another class is already default (two defaults make PVC binding ambiguous).
func localPathShouldBeDefault(cfg runtimeConfig, classes []storagev1.StorageClass) bool {
	if strings.EqualFold(strings.TrimSpace(envString(cfg, "LOCAL_PATH_DEFAULT_CLASS")), "false") {
		return false
	}
	for _, sc := range classes {
		if sc.Name != "local-path" && hasDefaultStorageClass([]storagev1.StorageClass{sc}) {
			fmt.Printf("  local-path: StorageClass %q is already default — local-path stays non-default\n", sc.Name)
			return false
		}
	}
	return true
}

// runLocalPathInstall applies the pinned local-path-provisioner manifest and
// waits for the provisioner.
func runLocalPathInstall(cfg runtimeConfig) error {
	fmt.Println("Installing addon: local-path")
	client, err := newKubernetesClient(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	var classes []storagev1.StorageClass
	if list, lerr := client.StorageV1().StorageClasses().List(ctx, metav1.ListOptions{}); lerr == nil {
		classes = list.Items
	}
	makeDefault := localPathShouldBeDefault(cfg, classes)
	ann := ""
	if makeDefault {
		ann = "  annotations:\n    " + defaultClassAnnotation + ": \"true\"\n"
	}
	if err := manifestApply(cfg, manifest.LocalPathStorage, manifest.LocalPathVars{DefaultClassAnnotation: ann}); err != nil {
		return fmt.Errorf("local-path: apply: %w", err)
	}
	fmt.Println("  local-path: provisioner and StorageClass 'local-path' applied (volumes under /opt/local-path-provisioner on each node)")

	for ctx.Err() == nil {
		dep, gerr := client.AppsV1().Deployments("local-path-storage").Get(ctx, "local-path-provisioner", metav1.GetOptions{})
		if gerr == nil && dep.Status.ReadyReplicas > 0 {
			fmt.Printf("  local-path: ✓ ready (default StorageClass: %v)\n", makeDefault)
			return nil
		}
		time.Sleep(5 * time.Second)
	}
	return fmt.Errorf("local-path: provisioner not ready after 3m")
}
