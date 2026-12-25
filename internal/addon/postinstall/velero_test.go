package postinstall

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

func TestVeleroValues(t *testing.T) {
	for name, c := range map[string]struct {
		env           map[string]string
		bucket, s3URL string
	}{
		"own S3": {map[string]string{"VELERO_S3_URL": "https://s3.example.net", "VELERO_S3_BUCKET": "mine", "VELERO_S3_SECRET_KEY": "s3cret"}, "mine", "https://s3.example.net"},
		"AWS":    {map[string]string{"VELERO_S3_SECRET_KEY": "s3cret"}, "velero-backups", ""},
		"PBS":    {map[string]string{"VELERO_BACKEND": "pbs"}, veleroPBSBucket, veleroMinioURL},
	} {
		y := VeleroValuesYAML(core.Config{RawEnv: c.env})
		if strings.Contains(y, "s3cret") {
			t.Errorf("%s: the key is in the values", name)
		}
		var v struct {
			Configuration struct {
				BackupStorageLocation []struct {
					Bucket string
					Config map[string]string
				} `yaml:"backupStorageLocation"`
			}
			Schedules map[string]any
		}
		if err := yaml.Unmarshal([]byte(y), &v); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, y)
		}
		if l := v.Configuration.BackupStorageLocation; len(l) != 1 || l[0].Bucket != c.bucket || l[0].Config["s3Url"] != c.s3URL || len(v.Schedules) != 1 {
			t.Errorf("%s: %+v", name, v)
		}
	}
}
