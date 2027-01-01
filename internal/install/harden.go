package install

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

// harden.go – SECURITY_PROFILE=hardened: what the defaults of kubeadm leave
// open. It is decided when a cluster is made, every control plane needs the same
// files before it starts.
//
//   - Secrets are encrypted in etcd, and so in every cluster backup
//   - the API server writes down who changed what
//   - namespaces without a label get the Pod Security level baseline
//   - only TLS 1.2 and newer with good ciphers, no profiling
//   - pods get the seccomp profile of the runtime, a limited number of processes,
//     and the kubelet insists on the kernel settings it expects
//   - nodes: SSH only with a key and not as root, security updates by themselves

const (
	hardenDir  = "/etc/kubernetes/proxkube"
	auditDir   = "/var/log/kubernetes/audit"
	tlsCiphers = "TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256,TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256"
)

// EncryptionKey is the name of the key in the configuration. A cluster backup
// cannot be used on new control planes without it.
const EncryptionKey = "SECRETS_ENCRYPTION_KEY"

// Hardened reports whether the cluster is set up with the strict profile.
func Hardened(cfg core.Config) bool {
	return strings.EqualFold(strings.TrimSpace(cfg.EnvString("SECURITY_PROFILE")), "hardened")
}

// NewEncryptionKey makes a key for the Secrets in etcd.
func NewEncryptionKey() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // never fails
	return base64.StdEncoding.EncodeToString(b)
}

// systemNamespaces run what needs the node itself: network, storage, sensors.
var systemNamespaces = []string{"kube-system", "kube-node-lease", "cilium-secrets", "kube-flannel", "tigera-operator", "calico-system", "calico-apiserver", "longhorn-system", "local-path-storage",
	"metallb-system", "falco", "tailscale", "velero", "monitoring", "loki", "external-dns", "hubble-ui"}

// HardenFiles are the files every control plane needs, by path.
func HardenFiles(cfg core.Config) (map[string]string, error) {
	key := strings.TrimSpace(cfg.EnvString(EncryptionKey))
	if b, err := base64.StdEncoding.DecodeString(key); err != nil || len(b) != 32 {
		return nil, fmt.Errorf("%s must be 32 random bytes in base64", EncryptionKey)
	}
	return map[string]string{
		hardenDir + "/encryption.yaml": fmt.Sprintf(`apiVersion: apiserver.config.k8s.io/v1
kind: EncryptionConfiguration
resources:
- resources: [secrets]
  providers:
  - secretbox:
      keys:
      - name: proxkube-1
        secret: %s
  - identity: {} # reads what was written before
`, key),
		hardenDir + "/audit.yaml": auditPolicy,
		hardenDir + "/admission.yaml": `apiVersion: apiserver.config.k8s.io/v1
kind: AdmissionConfiguration
plugins:
- name: PodSecurity
  configuration:
    apiVersion: pod-security.admission.config.k8s.io/v1
    kind: PodSecurityConfiguration
    defaults: # for namespaces without a label
      enforce: baseline
      enforce-version: latest
      audit: restricted
      audit-version: latest
      warn: restricted
      warn-version: latest
    exemptions:
      namespaces: [` + strings.Join(systemNamespaces, ", ") + `]
`,
	}, nil
}

// Secrets are only named, never written down with their content.
const auditPolicy = `apiVersion: audit.k8s.io/v1
kind: Policy
omitStages: [RequestReceived]
rules:
- level: None # what the cluster does all the time
  users: ["system:kube-controller-manager", "system:kube-scheduler", "system:kube-proxy", "system:apiserver"]
  verbs: [get, list, watch]
- level: None
  userGroups: ["system:nodes"]
  verbs: [get, list, watch]
- level: None
  nonResourceURLs: ["/healthz*", "/livez*", "/readyz*", "/version", "/openapi*"]
- level: None
  resources:
  - {group: "", resources: [events]}
  - {group: events.k8s.io, resources: [events]}
  - {group: coordination.k8s.io, resources: [leases]}
- level: Metadata
  resources:
  - {group: "", resources: [secrets, configmaps, "serviceaccounts/token"]}
  - {group: authentication.k8s.io, resources: [tokenreviews]}
- level: Request # who opened a shell in a pod, or changed rights
  resources:
  - {group: "", resources: ["pods/exec", "pods/attach", "pods/portforward", "pods/ephemeralcontainers"]}
  - {group: rbac.authorization.k8s.io}
- level: None # looking is not worth the space
  verbs: [get, list, watch]
- level: Metadata
`

