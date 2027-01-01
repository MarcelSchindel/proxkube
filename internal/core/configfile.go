package core

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
)

// EncryptedConfigHeader is the first line of a cluster config that proxkube
// Desktop stored encrypted with Windows DPAPI (bound to the Windows user).
// The rest of the file is the base64 DPAPI blob of the plain .env text.
const EncryptedConfigHeader = "#proxkube-dpapi:v1"

// ErrEncryptedConfigUnsupported is returned when an encrypted config is read
// on a system without DPAPI (anything but Windows).
var ErrEncryptedConfigUnsupported = errors.New("config is encrypted with Windows DPAPI (proxkube Desktop) – it can only be read by the same Windows user")

// IsEncryptedConfig reports whether data is a DPAPI-encrypted config.
func IsEncryptedConfig(data []byte) bool {
	return bytes.HasPrefix(bytes.TrimLeft(data, "\ufeff"), []byte(EncryptedConfigHeader))
}

// ReadConfigFile returns the plain text of a cluster config, decrypting it in
// memory if proxkube Desktop stored it encrypted. Plain files are returned as is.
func ReadConfigFile(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil || !IsEncryptedConfig(data) {
		return data, err
	}
	body := strings.TrimSpace(strings.TrimPrefix(strings.TrimLeft(string(data), "\ufeff"), EncryptedConfigHeader))
	blob, err := base64.StdEncoding.DecodeString(body)
	if err != nil {
		return nil, fmt.Errorf("%s: corrupt encrypted config: %w", path, err)
	}
	plain, err := dpapiUnprotect(blob)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return plain, nil
}

// WriteConfigFile writes plain config text to path. An existing encrypted file
// stays encrypted and existing permissions are kept; new files are owner-only.
// What was there before is kept as a version (confighistory.go).
func WriteConfigFile(path string, plain []byte) error {
	if err := BackupConfig(path); err != nil {
		return fmt.Errorf("keep the present config: %w", err)
	}
	mode := os.FileMode(0o600)
	encrypt := false
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
		if old, err := os.ReadFile(path); err == nil {
			encrypt = IsEncryptedConfig(old)
		}
	}
	out := plain
	if encrypt {
		blob, err := dpapiProtect(plain)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		out = []byte(EncryptedConfigHeader + "\n" + base64.StdEncoding.EncodeToString(blob) + "\n")
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, out, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// UpsertEnvValue sets key=value in the cluster config at path (adding it if
// missing), keeping the file encrypted if it was.
func UpsertEnvValue(path, key, value string) error {
	b, err := ReadConfigFile(path)
	if err != nil {
		return err
	}
	lines := strings.Split(string(b), "\n")
	prefix := key + "="
	replaced := false
	for i, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		if strings.HasPrefix(trimmed, key+"=") || strings.HasPrefix(trimmed, "export "+key+"=") {
			lines[i] = prefix + value
			replaced = true
		}
	}
	if !replaced {
		if len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) != "" {
			lines = append(lines, "")
		}
		lines = append(lines, prefix+value)
	}
	return WriteConfigFile(path, []byte(strings.Join(lines, "\n")))
}

// SetEnvValues sets several KEY="value" lines in a config text. A line that
// is only commented out in the template is activated where it stands; comments
// behind a value stay.
func SetEnvValues(text string, values map[string]string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		active, commented := -1, -1
		for i, l := range lines {
			t := strings.TrimPrefix(strings.TrimSpace(l), "export ")
			switch {
			case strings.HasPrefix(t, key+"="):
				active = i // the last one wins when the file is read
			case commented < 0 && strings.HasPrefix(t, "#") && strings.HasPrefix(strings.TrimLeft(t, "# "), key+"="):
				commented = i
			}
		}
		line := key + `="` + values[key] + `"`
		at := active
		if at < 0 {
			at = commented
		}
		if at < 0 {
			lines = append(lines, line)
			continue
		}
		if i := strings.LastIndex(lines[at], " #"); i > strings.Index(lines[at], "=") {
			line += "  " + strings.TrimSpace(lines[at][i:])
		}
		lines[at] = line
	}
	return strings.Join(lines, "\n")
}

// SetConfigValues changes several keys of a config file at once. Comments and
// order stay. Nothing is written when a value would be read back differently.
func SetConfigValues(path string, values map[string]string) error {
	b, err := ReadConfigFile(path)
	if err != nil {
		return err
	}
	for k, v := range values {
		if strings.ContainsAny(v, "\n\r") || strings.Contains(v, " #") || strings.Trim(strings.TrimSpace(v), `"'`) != v {
			return fmt.Errorf("%s: the value must not contain line breaks, “ #”, or quotes or spaces at its ends", k)
		}
	}
	return WriteConfigFile(path, []byte(SetEnvValues(string(b), values)))
}
