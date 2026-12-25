package postinstall

import (
	"fmt"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/kubectl"
	"github.com/MarcelSchindel/proxkube/internal/manifest"
)

const (
	veleroNamespace = "velero"
	veleroSecret    = "velero-s3"
	// the plugin that talks S3; its minor version belongs to that of Velero
	veleroPlugin    = "velero/velero-plugin-for-aws:v1.14.0"
	veleroMinioURL  = "http://minio.velero.svc.cluster.local:9000"
	veleroPBSBucket = "velero"
)

func veleroOnPBS(cfg core.Config) bool {
	return strings.EqualFold(strings.TrimSpace(envString(cfg, "VELERO_BACKEND")), "pbs")
}

// VeleroValuesYAML tells Velero where its backups go and lets it save
// everything each night, the data in the volumes included. The credentials are
// in a Secret that VeleroPreInstall creates, not in the values.
func VeleroValuesYAML(cfg core.Config) string {
	bucket, region, url := veleroPBSBucket, "minio", veleroMinioURL
	if !veleroOnPBS(cfg) {
		bucket = orDefault(envString(cfg, "VELERO_S3_BUCKET"), "velero-backups")
		region = orDefault(envString(cfg, "VELERO_S3_REGION"), "us-east-1")
		url = strings.TrimSpace(envString(cfg, "VELERO_S3_URL"))
	}
	var b strings.Builder
	fmt.Fprintf(&b, `initContainers:
  - name: velero-plugin-for-aws
    image: %s
    volumeMounts:
      - mountPath: /target
        name: plugins
credentials:
  useSecret: true
  existingSecret: %s
snapshotsEnabled: false
deployNodeAgent: true
configuration:
  defaultVolumesToFsBackup: true
  backupStorageLocation:
    - name: default
      provider: aws
      bucket: %q
      default: true
      config:
        region: %q
`, veleroPlugin, veleroSecret, bucket, region)
	if url != "" { // empty = AWS itself
		fmt.Fprintf(&b, "        s3Url: %q\n        s3ForcePathStyle: \"true\"\n", url)
	}
	b.WriteString(`schedules:
  nightly:
    schedule: "30 2 * * *"
    template:
      ttl: 336h0m0s
      includedNamespaces: ["*"]
      excludedNamespaces: ["velero"]
`)
	return b.String()
}

func orDefault(v, fallback string) string {
	if v = strings.TrimSpace(v); v == "" {
		return fallback
	}
	return v
}

// VeleroPreInstall creates the Secret with the S3 credentials, and with
// VELERO_BACKEND=pbs the S3 server itself.
func VeleroPreInstall(cfg core.Config) error {
	EnsureNamespace(cfg, veleroNamespace)
	user := strings.TrimSpace(envString(cfg, "VELERO_S3_ACCESS_KEY"))
	password := strings.TrimSpace(envString(cfg, "VELERO_S3_SECRET_KEY"))
	if veleroOnPBS(cfg) {
		var err error
		if user, password, err = veleroMinio(cfg); err != nil {
			return err
		}
	}
	if user == "" || password == "" {
		return fmt.Errorf("velero: VELERO_S3_ACCESS_KEY and VELERO_S3_SECRET_KEY must be set, or VELERO_BACKEND=pbs")
	}
	ini := fmt.Sprintf("[default]\naws_access_key_id=%s\naws_secret_access_key=%s\n", user, password)
	if err := createOrUpdateSecret(cfg, veleroNamespace, veleroSecret, map[string]string{"cloud": ini}); err != nil {
		return fmt.Errorf("velero: store S3 credentials: %w", err)
	}
	return nil
}

// veleroMinio runs MinIO in the cluster with its data on an NFS export, for
// example of a Proxmox Backup Server. It returns the credentials.
func veleroMinio(cfg core.Config) (user, password string, err error) {
	server := orDefault(envString(cfg, "VELERO_PBS_NFS_SERVER"), envString(cfg, "PROXMOX_HOST"))
	path := strings.TrimSpace(envString(cfg, "VELERO_PBS_NFS_PATH"))
	if server == "" || path == "" {
		return "", "", fmt.Errorf("velero: VELERO_BACKEND=pbs needs VELERO_PBS_NFS_SERVER and VELERO_PBS_NFS_PATH")
	}
	fmt.Println("  velero: applying PBS PersistentVolume + PVC")
	if err := manifestApply(cfg, manifest.VeleroPBSPVC, manifest.VeleroPBSVars{
		Size: orDefault(envString(cfg, "VELERO_PBS_SIZE"), "100Gi"), NFSServer: server, NFSPath: path,
	}); err != nil {
		return "", "", fmt.Errorf("velero: pbs pv/pvc: %w", err)
	}
	// keep the credentials across re-installs, the data belongs to them
	user = existingSecretValue(cfg, veleroNamespace, "minio-credentials", "root-user")
	password = existingSecretValue(cfg, veleroNamespace, "minio-credentials", "root-password")
	if user == "" || password == "" {
		user, password = randPass(16), randPass(32)
	}
	if err := createOrUpdateSecret(cfg, veleroNamespace, "minio-credentials",
		map[string]string{"root-user": user, "root-password": password}); err != nil {
		return "", "", fmt.Errorf("velero: store MinIO credentials: %w", err)
	}
	fmt.Println("  velero: applying in-cluster MinIO backed by the NFS mount")
	if err := manifestApply(cfg, manifest.VeleroMinio, manifest.MinioVars{Bucket: veleroPBSBucket}); err != nil {
		return "", "", fmt.Errorf("velero: minio: %w", err)
	}
	return user, password, nil
}

// VeleroPostInstall waits until Velero reaches its storage. Without this check
// a wrong key would only be noticed when a backup is needed.
func VeleroPostInstall(cfg core.Config) error {
	fmt.Println("  velero: checking access to the backup storage …")
	var phase, message string
	for range 24 {
		out, err := kubectl.Run(cfg, "-n", veleroNamespace, "get", "backupstoragelocation", "default", "-o", "jsonpath={.status.phase}|{.status.message}")
		if err == nil {
			phase, message, _ = strings.Cut(strings.TrimSpace(out), "|")
		}
		if phase == "Available" {
			fmt.Println("  velero: ✓ storage reachable, a backup of everything runs every night at 02:30 UTC and is kept for 14 days")
			return nil
		}
		time.Sleep(5 * time.Second)
	}
	return fmt.Errorf("velero is installed, but cannot reach the backup storage (%s): %s", orDefault(phase, "no answer"), orDefault(message, "see proxkube logs velero"))
}