// kubeadmParts returns what belongs under apiServer, and after the networking
// of the ClusterConfiguration, and into the KubeletConfiguration.
func kubeadmParts(cfg core.Config, sans []string) (apiServer, components, kubelet string) {
	var b strings.Builder
	if len(sans) > 0 {
		b.WriteString("  certSANs:\n")
		for _, s := range sans {
			b.WriteString("  - " + s + "\n")
		}
	}
	if !Hardened(cfg) {
		if b.Len() == 0 {
			return "", "", ""
		}
		return "apiServer:\n" + b.String(), "", ""
	}
	args := func(list ...[2]string) string {
		out := "  extraArgs:\n"
		for _, a := range list {
			out += fmt.Sprintf("  - {name: %s, value: %q}\n", a[0], a[1])
		}
		return out
	}
	b.WriteString(args(
		[2]string{"encryption-provider-config", hardenDir + "/encryption.yaml"}, [2]string{"admission-control-config-file", hardenDir + "/admission.yaml"},
		[2]string{"audit-policy-file", hardenDir + "/audit.yaml"}, [2]string{"audit-log-path", auditDir + "/audit.log"},
		[2]string{"audit-log-maxage", "30"}, [2]string{"audit-log-maxbackup", "10"}, [2]string{"audit-log-maxsize", "100"},
		[2]string{"profiling", "false"}, [2]string{"tls-min-version", "VersionTLS12"}, [2]string{"tls-cipher-suites", tlsCiphers}))
	b.WriteString("  extraVolumes:\n" +
		"  - {name: proxkube, hostPath: " + hardenDir + ", mountPath: " + hardenDir + ", readOnly: true, pathType: Directory}\n" +
		"  - {name: audit, hostPath: " + auditDir + ", mountPath: " + auditDir + ", readOnly: false, pathType: DirectoryOrCreate}\n")
	strict := args([2]string{"profiling", "false"}, [2]string{"tls-min-version", "VersionTLS12"}, [2]string{"tls-cipher-suites", tlsCiphers})
	return "apiServer:\n" + b.String(), "controllerManager:\n" + strict + "scheduler:\n" + strict, `seccompDefault: true
protectKernelDefaults: true
podPidsLimit: 4096
streamingConnectionIdleTimeout: 5m0s
tlsMinVersion: VersionTLS12
tlsCipherSuites: [` + tlsCiphers + `]
`
}

// kubeadmConfig is the whole configuration for kubeadm init.
func kubeadmConfig(cfg core.Config, version, api string, sans []string) string {
	server, components, kubelet := kubeadmParts(cfg, sans)
	return fmt.Sprintf(`apiVersion: kubeadm.k8s.io/v1beta4
kind: ClusterConfiguration
kubernetesVersion: v%s
clusterName: %s
controlPlaneEndpoint: %s:6443
%snetworking:
  podSubnet: %s
  serviceSubnet: %s
  dnsDomain: %s
%s---
apiVersion: kubelet.config.k8s.io/v1beta1
kind: KubeletConfiguration
serverTLSBootstrap: true
%s`, version, cfg.ClusterName, api, server, cfg.PodCIDR, cfg.ServiceCIDR, cfg.DNSDomain, components, kubelet)
}

// HardenControlPlane puts the files onto a control plane before kubeadm runs
// there. Only root can read them.
func HardenControlPlane(deps Deps, cfg core.Config, ip string) error {
	return hardenControlPlane(cfg, func(cmd string) error {
		out, err := deps.VMSSSH(cfg, ip, cmd)
		if err != nil {
			return fmt.Errorf("%w: %s", err, strings.Join(TailNonEmptyLines(out, 3), " "))
		}
		return nil
	},
		func(path, text string) error { return deps.WriteRemoteFile(cfg, ip, path, text, "600") })
}

// HardenExternalControlPlane is the same for a machine that is not a VM.
func HardenExternalControlPlane(cfg core.Config, run func(cmd string) error) error {
	return hardenControlPlane(cfg, run, func(path, text string) error {
		return run(fmt.Sprintf("umask 077; echo %s | base64 -d > %s", base64.StdEncoding.EncodeToString([]byte(text)), path))
	})
}

