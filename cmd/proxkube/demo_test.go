package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	coordv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"

	"github.com/MarcelSchindel/proxkube/internal/addon"
	"github.com/MarcelSchindel/proxkube/internal/appbackup"
	"github.com/MarcelSchindel/proxkube/internal/apps"
)

// demo_test.go – a cluster that exists only here: the pages are tested against
// it with the real code that asks Proxmox, Kubernetes and the nodes. The
// pictures on the website come from it too.

// TestMain lets this binary play kubectl, ssh and helm for the demo.
func TestMain(m *testing.M) {
	switch filepath.Base(os.Args[0]) {
	case "kubectl", "ssh", "helm", "trivy", "crontab":
		os.Exit(demoTool(filepath.Base(os.Args[0]), strings.Join(os.Args[1:], " ")))
	}
	if len(os.Args) > 1 && os.Args[1] == "--config" { // a page runs proxkube itself
		os.Exit(demoEngine(strings.Join(os.Args[3:], " ")))
	}
	os.Exit(m.Run())
}

const gi = int64(1) << 30

type demoVM struct {
	id         int
	name, host string
	role       string
	ip         string
	cores      int
	mem        int64
	cpu, used  float64
}

var demoVMs = []demoVM{
	{200, "homelab-cp-1", "pve1", "cp", "192.168.1.51", 2, 4, .14, .46},
	{201, "homelab-cp-2", "pve2", "cp", "192.168.1.52", 2, 4, .11, .41},
	{202, "homelab-cp-3", "pve3", "cp", "192.168.1.53", 2, 4, .12, .43},
	{210, "homelab-worker-1", "pve1", "worker", "192.168.1.61", 4, 16, .31, .62},
	{211, "homelab-worker-2", "pve2", "worker", "192.168.1.62", 4, 16, .22, .55},
	{212, "homelab-worker-3", "pve3", "worker", "192.168.1.63", 4, 16, .18, .48},
	{220, "homelab-lb-1", "pve1", "lb", "192.168.1.41", 1, 1, .02, .31},
	{221, "homelab-lb-2", "pve2", "lb", "192.168.1.42", 1, 1, .02, .30},
}

var demoPVE = []map[string]any{
	{"node": "pve1", "status": "online", "cpu": .22, "maxcpu": 8, "mem": 27 * gi, "maxmem": 32 * gi},
	{"node": "pve2", "status": "online", "cpu": .16, "maxcpu": 8, "mem": 25 * gi, "maxmem": 32 * gi},
	{"node": "pve3", "status": "online", "cpu": .13, "maxcpu": 8, "mem": 22 * gi, "maxmem": 32 * gi},
}

// what runs: namespace, pods, worker of the first one, size of its volume
var demoApps = []struct {
	ns     string
	pods   int
	worker int
	gb     int
}{
	{"jellyfin", 1, 1, 20}, {"immich", 3, 2, 100}, {"paperless-ngx", 2, 3, 20}, {"vaultwarden", 1, 2, 5}, {"home-assistant", 1, 1, 10},
	{"uptime-kuma", 1, 3, 2}, {"homepage", 1, 1, 0}, {"traefik", 2, 1, 0}, {"longhorn-system", 9, 1, 0}, {"monitoring", 7, 2, 30},
	{"cert-manager", 3, 3, 0}, {"metallb-system", 4, 1, 0}, {"gitea", 1, 2, 10}, {"argocd", 5, 3, 0}, {"authentik", 3, 1, 8},
}

var demoHelm = map[string]string{"traefik": "39.0.5", "longhorn": "1.11.1", "monitoring": "82.18.0", "cert-manager": "v1.20.1", "metallb": "0.15.3", "gitea": "12.5.0", "argocd": "9.4.17", "authentik": "2026.2.2"}

// demoDay does not change while a test runs.
func demoDay() time.Time { return time.Now().Truncate(24 * time.Hour) }

func demoCert(days int, names ...string) []byte {
	cert, _ := demoCertKey(days, names...)
	return cert
}

func demoCertKey(days int, names ...string) (certPEM, keyPEM []byte) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: names[0]}, DNSNames: names, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Duration(days)*24*time.Hour + time.Hour)}
	der, _ := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	k, _ := x509.MarshalECPrivateKey(key)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: k})
}

func demoPod(ns, name, node string, lbl map[string]string, age time.Duration) *corev1.Pod {
	return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name, Labels: lbl, CreationTimestamp: metav1.NewTime(time.Now().Add(-age))},
		Spec:   corev1.PodSpec{NodeName: node, Containers: []corev1.Container{{Name: "main", Image: "docker.io/library/" + ns + ":1.0"}}},
		Status: corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{{Name: "main", Ready: true, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}}}}
}

