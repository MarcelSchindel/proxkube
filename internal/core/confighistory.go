package core

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// confighistory.go – earlier versions of a config. They lie in
// .history/<name>/<time>.env next to it, where proxkube Desktop keeps them too.

const (
	versionTime  = "20060102-150405"
	versionsKept = 50
)

// ConfigVersion is an earlier state of a config.
type ConfigVersion struct {
	File string    `json:"file"`
	Time time.Time `json:"time"`
}

// ConfigChange is one key that differs between two states.
type ConfigChange struct {
	Key string `json:"key"`
	Old string `json:"old"`
	New string `json:"new"`
}

func historyDir(path string) string {
	return filepath.Join(filepath.Dir(path), ".history", strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
}

// BackupConfig keeps the present state, if it differs from the last one kept.
// An encrypted config stays encrypted.
func BackupConfig(path string) error {
	now, err := ReadConfigFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	versions, err := ConfigVersions(path)
	if err != nil {
		return err
	}
	if len(versions) > 0 {
		if last, err := ReadConfigFile(versions[0].File); err == nil && bytes.Equal(bytes.TrimSpace(last), bytes.TrimSpace(now)) {
			return nil
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	dir := historyDir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	t := time.Now()
	for len(versions) > 0 && !t.Truncate(time.Second).After(versions[0].Time) { // two changes within a second
		t = versions[0].Time.Add(time.Second)
	}
	if err := os.WriteFile(filepath.Join(dir, t.Format(versionTime)+".env"), raw, 0o600); err != nil {
		return err
	}
	for i := versionsKept - 1; i < len(versions); i++ {
		_ = os.Remove(versions[i].File)
	}
	return nil
}

// ConfigVersions lists the earlier states, the newest first.
func ConfigVersions(path string) ([]ConfigVersion, error) {
	files, err := filepath.Glob(filepath.Join(historyDir(path), "*.env"))
	if err != nil {
		return nil, err
	}
	out := make([]ConfigVersion, 0, len(files))
	for _, f := range files {
		if t, err := time.ParseInLocation(versionTime, strings.TrimSuffix(filepath.Base(f), ".env"), time.Local); err == nil {
			out = append(out, ConfigVersion{f, t})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	return out, nil
}

// RestoreConfig brings an earlier state back. The present one is kept as a version.
func RestoreConfig(path string, v ConfigVersion) error {
	text, err := ReadConfigFile(v.File)
	if err != nil {
		return err
	}
	return WriteConfigFile(path, text)
}

// IsSecretKey reports whether the value of a config key must not be shown.
func IsSecretKey(key string) bool {
	k := strings.ToUpper(key)
	if strings.HasSuffix(k, "_KEY_FILE") || k == "PROXMOX_SSH_KEY" {
		return false
	}
	for _, s := range []string{"PASSWORD", "TOKEN", "SECRET", "_KEY", "WEBHOOK"} {
		if strings.Contains(k, s) {
			return true
		}
	}
	return false
}

// DiffConfigs lists the keys that differ. Secrets are only shown as changed.
func DiffConfigs(oldFile, newFile string) ([]ConfigChange, error) {
	a, err := ParseEnvFile(oldFile)
	if err != nil {
		return nil, err
	}
	b, err := ParseEnvFile(newFile)
	if err != nil {
		return nil, err
	}
	keys := map[string]bool{}
	for k := range a {
		keys[k] = true
	}
	for k := range b {
		keys[k] = true
	}
	show := func(k, v string) string {
		if v != "" && IsSecretKey(k) {
			return "••••"
		}
		return v
	}
	out := []ConfigChange{}
	for k := range keys {
		if a[k] != b[k] {
			out = append(out, ConfigChange{k, show(k, a[k]), show(k, b[k])})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}
