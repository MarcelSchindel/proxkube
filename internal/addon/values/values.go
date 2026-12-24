// Package values handles the Helm values of addons: converting the generated
// --set arguments into YAML, the user's own override files next to the cluster
// config, and masking secrets for display.
//
// Precedence at install/upgrade time (later wins, as with several --values):
//  1. the generated ValuesYAML of the addon
//  2. the generated --set arguments, converted to YAML (they used to win over 1 as --set)
//  3. the user's override file <config>.addon-values/<addon>.yaml
package values

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"sigs.k8s.io/yaml"
)

// overrideDir is set once from the config path (SetConfigPath).
var overrideDir string

// SetConfigPath derives the override directory from the cluster config file:
// clusters/homelab.env → clusters/homelab.addon-values/. Each cluster config
// gets its own directory, so several clusters in one folder do not share overrides.
func SetConfigPath(cfgPath string) {
	if strings.TrimSpace(cfgPath) == "" {
		overrideDir = ""
		return
	}
	abs, err := filepath.Abs(cfgPath)
	if err != nil {
		abs = cfgPath
	}
	base := strings.TrimSuffix(filepath.Base(abs), filepath.Ext(abs))
	overrideDir = filepath.Join(filepath.Dir(abs), base+".addon-values")
}

// OverridePath returns where the user's values for addon live ("" without a config path).
func OverridePath(addon string) string {
	if overrideDir == "" || !validName(addon) {
		return ""
	}
	return filepath.Join(overrideDir, addon+".yaml")
}

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

func validName(addon string) bool { return nameRe.MatchString(addon) }