func helmSecret(release, ns, chart, version string) *corev1.Secret {
	rel, _ := json.Marshal(map[string]any{"name": release, "namespace": ns, "version": 1, "info": map[string]any{"status": "deployed"}, "chart": map[string]any{"metadata": map[string]any{"name": chart, "version": version, "appVersion": version}}})
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	_, _ = z.Write(rel)
	_ = z.Close()
	return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "sh.helm.release.v1." + release + ".v1", Labels: map[string]string{"owner": "helm", "status": "deployed", "name": release, "version": "1"}},
		Type: "helm.sh/release.v1", Data: map[string][]byte{"release": []byte(base64.StdEncoding.EncodeToString(b.Bytes()))}}
}

// demoObjects is everything the Kubernetes API of the demo knows, by resource.
func demoObjects() map[string][]runtime.Object {
	o := map[string][]runtime.Object{}
	add := func(res string, x runtime.Object) { o[res] = append(o[res], x) }
	age := metav1.NewTime(time.Now().Add(-40 * 24 * time.Hour))
	now := metav1.NewMicroTime(time.Now())
	ns := func(n string, l map[string]string) {
		all := map[string]string{"pod-security.kubernetes.io/enforce": "baseline", "pod-security.kubernetes.io/audit": "restricted"}
		if privilegedExpected[n] {
			all["pod-security.kubernetes.io/enforce"] = "privileged"
		}
		for k, v := range l {
			all[k] = v
		}
		add("namespaces", &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: n, Labels: all, CreationTimestamp: age}})
	}
	for _, n := range []string{"default", "kube-system", "kube-public", "kube-node-lease"} {
		add("namespaces", &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: n}})
	}
	i := 0
	for _, v := range demoVMs {
		if v.role == "lb" {
			continue
		}
		l := map[string]string{"kubernetes.io/hostname": v.name}
		if v.role == "cp" {
			l["node-role.kubernetes.io/control-plane"] = ""
		}
		res := corev1.ResourceList{"cpu": *resource.NewQuantity(int64(v.cores), resource.DecimalSI), "memory": *resource.NewQuantity(v.mem*gi, resource.BinarySI), "ephemeral-storage": *resource.NewQuantity(50*gi, resource.BinarySI)}
		alloc := res.DeepCopy()
		alloc["ephemeral-storage"] = *resource.NewQuantity(45*gi, resource.BinarySI)
		add("nodes", &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: v.name, Labels: l, CreationTimestamp: age},
			Status: corev1.NodeStatus{Capacity: res, Allocatable: alloc, Addresses: []corev1.NodeAddress{{Type: corev1.NodeInternalIP, Address: v.ip}}, NodeInfo: corev1.NodeSystemInfo{KubeletVersion: "v1.36.1", OSImage: "Ubuntu 24.04.4 LTS", ContainerRuntimeVersion: "containerd://2.2.2"},
				Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}}}})
		add("leases", &coordv1.Lease{ObjectMeta: metav1.ObjectMeta{Namespace: "kube-node-lease", Name: v.name}, Spec: coordv1.LeaseSpec{RenewTime: &now}})
		if v.role == "cp" {
			i++
			add("pods", demoPod("kube-system", "etcd-"+v.name, v.name, map[string]string{"component": "etcd"}, 40*24*time.Hour))
			add("pods", demoPod("kube-system", "kube-apiserver-"+v.name, v.name, map[string]string{"component": "kube-apiserver"}, 40*24*time.Hour))
		}
		add("pods", demoPod("kube-system", "cilium-"+[]string{"7xk2p", "9tzlm", "2vq8r", "k4w9d", "p8c6z", "m3n5t"}[i%6]+v.name[len(v.name)-1:], v.name, map[string]string{"k8s-app": "cilium"}, 40*24*time.Hour))
	}
	add("daemonsets", &appsv1.DaemonSet{ObjectMeta: metav1.ObjectMeta{Namespace: "kube-system", Name: "cilium"}})
	add("pods", demoPod("kube-system", "coredns-5dd5756b68-2vq8r", "homelab-worker-1", map[string]string{"k8s-app": "kube-dns"}, 30*24*time.Hour))
	add("pods", demoPod("kube-system", "coredns-5dd5756b68-9tzlm", "homelab-worker-2", map[string]string{"k8s-app": "kube-dns"}, 30*24*time.Hour))
	catalog := map[string]bool{}
	for _, a := range apps.Catalog() {
		catalog[a.Name] = !a.Addon
	}
	path := netv1.PathTypePrefix
	for _, a := range demoApps {
		l := map[string]string{}
		if catalog[a.ns] {
			l[apps.LabelApp] = a.ns
		}
		ns(a.ns, l)
		one := int32(1)
		add("deployments", &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Namespace: a.ns, Name: a.ns, Labels: l}, Spec: appsv1.DeploymentSpec{Replicas: &one}, Status: appsv1.DeploymentStatus{Replicas: 1, ReadyReplicas: 1, AvailableReplicas: 1, UpdatedReplicas: 1}})
		for p := range a.pods {
			name := a.ns + "-" + []string{"7c9d8f6b54-x2k9p", "server-0", "worker-5f7d9-qz8rt", "db-0", "redis-0", "web-66d4c-l2m7n", "agent-h5xkq", "agent-w9p3v", "agent-c8d2j"}[p]
			add("pods", demoPod(a.ns, name, fmt.Sprintf("homelab-worker-%d", (a.worker+p-1)%3+1), map[string]string{"app": a.ns, apps.LabelApp: a.ns, "app.kubernetes.io/name": a.ns}, 12*24*time.Hour))
		}
		if a.gb > 0 {
			sc := "longhorn"
			q := corev1.ResourceList{"storage": *resource.NewQuantity(int64(a.gb)*gi, resource.BinarySI)}
			add("persistentvolumeclaims", &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Namespace: a.ns, Name: a.ns + "-data", CreationTimestamp: age}, Spec: corev1.PersistentVolumeClaimSpec{StorageClassName: &sc, AccessModes: []corev1.PersistentVolumeAccessMode{"ReadWriteOnce"}, Resources: corev1.VolumeResourceRequirements{Requests: q}}, Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound, Capacity: q}})
		}
		if a.ns == "metallb-system" || a.ns == "cert-manager" || a.ns == "traefik" {
			continue
		}
		prefix := strings.TrimSuffix(a.ns, "-system")
		if d := addon.ByName(prefix); d != nil && d.DomainPrefix != "" {
			prefix = d.DomainPrefix
		}
		host := prefix + ".example.net"
		days := 71
		if a.ns == "gitea" {
			days = 12
		}
		class := "traefik"
		add("ingresses", &netv1.Ingress{ObjectMeta: metav1.ObjectMeta{Namespace: a.ns, Name: a.ns, CreationTimestamp: age, Annotations: map[string]string{"cert-manager.io/cluster-issuer": "letsencrypt"}},
			Spec: netv1.IngressSpec{IngressClassName: &class, TLS: []netv1.IngressTLS{{Hosts: []string{host}, SecretName: a.ns + "-tls"}},
				Rules: []netv1.IngressRule{{Host: host, IngressRuleValue: netv1.IngressRuleValue{HTTP: &netv1.HTTPIngressRuleValue{Paths: []netv1.HTTPIngressPath{{Path: "/", PathType: &path}}}}}}}})
		add("secrets", &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: a.ns, Name: a.ns + "-tls"}, Type: corev1.SecretTypeTLS, Data: map[string][]byte{"tls.crt": demoCert(days, host)}})
	}
	for name, v := range demoHelm {
		d := addon.ByName(name)
		chart := d.HelmChart[strings.LastIndex(d.HelmChart, "/")+1:]
		add("secrets", helmSecret(d.HelmRelease, d.HelmNamespace, chart, v))
	}
	demoAppBackup(add)
	pods := o["pods"]
	bad := demoPod("immich", "immich-machine-learning-6b8f-t4x9z", "homelab-worker-2", map[string]string{"app.kubernetes.io/name": "immich-machine-learning"}, 26*time.Minute)
	bad.Status.Phase, bad.Status.ContainerStatuses[0].Ready = corev1.PodPending, false
	bad.Status.ContainerStatuses[0].RestartCount = 4
	bad.Status.ContainerStatuses[0].State = corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff", Message: "Back-off pulling image: too many requests, the limit of the registry was reached"}}
	o["pods"] = append(pods, bad)
	for i, e := range []struct{ ns, name, typ, reason, msg string }{
		{"immich", "immich-machine-learning-6b8f-t4x9z", "Warning", "BackOff", "Back-off pulling image: too many requests, the limit of the registry was reached"},
		{"jellyfin", "jellyfin-7c9d8f6b54-x2k9p", "Normal", "Started", "Container started"},
		{"jellyfin", "jellyfin-7c9d8f6b54-x2k9p", "Normal", "Pulled", "Successfully pulled image in 8.2s"},
		{"longhorn-system", "pvc-4f1c", "Normal", "Rebuilt", "Replica on homelab-worker-3 has been rebuilt"},
		{"kube-system", "homelab-worker-3", "Normal", "NodeReady", "Node homelab-worker-3 status is now: NodeReady"},
	} {
		add("events", &corev1.Event{ObjectMeta: metav1.ObjectMeta{Namespace: e.ns, Name: fmt.Sprintf("e%d", i)}, InvolvedObject: corev1.ObjectReference{Namespace: e.ns, Name: e.name}, Type: e.typ, Reason: e.reason, Message: e.msg, LastTimestamp: metav1.NewTime(time.Now().Add(-time.Duration(i*7+2) * time.Minute))})
	}
	return o
}

