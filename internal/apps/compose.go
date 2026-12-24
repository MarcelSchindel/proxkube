package apps

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"sigs.k8s.io/yaml"
)

// composeFile is the subset of docker-compose.yml that maps to Kubernetes.
type composeFile struct {
	Services map[string]composeService `json:"services"`
}

type composeService struct {
	Image       string `json:"image"`
	Build       any    `json:"build"`
	Command     any    `json:"command"`
	Entrypoint  any    `json:"entrypoint"`
	Environment any    `json:"environment"`
	Ports       []any  `json:"ports"`
	Volumes     []any  `json:"volumes"`
	MemLimit    any    `json:"mem_limit"`
	Deploy      struct {
		Resources struct {
			Limits struct {
				Memory string `json:"memory"`
			} `json:"limits"`
		} `json:"resources"`
	} `json:"deploy"`
}

// CustomOptions shape a custom app built from flags or a compose file.
type CustomOptions struct {
	VolumeSize string // default size of each volume (e.g. 5Gi)
}

var invalidName = regexp.MustCompile(`[^a-z0-9-]+`)

// SanitizeName turns a compose service or user input into a DNS label.
func SanitizeName(s string) string {
	s = invalidName.ReplaceAllString(strings.ToLower(strings.TrimSpace(s)), "-")
	s = strings.Trim(s, "-")
	if len(s) > 40 {
		s = strings.Trim(s[:40], "-")
	}
	if s != "" && (s[0] >= '0' && s[0] <= '9') {
		s = "c-" + s
	}
	return s
}

// FromCompose converts a docker-compose.yml into an app. Every service
// becomes a Deployment with a Service of the same name (so services still
// reach each other by name), every volume a PersistentVolumeClaim. Things
// Kubernetes cannot take over (build:, file bind mounts, unresolved ${VARS})
// are returned as warnings.
func FromCompose(name string, data []byte, o CustomOptions) (App, []string, error) {
	var f composeFile
	if err := yaml.Unmarshal(data, &f); err != nil {
		return App{}, nil, fmt.Errorf("docker-compose.yml: %w", err)
	}
	if len(f.Services) == 0 {
		return App{}, nil, fmt.Errorf("docker-compose.yml: no services")
	}
	if o.VolumeSize == "" {
		o.VolumeSize = "5Gi"
	}
	a := App{Name: SanitizeName(name), Label: name, Category: "Eigene", Custom: true, Description: "Aus docker-compose.yml"}
	var warns []string
	names := make([]string, 0, len(f.Services))
	for n := range f.Services {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		c, w, err := composeComponent(n, f.Services[n], o)
		warns = append(warns, w...)
		if err != nil {
			return App{}, warns, err
		}
		a.Components = append(a.Components, c)
		if a.Web == "" && len(c.Ports) > 0 && c.Ports[0].Protocol != "UDP" {
			a.Web, a.WebPort = c.Name, c.Ports[0].Port
		}
	}
	a.MemMiB = estimateMemMiB(a)
	return a, warns, Validate(a)
}

func composeComponent(n string, s composeService, o CustomOptions) (Component, []string, error) {
	var warns []string
	c := Component{Name: SanitizeName(n), Image: strings.TrimSpace(s.Image)}
	if c.Name != n {
		warns = append(warns, fmt.Sprintf("Dienst %q heißt in Kubernetes %q – Verweise darauf ggf. anpassen", n, c.Name))
	}
	if c.Image == "" {
		if s.Build != nil {
			return c, warns, fmt.Errorf("service %s: build is not supported – push the image to a registry and set image", n)
		}
		return c, warns, fmt.Errorf("service %s: no image", n)
	}
	c.Command = stringList(s.Entrypoint)
	c.Args = stringList(s.Command)
	c.Env, warns = composeEnv(n, s.Environment, warns)
	for _, p := range s.Ports {
		port, err := parseComposePort(p)
		if err != nil {
			return c, warns, fmt.Errorf("service %s: %w", n, err)
		}
		c.Ports = append(c.Ports, port)
	}
	for i, v := range s.Volumes {
		vol, warn, ok := parseComposeVolume(c.Name, i, v, o.VolumeSize)
		if warn != "" {
			warns = append(warns, fmt.Sprintf("Dienst %s: %s", n, warn))
		}
		if ok {
			c.Volumes = append(c.Volumes, vol)
		}
	}
	c.MemMiB = parseMemMiB(s.Deploy.Resources.Limits.Memory)
	if c.MemMiB == 0 {
		c.MemMiB = parseMemMiB(fmt.Sprint(valueOr(s.MemLimit, "")))
	}
	return c, warns, nil
}

// FromImage builds a single-container app from flags.
func FromImage(name, image string, ports []int, volumes []string, env []string, o CustomOptions) (App, error) {
	if o.VolumeSize == "" {
		o.VolumeSize = "5Gi"
	}
	c := Component{Name: SanitizeName(name), Image: strings.TrimSpace(image)}
	for _, p := range ports {
		c.Ports = append(c.Ports, Port{Port: p})
	}
	for i, v := range volumes {
		path, size, _ := strings.Cut(v, "=")
		if size == "" {
			size = o.VolumeSize
		}
		c.Volumes = append(c.Volumes, Volume{Name: volumeName(c.Name, i, path), Path: path, Size: size})
	}
	for _, e := range env {
		k, v, _ := strings.Cut(e, "=")
		c.Env = append(c.Env, Env{Name: strings.TrimSpace(k), Value: v})
	}
	a := App{Name: SanitizeName(name), Label: name, Category: "Eigene", Custom: true, Description: c.Image, Components: []Component{c}}
	if len(c.Ports) > 0 {
		a.Web, a.WebPort = c.Name, c.Ports[0].Port
	}
	a.MemMiB = estimateMemMiB(a)
	return a, Validate(a)
}