// ReadOverride returns the user's override text for addon ("" if there is none).
func ReadOverride(addon string) (string, error) {
	p := OverridePath(addon)
	if p == "" {
		return "", nil
	}
	b, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// OverrideFile returns the path of a valid, non-empty override file for addon,
// "" if there is none. An invalid file is an error – installing with it would
// silently drop the user's intent.
func OverrideFile(addon string) (string, error) {
	text, err := ReadOverride(addon)
	if err != nil || strings.TrimSpace(text) == "" {
		return "", err
	}
	if err := Validate(text); err != nil {
		return "", fmt.Errorf("%s: %w", OverridePath(addon), err)
	}
	return OverridePath(addon), nil
}

// SaveOverride validates text and stores it as the override for addon. Empty
// text (or only comments) removes the override.
func SaveOverride(addon, text string) error {
	p := OverridePath(addon)
	if p == "" {
		return fmt.Errorf("no config path – cannot store addon values")
	}
	if err := Validate(text); err != nil {
		return err
	}
	if isEmptyYAML(text) {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, []byte(text), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// Validate checks that text is empty or a YAML mapping (what Helm expects).
func Validate(text string) error {
	if isEmptyYAML(text) {
		return nil
	}
	var v any
	if err := yaml.Unmarshal([]byte(text), &v); err != nil {
		return fmt.Errorf("invalid YAML: %w", err)
	}
	if _, ok := v.(map[string]any); !ok {
		return fmt.Errorf("invalid values: top level must be a mapping (key: value)")
	}
	return nil
}

func isEmptyYAML(text string) bool {
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimSpace(l)
		if l != "" && !strings.HasPrefix(l, "#") && l != "---" {
			return false
		}
	}
	return true
}

// ── --set → map ───────────────────────────────────────────────────────────────

// SetArgsToMap converts --set / --set-string / --set-json pairs into a values
// map; all other arguments are returned unchanged in rest. Values are typed
// like Helm's --set (true/false, null, integers); commas are NOT split into
// several assignments, so passwords containing commas survive.
func SetArgsToMap(args []string) (m map[string]any, rest []string, err error) {
	m = map[string]any{}
	for i := 0; i < len(args); i++ {
		flag := args[i]
		var expr string
		switch {
		case flag == "--set" || flag == "--set-string" || flag == "--set-json":
			if i+1 >= len(args) {
				return nil, nil, fmt.Errorf("%s without value", flag)
			}
			expr = args[i+1]
			i++
		case strings.HasPrefix(flag, "--set=") || strings.HasPrefix(flag, "--set-string=") || strings.HasPrefix(flag, "--set-json="):
			eq := strings.Index(flag, "=")
			expr, flag = flag[eq+1:], flag[:eq]
		default:
			rest = append(rest, flag)
			continue
		}
		key, raw, ok := strings.Cut(expr, "=")
		if !ok {
			return nil, nil, fmt.Errorf("%s %q: missing '='", flag, expr)
		}
		var val any
		switch flag {
		case "--set-string":
			val = raw
		case "--set-json":
			if err := json.Unmarshal([]byte(raw), &val); err != nil {
				return nil, nil, fmt.Errorf("--set-json %s: %w", key, err)
			}
		default:
			val = typed(strings.ReplaceAll(raw, `\,`, ","))
		}
		if err := setPath(m, key, val); err != nil {
			return nil, nil, err
		}
	}
	return m, rest, nil
}

func typed(s string) any {
	switch s {
	case "true":
		return true
	case "false":
		return false
	case "null":
		return nil
	}
	if s != "" && (s == "0" || s[0] != '0') && !strings.HasPrefix(s, "-0") {
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n
		}
	}
	return s
}

var segRe = regexp.MustCompile(`^([^\[\]]+)((?:\[\d+\])*)$`)
var idxRe = regexp.MustCompile(`\[(\d+)\]`)

// setPath assigns val at a Helm-style path like a.b[0].c (escaped dots: a\.b).
func setPath(m map[string]any, path string, val any) error {
	parts := splitPath(path)
	if len(parts) == 0 {
		return fmt.Errorf("empty key")
	}
	var cur any = m
	for pi, part := range parts {
		sm := segRe.FindStringSubmatch(part)
		if sm == nil {
			return fmt.Errorf("unsupported key %q", path)
		}
		name := sm[1]
		var idx []int
		for _, x := range idxRe.FindAllStringSubmatch(sm[2], -1) {
			n, _ := strconv.Atoi(x[1])
			idx = append(idx, n)
		}
		last := pi == len(parts)-1
		obj, ok := cur.(map[string]any)
		if !ok {
			return fmt.Errorf("key %q: %s is not a mapping", path, name)
		}
		if len(idx) == 0 {
			if last {
				obj[name] = val
				return nil
			}
			next, ok := obj[name].(map[string]any)
			if !ok {
				next = map[string]any{}
				obj[name] = next
			}
			cur = next
			continue
		}
		if len(idx) > 1 {
			return fmt.Errorf("unsupported key %q: nested list index", path)
		}
		next, done := setListItem(obj, name, idx[0], val, last)
		if done {
			return nil
		}
		cur = next
	}
	return nil
}

// setListItem sets obj[name][n] (growing the list); for an inner path segment
// it returns the map at that position to continue in.
func setListItem(obj map[string]any, name string, n int, val any, last bool) (next map[string]any, done bool) {
	list, _ := obj[name].([]any)
	for len(list) <= n {
		list = append(list, nil)
	}
	obj[name] = list
	if last {
		list[n] = val
		return nil, true
	}
	next, ok := list[n].(map[string]any)
	if !ok {
		next = map[string]any{}
		list[n] = next
	}
	return next, false
}

func splitPath(p string) []string {
	var parts []string
	var b strings.Builder
	for i := 0; i < len(p); i++ {
		if p[i] == '\\' && i+1 < len(p) && p[i+1] == '.' {
			b.WriteByte('.')
			i++
			continue
		}
		if p[i] == '.' {
			parts = append(parts, b.String())
			b.Reset()
			continue
		}
		b.WriteByte(p[i])
	}
	parts = append(parts, b.String())
	return parts
}

// ── YAML helpers ──────────────────────────────────────────────────────────────

// ToYAML renders m as YAML ("" for an empty map).
func ToYAML(m map[string]any) (string, error) {
	if len(m) == 0 {
		return "", nil
	}
	b, err := yaml.Marshal(m)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// Parse reads a YAML mapping ("" → empty map).
func Parse(text string) (map[string]any, error) {
	m := map[string]any{}
	if isEmptyYAML(text) {
		return m, nil
	}
	if err := yaml.Unmarshal([]byte(text), &m); err != nil {
		return nil, err
	}
	if m == nil {
		m = map[string]any{}
	}
	return m, nil
}

// Merge deep-merges src into dst (maps recursively, everything else replaced) – like Helm with several --values.
func Merge(dst, src map[string]any) map[string]any {
	if dst == nil {
		dst = map[string]any{}
	}
	for k, v := range src {
		if sv, ok := v.(map[string]any); ok {
			if dv, ok := dst[k].(map[string]any); ok {
				dst[k] = Merge(dv, sv)
				continue
			}
		}
		dst[k] = v
	}
	return dst
}

// ── masking ───────────────────────────────────────────────────────────────────

// Masked is shown instead of a secret value.
const Masked = "••••••"

var secretKeyRe = regexp.MustCompile(`(?i)(password|passwd|secret|token|apikey|api_key|private_?key|secret_?key|credentials?|clientsecret|bootstrap)`)

// harmless keys that only name a secret (secretKeyRef.name, existingSecret, …)
var refKeyRe = regexp.MustCompile(`(?i)(^name$|^key$|existing|secretname|secretref|keyref|^secretkeyref$|_file$|path$|enabled$)`)

// Mask replaces secret-looking values in m (in place) and returns it. Lists of
// {name: X_PASSWORD, value: …} (env vars) are masked by their name, too.
func Mask(m map[string]any) map[string]any {
	maskMap(m)
	return m
}

func maskMap(m map[string]any) {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	// env-style entry: name says secret → mask value
	if n, ok := m["name"].(string); ok && secretKeyRe.MatchString(n) {
		if _, ok := m["value"].(string); ok {
			m["value"] = Masked
		}
	}
	for _, k := range keys {
		switch v := m[k].(type) {
		case map[string]any:
			maskMap(v)
		case []any:
			maskList(v)
		case string:
			if v != "" && secretKeyRe.MatchString(k) && !refKeyRe.MatchString(k) {
				m[k] = Masked
			} else if strings.Contains(v, "\n") {
				m[k] = maskText(v)
			}
		}
	}
}

func maskList(l []any) {
	for _, e := range l {
		switch v := e.(type) {
		case map[string]any:
			maskMap(v)
		case []any:
			maskList(v)
		}
	}
}

// inline configs (grafana.ini, app config files): key = value / key: value lines
var lineSecretRe = regexp.MustCompile(`(?im)^(\s*[\w.\-]*(?:password|passwd|secret|token|api_?key)[\w.\-]*\s*[:=]\s*)(\S.*)$`)

func maskText(s string) string {
	return lineSecretRe.ReplaceAllString(s, "${1}"+Masked)
}

// MaskYAML parses, masks and re-renders a YAML document. On a parse error the
// text is masked line by line instead, so secrets never leak through.
func MaskYAML(text string) string {
	m, err := Parse(text)
	if err != nil {
		return maskText(text)
	}
	out, err := ToYAML(Mask(m))
	if err != nil {
		return maskText(text)
	}
	return out
}