var demoBackupApps = []string{"gitea", "home-assistant", "immich", "jellyfin", "paperless-ngx", "vaultwarden"}

func demoAppBackup(add func(string, runtime.Object)) {
	no := false
	night := demoDay().Add(2*time.Hour + 30*time.Minute)
	last := appbackup.Result{Started: night, Ended: night.Add(20 * time.Minute), Apps: map[string]appbackup.AppResult{}}
	for i, a := range demoBackupApps {
		last.Apps[a] = appbackup.AppResult{OK: true, LastGood: night.Add(time.Duration(i) * 3 * time.Minute), Stopped: 9 + i*3, Bytes: int64(i*i+1) * 700 << 20}
	}
	set, _ := json.Marshal(appbackup.Settings{Apps: demoBackupApps, Target: appbackup.Target{Kind: appbackup.NFS, Server: "192.168.1.5", Path: "/volume1/backup"}})
	res, _ := json.Marshal(last)
	m := func(n string) metav1.ObjectMeta { return metav1.ObjectMeta{Namespace: appbackup.Namespace, Name: n} }
	add("cronjobs", &batchv1.CronJob{ObjectMeta: m("app-backup"), Spec: batchv1.CronJobSpec{Schedule: "30 2 * * *", Suspend: &no}})
	add("secrets", &corev1.Secret{ObjectMeta: m("target"), Data: map[string][]byte{"settings": set}})
	add("configmaps", &corev1.ConfigMap{ObjectMeta: m("last-run"), Data: map[string]string{"result": string(res)}})
}