// estimateMemMiB: the sum of the limits, 256 MiB per container without one.
func estimateMemMiB(a App) int64 {
	var sum int64
	for _, c := range a.Components {
		if c.MemMiB > 0 {
			sum += c.MemMiB / 2
		} else {
			sum += 256
		}
	}
	return sum
}

func valueOr(v any, def string) any {
	if v == nil {
		return def
	}
	return v
}

func stringList(v any) []string {
	switch t := v.(type) {
	case string:
		return strings.Fields(t)
	case []any:
		out := make([]string, 0, len(t))
		for _, x := range t {
			out = append(out, fmt.Sprint(x))
		}
		return out
	}
	return nil
}

var unresolved = regexp.MustCompile(`\$\{?[A-Za-z_][A-Za-z0-9_]*`)

func composeEnv(service string, v any, warns []string) ([]Env, []string) {
	var out []Env
	add := func(k, val string) {
		if unresolved.MatchString(val) {
			warns = append(warns, fmt.Sprintf("Dienst %s: %s=%s enthält eine Variable, die hier nicht ersetzt wird", service, k, val))
		}
		out = append(out, Env{Name: k, Value: val})
	}
	switch t := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			val := ""
			if t[k] != nil {
				val = fmt.Sprint(t[k])
			}
			add(k, val)
		}
	case []any:
		for _, x := range t {
			k, val, _ := strings.Cut(fmt.Sprint(x), "=")
			add(k, val)
		}
	}
	return out, warns
}

// parseComposePort handles "80", "8080:80", "127.0.0.1:8080:80", "53:53/udp"
// and the long form {target: 80, protocol: udp}. Only the container port
// matters – access goes through the Service, Ingress or port-forward.
func parseComposePort(v any) (Port, error) {
	if m, ok := v.(map[string]any); ok {
		t, err := strconv.Atoi(fmt.Sprint(m["target"]))
		if err != nil {
			return Port{}, fmt.Errorf("port %v: no target", m)
		}
		p := Port{Port: t}
		if proto, ok := m["protocol"].(string); ok && strings.EqualFold(proto, "udp") {
			p.Protocol = "UDP"
		}
		return p, nil
	}
	s := fmt.Sprint(v)
	spec, proto, _ := strings.Cut(s, "/")
	parts := strings.Split(spec, ":")
	target := parts[len(parts)-1]
	if lo, _, ok := strings.Cut(target, "-"); ok {
		target = lo // a range: take the first port
	}
	t, err := strconv.Atoi(target)
	if err != nil {
		return Port{}, fmt.Errorf("port %q not understood", s)
	}
	p := Port{Port: t}
	if strings.EqualFold(proto, "udp") {
		p.Protocol = "UDP"
	}
	return p, nil
}

// parseComposeVolume maps a compose volume to a claim. Named volumes and
// directory bind mounts become claims; read-only file mounts (config files)
// cannot be taken over and are reported.
func parseComposeVolume(component string, i int, v any, size string) (Volume, string, bool) {
	var src, target string
	if m, ok := v.(map[string]any); ok {
		src, _ = m["source"].(string)
		target, _ = m["target"].(string)
	} else {
		parts := strings.Split(fmt.Sprint(v), ":")
		switch len(parts) {
		case 1:
			target = parts[0]
		default:
			src, target = parts[0], parts[1]
		}
	}
	if !strings.HasPrefix(target, "/") {
		return Volume{}, fmt.Sprintf("Volume %v ignoriert (kein Zielpfad)", v), false
	}
	if src == "/var/run/docker.sock" {
		return Volume{}, "Docker-Socket gibt es in Kubernetes nicht – ignoriert", false
	}
	base := target[strings.LastIndex(target, "/")+1:]
	if strings.Contains(base, ".") && (strings.HasPrefix(src, ".") || strings.HasPrefix(src, "/")) {
		return Volume{}, fmt.Sprintf("Datei-Einbindung %s → %s ignoriert – die Datei nach dem Start in das Volume kopieren oder als Umgebungsvariable setzen", src, target), false
	}
	warn := ""
	if strings.HasPrefix(src, ".") || strings.HasPrefix(src, "/") {
		warn = fmt.Sprintf("Ordner %s wird ein leeres Volume (%s) – vorhandene Daten bitte selbst übertragen", src, size)
	}
	name := volumeName(component, i, target)
	if src != "" && !strings.HasPrefix(src, ".") && !strings.HasPrefix(src, "/") {
		name = SanitizeName(src)
	}
	return Volume{Name: name, Path: target, Size: size}, warn, true
}

func volumeName(component string, i int, path string) string {
	base := SanitizeName(path[strings.LastIndex(path, "/")+1:])
	if base == "" {
		base = strconv.Itoa(i)
	}
	return SanitizeName(component + "-" + base)
}

// parseMemMiB reads compose memory values like 512m, 1g, 1.5G, 256M.
func parseMemMiB(s string) int64 {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return 0
	}
	mult := 1.0 / (1024 * 1024)
	switch {
	case strings.HasSuffix(s, "gb"), strings.HasSuffix(s, "g"):
		mult, s = 1024, strings.TrimRight(s, "gb")
	case strings.HasSuffix(s, "mb"), strings.HasSuffix(s, "m"):
		mult, s = 1, strings.TrimRight(s, "mb")
	case strings.HasSuffix(s, "kb"), strings.HasSuffix(s, "k"):
		mult, s = 1.0/1024, strings.TrimRight(s, "kb")
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f <= 0 {
		return 0
	}
	return int64(f * mult)
}
