package mcpserver

import (
	"regexp"
	"sort"
	"strings"
)

var (
	secretKey = regexp.MustCompile(`(?i)(pass|secret|token|api_?key|access_key|private)`)
	// name=value, "name": "value", name: value – the name says that it is secret
	secretPair = regexp.MustCompile(`(?i)([\w.-]*(?:password|passwd|secret|token|api[_-]?key|access[_-]?key)["']?\s*[:=]\s*["']?)([^\s"',;&]{4,})`)
	bearer     = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]{8,}`)
	jwt        = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]*`)
	pem        = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(-----END [A-Z ]*PRIVATE KEY-----|$)`)
)

// redactor hides secrets in everything that leaves this process: the values
// from the configuration, and whatever looks like one in logs.
type redactor struct{ values []string }

func newRedactor(env map[string]string) redactor {
	var r redactor
	for k, v := range env {
		if v = strings.TrimSpace(v); len(v) >= 6 && secretKey.MatchString(k) && !strings.ContainsAny(v, `/\`) {
			r.values = append(r.values, v)
		}
	}
	// a value that contains another one goes first
	sort.Slice(r.values, func(i, j int) bool { return len(r.values[i]) > len(r.values[j]) })
	return r
}

func (r redactor) clean(s string) string {
	for _, v := range r.values {
		s = strings.ReplaceAll(s, v, "••••")
	}
	s = pem.ReplaceAllString(s, "••••")
	s = jwt.ReplaceAllString(s, "••••")
	s = bearer.ReplaceAllString(s, "$1 ••••")
	return secretPair.ReplaceAllString(s, "$1••••")
}
