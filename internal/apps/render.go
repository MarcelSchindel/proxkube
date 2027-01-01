package apps

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/yaml"
)

// Options are the cluster-specific inputs of Render.
type Options struct {
	StorageClass string // "" = cluster default
	FQDN         string // web address when a domain is configured ("" = none)
	Isolate      bool   // only the ways in that the app needs
}

// SecretName is the Secret holding the generated values of an app.
func SecretName(app string) string { return app + "-secrets" }

// ClaimName is the PersistentVolumeClaim of a volume.
func ClaimName(app, volume string) string { return app + "-" + volume }

var sizeRe = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?(Mi|Gi|Ti)$`)

// Validate checks names, images, ports and sizes before anything is applied.
func Validate(a App) error {
	if errs := validation.IsDNS1123Label(a.Name); len(errs) > 0 {
		return fmt.Errorf("app name %q: %s", a.Name, strings.Join(errs, "; "))
	}
	if len(a.Components) == 0 {
		return fmt.Errorf("app %s has no containers", a.Name)
	}
	seen := map[string]bool{}
	for _, c := range a.Components {
		if seen[c.Name] {
			return fmt.Errorf("container name %q used twice", c.Name)
		}
		seen[c.Name] = true
		if err := validateComponent(a, c); err != nil {
			return err
		}
	}
	return nil
}

func validateComponent(a App, c Component) error {
	if errs := validation.IsDNS1035Label(c.Name); len(errs) > 0 {
		return fmt.Errorf("container name %q: %s", c.Name, strings.Join(errs, "; "))
	}
	if strings.TrimSpace(c.Image) == "" || strings.ContainsAny(c.Image, " \t\n") {
		return fmt.Errorf("container %s: invalid image %q", c.Name, c.Image)
	}
	for _, p := range c.Ports {
		if p.Port < 1 || p.Port > 65535 || p.HostPort < 0 || p.HostPort > 65535 {
			return fmt.Errorf("container %s: invalid port %d", c.Name, p.Port)
		}
	}
	for _, e := range c.Env {
		if e.Name == "" {
			return fmt.Errorf("container %s: environment variable without name", c.Name)
		}
	}
	seenVol := map[string]bool{} // a claim may be shared by several containers (compose named volumes)
	for _, v := range c.Volumes {
		if seenVol[v.Name] {
			return fmt.Errorf("volume %q used twice", v.Name)
		}
		seenVol[v.Name] = true
		if err := validateVolume(a, v); err != nil {
			return err
		}
	}
	return nil
}

func validateVolume(a App, v Volume) error {
	if errs := validation.IsDNS1123Label(ClaimName(a.Name, v.Name)); len(errs) > 0 {
		return fmt.Errorf("volume %q: %s", v.Name, strings.Join(errs, "; "))
	}
	if !strings.HasPrefix(v.Path, "/") {
		return fmt.Errorf("volume %s: path %q must be absolute", v.Name, v.Path)
	}
	if !sizeRe.MatchString(v.Size) {
		return fmt.Errorf("volume %s: size %q (expected e.g. 5Gi or 500Mi)", v.Name, v.Size)
	}
	return nil
}

// usesHostPorts reports whether the app publishes ports on the node (needs
// the privileged pod security level).
func usesHostPorts(a App) bool {
	for _, c := range a.Components {
		for _, p := range c.Ports {
			if p.HostPort > 0 {
				return true
			}
		}
	}
	return false
}

// Render returns the namespace, volumes, deployments and services of the app
// as one multi-document YAML. The Secret and the Ingress are applied separately.
func Render(a App, o Options) (string, error) {
	if err := Validate(a); err != nil {
		return "", err
	}
	objs := []any{namespace(a)}
	claims := map[string]bool{}
	for _, c := range a.Components {
		for _, v := range c.Volumes {
			if !claims[v.Name] {
				claims[v.Name] = true
				objs = append(objs, claim(a, v, o.StorageClass))
			}
		}
	}
	for _, c := range a.Components {
		objs = append(objs, deployment(a, c, o))
		if len(c.Ports) > 0 {
			objs = append(objs, service(a, c))
		}
	}
	if o.Isolate {
		objs = append(objs, networkPolicy(a))
	}
	docs := make([]string, 0, len(objs))
	for _, obj := range objs {
		b, err := yaml.Marshal(obj)
		if err != nil {
			return "", err
		}
		docs = append(docs, string(b))
	}
	return strings.Join(docs, "---\n"), nil
}

// waysIn are the namespaces that reach the web page of an app: the proxies, and
// what looks whether it answers.
var waysIn = []string{"traefik", "tailscale", "uptime-kuma", "homepage"}

// networkPolicy lets in what belongs to the app and the ways in. Ports on the
// node, such as the DNS of AdGuard, stay open for everybody.
func networkPolicy(a App) *netv1.NetworkPolicy {
	p := &netv1.NetworkPolicy{
		TypeMeta:   metav1.TypeMeta{APIVersion: "networking.k8s.io/v1", Kind: "NetworkPolicy"},
		ObjectMeta: metav1.ObjectMeta{Name: "only-known-ways-in", Namespace: a.Name, Labels: labels(a, "")},
		Spec: netv1.NetworkPolicySpec{PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress}, Ingress: []netv1.NetworkPolicyIngressRule{{
			From: []netv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{}}, {NamespaceSelector: &metav1.LabelSelector{
				MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "kubernetes.io/metadata.name", Operator: metav1.LabelSelectorOpIn, Values: waysIn}}}}},
		}}},
	}
	var open []netv1.NetworkPolicyPort
	for _, c := range a.Components {
		for _, port := range c.Ports {
			if port.HostPort > 0 {
				proto, n := protocol(port), intstr.FromInt32(int32(port.Port))
				open = append(open, netv1.NetworkPolicyPort{Protocol: &proto, Port: &n})
			}
		}
	}
	if open != nil {
		p.Spec.Ingress = append(p.Spec.Ingress, netv1.NetworkPolicyIngressRule{Ports: open})
	}
	return p
}

func labels(a App, component string) map[string]string {
	l := map[string]string{LabelApp: a.Name, "app.kubernetes.io/managed-by": "proxkube"}
	if component != "" {
		l["app.kubernetes.io/name"] = component
	}
	return l
}

func namespace(a App) *corev1.Namespace {
	level := "baseline"
	if usesHostPorts(a) {
		level = "privileged"
	}
	ns := &corev1.Namespace{
		TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Namespace"},
		ObjectMeta: metav1.ObjectMeta{Name: a.Name, Labels: map[string]string{
			LabelApp:                             a.Name,
			"app.kubernetes.io/managed-by":       "proxkube",
			"pod-security.kubernetes.io/enforce": level,
		}},
	}
	if a.Custom {
		b, _ := json.Marshal(a)
		ns.Annotations = map[string]string{AnnotationCustom: string(b)}
	}
	return ns
}

func claim(a App, v Volume, storageClass string) *corev1.PersistentVolumeClaim {
	pvc := &corev1.PersistentVolumeClaim{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "PersistentVolumeClaim"},
		ObjectMeta: metav1.ObjectMeta{Name: ClaimName(a.Name, v.Name), Namespace: a.Name, Labels: labels(a, "")},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
			Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{
				corev1.ResourceStorage: resource.MustParse(v.Size),
			}},
		},
	}
	if storageClass != "" {
		pvc.Spec.StorageClassName = &storageClass
	}
	return pvc
}

func envVars(a App, c Component, o Options) []corev1.EnvVar {
	out := make([]corev1.EnvVar, 0, len(c.Env)+1)
	for _, e := range c.Env {
		if e.Secret != "" {
			out = append(out, corev1.EnvVar{Name: e.Name, ValueFrom: &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{
				LocalObjectReference: corev1.LocalObjectReference{Name: SecretName(a.Name)}, Key: e.Secret,
			}}})
			continue
		}
		out = append(out, corev1.EnvVar{Name: e.Name, Value: e.Value})
	}
	if c.Name == a.Web && o.FQDN != "" {
		if a.DomainEnv != "" {
			out = append(out, corev1.EnvVar{Name: a.DomainEnv, Value: "https://" + o.FQDN})
		}
		for i := range out {
			if out[i].Name == "NEXTCLOUD_TRUSTED_DOMAINS" {
				out[i].Value += " " + o.FQDN
			}
		}
	}
	return out
}

func deployment(a App, c Component, o Options) *appsv1.Deployment {
	one := int32(1)
	ctr := corev1.Container{
		Name: c.Name, Image: c.Image, Command: c.Command, Args: c.Args, Env: envVars(a, c, o),
		Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{
			corev1.ResourceCPU:    resource.MustParse("10m"),
			corev1.ResourceMemory: resource.MustParse(strconv.FormatInt(requestMiB(c), 10) + "Mi"),
		}},
	}
	if c.MemMiB > 0 {
		ctr.Resources.Limits = corev1.ResourceList{corev1.ResourceMemory: resource.MustParse(strconv.FormatInt(c.MemMiB, 10) + "Mi")}
	}
	for _, p := range c.Ports {
		ctr.Ports = append(ctr.Ports, corev1.ContainerPort{
			Name: p.Name, ContainerPort: int32(p.Port), HostPort: int32(p.HostPort), Protocol: protocol(p),
		})
	}
	vols := make([]corev1.Volume, 0, len(c.Volumes))
	for _, v := range c.Volumes {
		ctr.VolumeMounts = append(ctr.VolumeMounts, corev1.VolumeMount{Name: v.Name, MountPath: v.Path})
		vols = append(vols, corev1.Volume{Name: v.Name, VolumeSource: corev1.VolumeSource{
			PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: ClaimName(a.Name, v.Name)},
		}})
	}
	sel := map[string]string{LabelApp: a.Name, "app.kubernetes.io/name": c.Name}
	return &appsv1.Deployment{
		TypeMeta:   metav1.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"},
		ObjectMeta: metav1.ObjectMeta{Name: c.Name, Namespace: a.Name, Labels: labels(a, c.Name)},
		Spec: appsv1.DeploymentSpec{
			Replicas: &one,
			Selector: &metav1.LabelSelector{MatchLabels: sel},
			// volumes are ReadWriteOnce: the old pod must be gone before the new one starts
			Strategy: appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels(a, c.Name)},
				Spec:       corev1.PodSpec{Containers: []corev1.Container{ctr}, Volumes: vols},
			},
		},
	}
}

// requestMiB is the memory request: an eighth of the limit (min 32 MiB), so
// the scheduler reserves something without blocking small clusters.
func requestMiB(c Component) int64 {
	if r := c.MemMiB / 8; r > 32 {
		return r
	}
	return 32
}

func protocol(p Port) corev1.Protocol {
	if strings.EqualFold(p.Protocol, "UDP") {
		return corev1.ProtocolUDP
	}
	return corev1.ProtocolTCP
}

func service(a App, c Component) *corev1.Service {
	svc := &corev1.Service{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "Service"},
		ObjectMeta: metav1.ObjectMeta{Name: c.Name, Namespace: a.Name, Labels: labels(a, c.Name)},
		Spec:       corev1.ServiceSpec{Selector: map[string]string{LabelApp: a.Name, "app.kubernetes.io/name": c.Name}},
	}
	for _, p := range c.Ports {
		name := p.Name
		if name == "" {
			name = fmt.Sprintf("p%d-%s", p.Port, strings.ToLower(string(protocol(p))))
		}
		svc.Spec.Ports = append(svc.Spec.Ports, corev1.ServicePort{
			Name: name, Port: int32(p.Port), TargetPort: intstr.FromInt32(int32(p.Port)), Protocol: protocol(p),
		})
	}
	return svc
}

// WithImages returns the app with other images, by component.
func WithImages(a App, images map[string]string) App {
	a.Components = append([]Component(nil), a.Components...)
	for i := range a.Components {
		if img := images[a.Components[i].Name]; img != "" {
			a.Components[i].Image = img
		}
	}
	return a
}

// Path is every image a component goes through from the major version it has
// now to the one of the catalog. Most have only the last step.
func Path(c Component, major string) []string {
	if len(c.Majors) == 0 || major == "" {
		return []string{c.Image}
	}
	repo := c.Image[:strings.LastIndex(c.Image, ":")+1]
	var out []string
	found := false
	for _, tag := range c.Majors {
		if found {
			out = append(out, repo+tag)
		}
		found = found || strings.HasPrefix(tag, major+"-")
	}
	if !found || len(out) == 0 { // older than we know, or the newest already
		return []string{c.Image}
	}
	return out
}

// Pinned is the image of the major version that runs now.
func Pinned(c Component, major string) string {
	for _, tag := range c.Majors {
		if major != "" && strings.HasPrefix(tag, major+"-") {
			return c.Image[:strings.LastIndex(c.Image, ":")+1] + tag
		}
	}
	return c.Image
}

// Deployments returns the deployment names of the app (for waiting and status).
func Deployments(a App) []string {
	out := make([]string, 0, len(a.Components))
	for _, c := range a.Components {
		out = append(out, c.Name)
	}
	return out
}

// LoginHint is what the log of an installation says about the login. Logs are
// kept and shared, so it never contains a password.
func LoginHint(a App) string {
	if strings.Contains(a.Login, "{") {
		return "proxkube app login " + a.Name + " (Desktop: key symbol of the app)"
	}
	return a.Login
}

var loginPattern = regexp.MustCompile(`^User (\S+), password \{(\w+)\}$`)

// Credentials returns user and password when the login consists of just these.
func Credentials(a App, secrets map[string]string) (user, password string) {
	m := loginPattern.FindStringSubmatch(a.Login)
	if m == nil || secrets[m[2]] == "" {
		return "", ""
	}
	return m[1], secrets[m[2]]
}

// LoginText replaces {KEY} in the login hint with the secret values.
func LoginText(a App, secrets map[string]string) string {
	s := a.Login
	for k, v := range secrets {
		s = strings.ReplaceAll(s, "{"+k+"}", v)
	}
	return s
}