// demoAppBackups is what the program in the cluster would answer.
func demoAppBackups(_ context.Context, _ kubernetes.Interface, app ...string) ([]appbackup.Backup, error) {
	var out []appbackup.Backup
	for day := range 4 {
		for i, a := range demoBackupApps {
			if len(app) > 0 && app[0] != a {
				continue
			}
			t := demoDay().Add(-time.Duration(day)*24*time.Hour + 150*time.Minute + time.Duration(i)*3*time.Minute)
			out = append(out, appbackup.Backup{App: a, Run: t.UTC().Format("20060102-150405"), Time: t, Bytes: int64(i*i+1) * 700 << 20})
		}
	}
	return out, nil
}

func argoApps() []map[string]any {
	var out []map[string]any
	for _, a := range [][3]string{{"proxkube-gitea", "Synced", "Healthy"}, {"proxkube-longhorn", "Synced", "Healthy"}, {"proxkube-monitoring", "OutOfSync", "Healthy"}, {"proxkube-traefik", "Synced", "Healthy"}, {"proxkube-authentik", "Synced", "Progressing"}} {
		policy := map[string]any{"automated": map[string]any{}}
		if a[0] == "proxkube-monitoring" {
			policy = map[string]any{}
		}
		out = append(out, map[string]any{"apiVersion": "argoproj.io/v1alpha1", "kind": "Application", "metadata": map[string]any{"name": a[0], "namespace": "argocd"},
			"spec":   map[string]any{"syncPolicy": policy},
			"status": map[string]any{"sync": map[string]any{"status": a[1]}, "health": map[string]any{"status": a[2]}, "history": []any{map[string]any{"id": 3, "revision": "4f1c9e2", "deployedAt": "2026-05-11T18:20:00Z"}, map[string]any{"id": 4, "revision": "a81d0b7", "deployedAt": "2026-05-14T08:05:00Z"}}}})
	}
	return out
}

