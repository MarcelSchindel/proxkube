package gitops

// secrets.go – nothing that looks like a password may get into Git, where it
// would stay in the history for ever.

import (
	"encoding/base64"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

var (
	secretName = regexp.MustCompile(`(?i)(pass(word|wd|phrase)?|token|secret|credential|apikey|api_key|private_?key|access_?key|encryption_?key|_key)$`)
	// settings that say where a password is, not what it is
	pointer = regexp.MustCompile(`(?i)(existing|fromsecret$|ref$|name$|namespace$|keys?ref|secretkey$|(user|password|token|secret)key$|enabled$|automount|create$|mount)`)
)

// findSecrets returns the paths of values that look like a password.
func findSecrets(v any) []string {
	var out []string
	walk("", v, func(path, key, val string) {
		if val != "" && secretName.MatchString(key) && !pointer.MatchString(key) && !strings.HasPrefix(val, "$") && !strings.Contains(val, "{{") {
			out = append(out, path)
		}
	})
	sort.Strings(out)
	return out
}

func walk(path string, v any, leaf func(path, key, val string)) {
	switch t := v.(type) {
	case map[string]any:
		// {name: DB_PASSWORD, value: …} of a container
		if n, ok := t["name"].(string); ok {
			if val, ok := t["value"].(string); ok {
				leaf(path+"."+n, n, val)
			}
		}
		for k, c := range t {
			if s, ok := c.(string); ok {
				leaf(strings.TrimPrefix(path+"."+k, "."), k, s)
				continue
			}
			walk(strings.TrimPrefix(path+"."+k, "."), c, leaf)
		}
	case []any:
		for i, c := range t {
			walk(fmt.Sprintf("%s[%d]", path, i), c, leaf)
		}
	}
}

// known are the passwords of a cluster, to find them wherever they stand.
type known map[string]string // value → where it is from

func (k known) add(where, key string, val []byte) {
	s := strings.TrimSpace(string(val))
	if len(s) >= 8 && !strings.ContainsAny(s, "\n") && secretName.MatchString(key) {
		k[s] = where + "/" + key
	}
}

// in returns where a password is from that stands in the text, "" if none does.
func (k known) in(text string) string {
	for v, where := range k {
		if strings.Contains(text, v) || strings.Contains(text, base64.StdEncoding.EncodeToString([]byte(v))) {
			return where
		}
	}
	return ""
}