func hardenControlPlane(cfg core.Config, run func(cmd string) error, write func(path, text string) error) error {
	if !Hardened(cfg) {
		return nil
	}
	files, err := HardenFiles(cfg)
	if err != nil {
		return err
	}
	if err := run("sudo install -d -m 700 -o root " + hardenDir + " " + auditDir); err != nil {
		return err
	}
	for path, text := range files {
		tmp := "/tmp/" + path[strings.LastIndex(path, "/")+1:]
		if err := write(tmp, text); err != nil {
			return err
		}
		// the file belongs to root, and in /tmp only the owner may delete
		if err := run(fmt.Sprintf("sudo install -m 600 -o root %s %s && sudo rm -f %s", tmp, path, tmp)); err != nil {
			return err
		}
	}
	return nil
}

// HardenKernelScript is for every node. Without the first six settings the
// kubelet of a hardened cluster does not start (protectKernelDefaults).
const HardenKernelScript = `
cat <<'END_CONF' | sudo tee /etc/sysctl.d/90-proxkube-hardening.conf >/dev/null
# expected by the kubelet (protectKernelDefaults)
vm.overcommit_memory = 1
vm.panic_on_oom = 0
kernel.panic = 10
kernel.panic_on_oops = 1
kernel.keys.root_maxkeys = 1000000
kernel.keys.root_maxbytes = 25000000
# nobody needs these
kernel.kptr_restrict = 1
kernel.dmesg_restrict = 1
kernel.yama.ptrace_scope = 1
kernel.unprivileged_bpf_disabled = 1
net.core.bpf_jit_harden = 1
fs.suid_dumpable = 0
fs.protected_fifos = 2
fs.protected_regular = 2
net.ipv4.conf.all.accept_redirects = 0
net.ipv4.conf.default.accept_redirects = 0
net.ipv4.conf.all.send_redirects = 0
net.ipv4.conf.default.send_redirects = 0
net.ipv4.conf.all.accept_source_route = 0
net.ipv6.conf.all.accept_redirects = 0
net.ipv6.conf.default.accept_redirects = 0
net.ipv4.tcp_syncookies = 1
END_CONF
sudo sysctl --system -q || true
printf 'install dccp /bin/false\ninstall rds /bin/false\ninstall tipc /bin/false\n' | sudo tee /etc/modprobe.d/proxkube-hardening.conf >/dev/null
`

// HardenNodeScript is for the VMs proxkube makes, load balancers too. SSH is
// only changed when the configuration is valid, and nobody is locked out: we
// come with a key and not as root. Machines of the user keep their own SSH.
const HardenNodeScript = HardenKernelScript + `
if [ "$(id -un)" != root ]; then
  sudo mkdir -p /etc/ssh/sshd_config.d
  printf 'PasswordAuthentication no\nKbdInteractiveAuthentication no\nPermitRootLogin no\nPermitEmptyPasswords no\nX11Forwarding no\nAllowAgentForwarding no\nMaxAuthTries 4\nLoginGraceTime 30\nClientAliveInterval 300\n' | sudo tee /etc/ssh/sshd_config.d/00-proxkube.conf >/dev/null
  if sudo sshd -t; then sudo systemctl reload ssh 2>/dev/null || sudo systemctl reload sshd; else sudo rm -f /etc/ssh/sshd_config.d/00-proxkube.conf; echo "WARN: SSH was not changed, its configuration would not be valid"; fi
fi
sudo DEBIAN_FRONTEND=noninteractive apt-get -o DPkg::Lock::Timeout=300 -o Acquire::Retries=3 update -qq
sudo DEBIAN_FRONTEND=noninteractive apt-get -o DPkg::Lock::Timeout=300 -o Acquire::Retries=3 install -y -qq --no-install-recommends unattended-upgrades apparmor >/dev/null
cat <<'END_CONF' | sudo tee /etc/apt/apt.conf.d/52proxkube >/dev/null
APT::Periodic::Update-Package-Lists "1";
APT::Periodic::Unattended-Upgrade "1";
// a restart is for "Update the system", which empties the node first
Unattended-Upgrade::Automatic-Reboot "false";
Unattended-Upgrade::Package-Blacklist { "kubelet"; "kubeadm"; "kubectl"; "containerd"; };
END_CONF
sudo systemctl enable --now unattended-upgrades -q 2>/dev/null || true
echo "hardened"`