func demoKube(w http.ResponseWriter, r *http.Request, objs map[string][]runtime.Object) {
	w.Header().Set("Content-Type", "application/json")
	out := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	p := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	switch {
	case r.URL.Path == "/healthz" || r.URL.Path == "/readyz" || r.URL.Path == "/livez":
		_, _ = io.WriteString(w, "ok")
		return
	case r.URL.Path == "/version":
		out(map[string]string{"major": "1", "minor": "36", "gitVersion": "v1.36.1"})
		return
	case strings.HasPrefix(r.URL.Path, "/apis/argoproj.io/"):
		if len(p) == 7 {
			for _, a := range argoApps() {
				if a["metadata"].(map[string]any)["name"] == p[6] {
					out(a)
					return
				}
			}
		}
		out(map[string]any{"apiVersion": "argoproj.io/v1alpha1", "kind": "ApplicationList", "metadata": map[string]any{}, "items": argoApps()})
		return
	}
	if p[0] == "api" {
		p = p[2:]
	} else if len(p) > 3 {
		p = p[3:]
	}
	ns, name := "", ""
	if p[0] == "namespaces" && len(p) > 2 {
		ns, p = p[1], p[2:]
	}
	if len(p) > 1 {
		name = p[1]
	}
	lsel, _ := labels.Parse(r.URL.Query().Get("labelSelector"))
	fsel, _ := fields.ParseSelector(r.URL.Query().Get("fieldSelector"))
	items := []runtime.Object{}
	for _, x := range objs[p[0]] {
		m := x.(metav1.Object)
		f := fields.Set{"metadata.name": m.GetName(), "metadata.namespace": m.GetNamespace()}
		switch t := x.(type) {
		case *corev1.Pod:
			f["spec.nodeName"], f["status.phase"] = t.Spec.NodeName, string(t.Status.Phase)
		case *corev1.Secret:
			f["type"] = string(t.Type)
		}
		if ns != "" && m.GetNamespace() != ns || !lsel.Matches(labels.Set(m.GetLabels())) || !fsel.Matches(f) {
			continue
		}
		if name != "" && m.GetName() == name {
			out(x)
			return
		}
		items = append(items, x)
	}
	if name != "" || objs[p[0]] == nil && strings.Contains(r.URL.Path, ".") && p[0] != "nodes" {
		w.WriteHeader(http.StatusNotFound)
		out(metav1.Status{TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"}, Status: "Failure", Code: 404, Reason: metav1.StatusReasonNotFound, Message: p[0] + " " + name + " not found"})
		return
	}
	out(map[string]any{"metadata": map[string]any{"resourceVersion": "1"}, "items": items})
}

func demoProxmox(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	out := func(v any) { _ = json.NewEncoder(w).Encode(map[string]any{"data": v}) }
	p := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/api2/json"), "/"), "/")
	vm := func(id string) *demoVM {
		for i := range demoVMs {
			if fmt.Sprint(demoVMs[i].id) == id {
				return &demoVMs[i]
			}
		}
		return nil
	}
	switch {
	case p[0] == "version":
		out(map[string]any{"version": "9.1.4"})
	case p[0] == "cluster":
		var l []map[string]any
		for _, v := range demoVMs {
			l = append(l, map[string]any{"vmid": v.id, "name": v.name, "node": v.host, "status": "running", "type": "qemu"})
		}
		out(l)
	case len(p) == 1:
		out(demoPVE)
	case p[2] == "storage":
		out([]map[string]any{{"storage": "local-lvm", "type": "lvmthin", "content": "images,rootdir", "enabled": 1, "active": 1, "total": 900 * gi, "used": 310 * gi, "avail": 590 * gi}})
	case p[2] == "qemu" && len(p) == 3:
		l := []map[string]any{{"vmid": 9000, "name": "ubuntu-2404-template", "status": "stopped", "template": 1}}
		for _, v := range demoVMs {
			if v.host == p[1] {
				l = append(l, map[string]any{"vmid": v.id, "name": v.name, "status": "running"})
			}
		}
		out(l)
	case vm(p[3]) == nil:
		w.WriteHeader(http.StatusNotFound)
	case p[4] == "status":
		v := vm(p[3])
		out(map[string]any{"name": v.name, "status": "running", "cpu": v.cpu, "cpus": v.cores, "mem": int64(float64(v.mem*gi) * v.used), "maxmem": v.mem * gi, "maxdisk": 50 * gi, "disk": 0})
	case p[4] == "config":
		v := vm(p[3])
		out(map[string]any{"cores": v.cores, "memory": fmt.Sprint(v.mem * 1024), "name": v.name})
	case p[4] == "agent":
		out(map[string]any{"result": []map[string]any{{"name": "sda1", "mountpoint": "/", "type": "ext4", "total-bytes": 50 * gi, "used-bytes": int64(float64(50*gi) * vm(p[3]).used)}}})
	case p[4] == "snapshot":
		t := demoDay().Add(-3 * 24 * time.Hour).Unix()
		out([]map[string]any{{"name": "pre-upgrade-0511", "description": "before the upgrade", "snaptime": t}, {"name": "pkauto-0514", "snaptime": t + 2*86400}, {"name": "current", "description": "You are here!"}})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// demoTool answers like kubectl, ssh, helm and trivy would.
func demoTool(tool, args string) int {
	has := func(s string) bool { return strings.Contains(args, s) }
	js := func(v any) { b, _ := json.Marshal(v); fmt.Println(string(b)) }
	switch {
	case tool == "helm" && has("list"):
		var l []map[string]string
		for name, v := range demoHelm {
			d := addon.ByName(name)
			l = append(l, map[string]string{"name": d.HelmRelease, "namespace": d.HelmNamespace, "chart": d.HelmChart[strings.LastIndex(d.HelmChart, "/")+1:] + "-" + v, "status": "deployed"})
		}
		js(l)
	case tool == "helm" && (has("search") || has("show")):
		for name, v := range demoHelm {
			if d := addon.ByName(name); has(d.HelmChart) {
				if name == "longhorn" {
					v = "1.11.2"
				}
				js([]map[string]string{{"name": d.HelmChart, "version": v, "app_version": v}})
			}
		}
	case tool == "helm":
	case tool == "crontab":
		return demoCrontab(args)
	case tool == "trivy":
		js(map[string]any{"Results": []any{map[string]any{"Vulnerabilities": []any{map[string]string{"VulnerabilityID": "CVE-2026-1234", "PkgName": "libssl3", "InstalledVersion": "3.0.1", "FixedVersion": "3.0.2", "Severity": "HIGH", "Title": "Out of bounds read"}}}}})
	case tool == "kubectl":
		return demoKubectl(has)
	case has("@@status"):
		fmt.Println("@@status")
		st := []map[string]any{{"id": "cluster", "type": "cluster", "name": "homelab", "nodes": 3, "quorate": 1}}
		for i, n := range demoPVE {
			st = append(st, map[string]any{"id": "node/" + n["node"].(string), "name": n["node"], "type": "node", "ip": fmt.Sprintf("192.168.1.1%d", i+1), "online": 1, "local": map[bool]int{true: 1}[i == 0]})
		}
		js(st)
		fmt.Println("@@nodes")
		js(demoPVE)
		fmt.Println("@@quorum\nExpected votes:   3\nTotal votes:      3\nQuorum:           2\nFlags:            Quorate")
		fmt.Println("@@storage")
		js([]map[string]any{{"storage": "local-lvm", "type": "lvmthin", "content": "images", "shared": 0}})
		fmt.Println("@@guests")
		var g []map[string]any
		for _, v := range demoVMs {
			g = append(g, map[string]any{"vmid": v.id, "name": v.name, "node": v.host, "type": "qemu", "status": "running", "maxmem": v.mem * gi})
		}
		js(g)
	case has("findmnt"):
		if has("192.168.1.12") {
			fmt.Println("mounted /mnt/backup ext4 1610612736000 1999844147200 usb")
		}
	case has("ls -1"):
		for i, d := range []int{6, 30, 54, 78} {
			t := demoDay().Add(-time.Duration(d) * time.Hour)
			fmt.Printf("-rw------- 1 root root %d %d etcd-snap-%s.db\n", 24_300_000-i*310_000, t.Unix(), t.UTC().Format("20060102-150405"))
		}
	case has("check-expiration"):
		fmt.Println("apiserver    Apr 30, 2027 10:12 UTC   289d")
	case has("proxkube-backup-etcd") || has("etcd-backup") || has("cron.d") && !has("vm"):
		fmt.Println("0 3 * * * root /usr/local/bin/proxkube-backup-etcd.sh /var/lib/etcd-backups 7")
	case has("cron.d"):
		fmt.Println("__absent__")
	case has("openssl"):
		fmt.Println("notAfter=Apr 30 10:12:00 2027 GMT")
	case has("pveum user token add"):
		js(map[string]string{"full-tokenid": "root@pam!proxkube-homelab2", "value": "demo-secret"})
	case has("echo node="):
		fmt.Print("node=pve1\nmemtotal=33554432\nmemavail=22020096\ncores=8\nbridge=192.168.1.11/24\ngateway=192.168.1.1\nstorage=local-lvm,lvmthin,620000000\nvm=100,nas,running,4096\nproxmox=yes\n")
	}
	return 0
}

// demoCrontab keeps the table in the home of the demo.
func demoCrontab(args string) int {
	file := filepath.Join(os.Getenv("HOME"), "crontab")
	if args == "-l" {
		b, err := os.ReadFile(file)
		if err != nil {
			fmt.Fprintln(os.Stderr, "no crontab for you")
			return 1
		}
		fmt.Print(string(b))
		return 0
	}
	b, _ := io.ReadAll(os.Stdin)
	if os.WriteFile(file, b, 0o600) != nil {
		return 1
	}
	return 0
}

func demoKubectl(has func(string) bool) int {
	switch {
	case has("crd volumes.longhorn.io"):
		fmt.Println("customresourcedefinition.apiextensions.k8s.io/volumes.longhorn.io")
	case has("volumes.longhorn.io"):
		for i, a := range demoApps {
			if a.gb > 0 {
				r := "healthy"
				if a.ns == "paperless-ngx" {
					r = "degraded"
				}
				fmt.Printf("pvc-%d attached %s %s %s-data\n", i, r, a.ns, a.ns)
			}
		}
	case has("get ingress"):
		for _, a := range demoApps {
			if has("get ingress " + a.ns + " ") {
				fmt.Print(a.ns + ".example.net")
			}
		}
	case has("vault"):
		return 1
	case has("logs"):
		for i, l := range []string{"[INF] Jellyfin version: 10.11.4", "[INF] Loaded plugin: TMDb 10.11.4.0", "[INF] Kestrel is listening on 0.0.0.0", "[INF] Startup complete 0:00:08.41", "[WRN] Slow HTTP response: /web/index.html took 612 ms", "[INF] Library scan finished after 1 minute(s) and 12 seconds", "[INF] User marie has started playing \"Big Buck Bunny\""} {
			fmt.Printf("20:1%d:%02d %s\n", i/3, i*9%60, l)
		}
	case has("backups.velero.io"), has("backuptargets"):
		return 1
	case has("describe"):
		fmt.Print("Name:         immich-machine-learning-6b8f-t4x9z\nNamespace:    immich\nNode:         homelab-worker-2/192.168.1.62\nStatus:       Pending\nEvents:\n  Warning  BackOff  2m  kubelet  Back-off pulling image: too many requests\n")
	}
	return 0
}

type demoTransport struct{ next http.RoundTripper }

// RoundTrip keeps the tests away from the internet.
func (d demoTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	h := r.URL.Hostname()
	if h == "127.0.0.1" || h == "localhost" {
		return d.next.RoundTrip(r)
	}
	body, code := "", http.StatusOK
	switch {
	case strings.Contains(r.URL.Path, "stable-1.36"):
		body = "v1.36.3"
	case strings.Contains(r.URL.Path, "stable"):
		body = "v1.37.1"
	case h != "example.net" && !strings.HasSuffix(h, ".example.net"):
		code = http.StatusNotFound
	}
	return &http.Response{StatusCode: code, Status: http.StatusText(code), Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r, ProtoMajor: 1, ProtoMinor: 1}, nil
}

// demoCluster starts the demo and returns its config.
func demoCluster(t testing.TB) (runtimeConfig, string) {
	t.Helper()
	dir := t.TempDir()
	if os.Getenv("TERMINAL_DEMO") != "" {
		dir = "/home/you"
	}
	objs := demoObjects()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api2/") {
			demoProxmox(w, r)
			return
		}
		demoKube(w, r, objs)
	}))
	cert, key := demoCertKey(289, "homelab-cp-1")
	pair, err := tls.X509KeyPair(cert, key)
	if err != nil {
		t.Fatal(err)
	}
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{pair}}
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	old := http.DefaultTransport
	http.DefaultTransport = demoTransport{old}
	t.Cleanup(func() { http.DefaultTransport = old })

	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"kubectl", "ssh", "helm", "trivy", "crontab"} {
		if err := os.Symlink(self, filepath.Join(bin, n)); err != nil && !os.IsExist(err) {
			t.Skip("no symlinks here:", err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", dir)
	inCluster := listAppBackups
	listAppBackups = demoAppBackups
	t.Cleanup(func() { listAppBackups = inCluster })
	t.Chdir(dir) // some pages write files where you are
	kube := filepath.Join(dir, "kubeconfig")
	write := func(p, s string) {
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(kube, "apiVersion: v1\nkind: Config\nclusters: [{name: homelab, cluster: {server: \""+srv.URL+"\", insecure-skip-tls-verify: true}}]\nusers: [{name: u, user: {token: demo}}]\ncontexts: [{name: homelab, context: {cluster: homelab, user: u}}]\ncurrent-context: homelab\n")
	cfgPath := filepath.Join(dir, ".config", "proxkube", "proxkube.env")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
		t.Fatal(err)
	}
	write(cfgPath, strings.Join([]string{"CLUSTER_NAME=homelab", "KUBECONFIG_LOCAL=" + kube, "PROXMOX_HOST=192.168.1.11", "PROXMOX_API_URL=" + srv.URL, "PROXMOX_API_INSECURE_TLS=true", "PROXMOX_API_TOKEN_ID=root@pam!demo", "PROXMOX_API_TOKEN_SECRET=demo",
		"PROXMOX_NODE=pve1", "PROXMOX_NODES=pve1,pve2,pve3", "CP_COUNT=3", "CP_PVE_NODES=pve1,pve2,pve3", "CP_VMID_START=200", "CP_IP_START=192.168.1.51", "CP_MEMORY=4096", "WORKER_COUNT=3", "WORKER_PVE_NODES=pve1,pve2,pve3", "WORKER_VMID_START=210", "WORKER_IP_START=192.168.1.61", "WORKER_MEMORY=16384",
		"LB_ENABLED=true", "LB_COUNT=2", "LB_IP=192.168.1.41", "LB2_IP=192.168.1.42", "LB_VIP=192.168.1.40", "LB_PVE_NODES=pve1,pve2", "CNI_PLUGIN=cilium", "ADDON_LONGHORN=true", "CLOUDFLARE_DOMAIN=example.net", "LOG_DIR=" + dir, ""}, "\n"))
	cfg, err := loadRuntimeConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	return cfg, cfgPath
}

// demoEngine prints what proxkube would, with its events.
func demoEngine(args string) int {
	if args == "sleep" {
		time.Sleep(time.Minute)
	}
	for _, l := range demoOutput(args) {
		fmt.Println(l)
	}
	if (strings.HasPrefix(args, "etcd-snap verify") || args == "maintenance") && os.Getenv("DEMO_FAIL") != "" {
		fmt.Fprintln(os.Stderr, "proxkube: snapshot status: the file is damaged")
		return 1
	}
	return 0
}

func demoOutput(args string) []string {
	var out []string
	say := func(f string, a ...any) { out = append(out, strings.Split(fmt.Sprintf(f, a...), "\n")...) }
	ev := func(v any) { b, _ := json.Marshal(v); out = append(out, "@@EV "+string(b)) }
	type m = map[string]any
	f := strings.Fields(args + " - - -")
	switch {
	case strings.HasPrefix(args, "install"):
		ev(m{"t": "hosts", "nodes": []string{"pve1", "pve2", "pve3"}})
		steps := []string{"preflight_vmid", "create_vms", "wait_ssh", "setup_lb", "install_k8s", "init_cp", "install_cni", "join_cps", "join_workers", "wait_nodes", "kubeconfig"}
		for i, id := range steps {
			name := map[string]string{"preflight_vmid": "Check the VM numbers", "create_vms": "Create the VMs", "wait_ssh": "Wait for the VMs", "setup_lb": "Set up the load balancers", "install_k8s": "Install Kubernetes", "init_cp": "Start the first control plane", "install_cni": "Set up the network", "join_cps": "Add the control planes", "join_workers": "Add the workers", "wait_nodes": "Wait for the nodes", "kubeconfig": "Fetch the access"}[id]
			ev(m{"t": "step", "id": id, "name": name, "idx": i + 1, "total": len(steps), "state": "start"})
			say("[%d/%d] %s ...", i+1, len(steps), name)
			state := map[string]string{"create_vms": "cloning", "wait_ssh": "reachable", "install_k8s": "prepared"}[id]
			for _, v := range demoVMs {
				if state != "" {
					ev(m{"t": "vm", "name": v.name, "node": v.host, "ip": v.ip, "state": state})
					say("  %s on %s: %s", v.name, v.host, state)
				}
			}
			say("  ✓ %s (%ds)", name, 8+i*7)
		}
	case args == "maintenance" || args == "maintenance --updates":
		for _, l := range []string{"→ Snapshot of all VMs", "✓ 8 of 8 VMs", "→ Back up the cluster", "✓ etcd-snap-20260514-0300.db, 24.3 MB, on 3 control planes", "→ Test the backup", "✓ it can be restored", "✓ Maintenance finished"} {
			say("%s", l)
		}
	case strings.HasPrefix(args, "app-backup run"):
		for i, a := range demoBackupApps {
			if f[2] == "-" || f[2] == a {
				say("→ %s: copying while it runs\n→ %s: stopped for a moment, copying the rest\n✓ %s, it was away for %d seconds", a, a, a, 9+i*3)
			}
		}
	case strings.HasPrefix(args, "app-backup restore"):
		say("→ Saving the present state of %s first\n→ %s: stopped\n→ %s: bringing back the state of %s\n✓ %s is back", f[2], f[2], f[2], f[3], f[2])
	case strings.HasPrefix(args, "app-backup setup"):
		say("→ Setting it up in the cluster\n→ Trying to write there\n✓ On: every day at 02:30")
	case strings.HasPrefix(args, "maintenance on"):
		say("✓ every Sunday at 03:00\n  This computer must be on at that time.")
	case strings.HasPrefix(args, "ha test"):
		l := [][2]string{{"lb", "homelab-lb-1"}, {"cp", "homelab-cp-2"}, {"worker", "homelab-worker-1"}, {"host", "pve1"}, {"host", "pve2"}, {"host", "pve3"}}
		for i, x := range l {
			ev(m{"t": "hatest", "id": x[0], "name": x[1], "idx": i + 1, "total": len(l), "state": "wait", "vms": []string{x[1]}})
		}
		for i, x := range l {
			for _, state := range []string{"start", "app", "recover", "apps", "ok"} {
				if state == "app" && x[0] == "lb" {
					continue
				}
				e := m{"t": "hatest", "id": x[0], "name": x[1], "idx": i + 1, "total": len(l), "state": state}
				if state == "ok" {
					e["outage"] = 2 + i
					if x[0] == "worker" || x[0] == "host" {
						e["moved"] = 41 + 3*i
					}
				}
				ev(e)
			}
		}
	case strings.HasPrefix(args, "scale remove"):
		say("→ Copying the data of %s to other nodes…\n→ Moving the apps…\n  ✓ %s is empty\n✓ %s left the cluster\n✓ VM 212 deleted", f[2], f[2], f[2])
	case strings.HasPrefix(args, "scale add"):
		say("→ Cloning homelab-worker-4 on pve1…\n→ Waiting for the VM…\n→ Joining the cluster…\n✓ homelab-worker-4 is ready")
	case strings.HasPrefix(args, "app install"), strings.HasPrefix(args, "addon install"):
		say("→ Installing %s…\n  ✓ memory: enough is free\n  ✓ volume created on longhorn\n→ Waiting until it runs…\n✓ %s is ready\n  https://%s.example.net", f[2], f[2], f[2])
	case strings.HasPrefix(args, "addon upgrade"):
		say("→ Loading the newest chart of %s…\n→ helm upgrade…\n✓ %s is up to date", f[2], f[2])
	case strings.HasPrefix(args, "etcd-snap create"):
		say("→ Saving on 192.168.1.51, 192.168.1.52, 192.168.1.53\n  ✓ 192.168.1.51\n  ✓ 192.168.1.52\n  ✓ 192.168.1.53\n✓ Snapshot saved (3 of 3 control planes)")
	case strings.HasPrefix(args, "etcd-snap verify"):
		say("→ Checking on 192.168.1.51…\n→ etcdutl snapshot status…\n→ Restoring into a folder that is deleted again…\n✓ The backup can be restored")
	case strings.HasPrefix(args, "vm-snap create"):
		for _, v := range demoVMs {
			say("  ✓ %s", v.name)
		}
		say("✓ Snapshot of all 8 VMs")
	default:
		say("→ Working…\n✓ Finished")
	}
	return out
}
