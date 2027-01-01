// Package core hosts the runtime configuration, environment parsing, and
// Kubernetes client construction shared across proxkube's CLI and TUI layers.
// The main package re-exports these as unexported aliases for historical
// callers; new code should import core directly.
package core

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Config is the resolved runtime configuration for a proxkube-managed cluster.
// Fields are populated from an env-style file (see Load) with baked-in
// defaults.  RawEnv retains the raw key/value map so handlers can read
// less-common addon flags without expanding this struct.
type Config struct {
	ClusterName        string
	LogDir             string
	ETCDBackupDir      string
	KubeconfigPath     string
	CNIPlugin          string
	PodCIDR            string
	ServiceCIDR        string
	DNSDomain          string
	ProxmoxHost        string
	ProxmoxUser        string
	ProxmoxSSHKey      string
	ProxmoxNode        string
	ProxmoxNodes       string
	ProxmoxStorage     string
	DiskFormat         string
	VMCPUType          string
	ProxmoxAPIURL      string
	ProxmoxTokenID     string
	ProxmoxTokenSecret string
	ProxmoxInsecureTLS bool
	TemplateUser       string
	TemplateSSHKeyFile string
	KubectlOnProxmox   bool
	CPIPStart          string
	CPGateway          string
	CPDNS              string
	CPNetmask          string
	WorkerIPStart      string
	WorkerGateway      string
	WorkerDNS          string
	WorkerNetmask      string
	LBIP               string
	LBVIP              string
	LBGateway          string
	LBDNS              string
	LBNetmask          string
	CPCount            int
	CPVMIDStart        int
	TemplateVMID       int
	CPCores            int
	CPMemory           int
	CPDisk             string
	WorkerCount        int
	WorkerVMIDStart    int
	WorkerCores        int
	WorkerMemory       int
	WorkerDisk         string
	LBEnabled          bool
	// LBCount is 1 (one HAProxy VM) or 2 (pair with keepalived failover – no single point of failure).
	LBCount int
	// LB2IP / LB2VMID belong to the second load balancer (LB_COUNT=2).
	LB2IP   string
	LB2VMID int
	// CPPveNodes / WorkerPveNodes / LBPveNodes pin the VMs of a role to Proxmox nodes
	// (comma-separated, one entry per VM, repeated cyclically). Empty = PROXMOX_NODES round-robin.
	CPPveNodes     string
	WorkerPveNodes string
	LBPveNodes     string
	// CPExternalIPs are control planes outside Proxmox (e.g. a Raspberry Pi joined with
	// `proxkube node-join --control-plane`); the load balancers include them as backends.
	CPExternalIPs         string
	LBVMID                int
	LBCores               int
	LBMemory              int
	LBDisk                string
	CPLabels              string
	CPTaints              string
	WorkerLabels          string
	WorkerTaints          string
	APIServerExtraSANs    string // comma-separated extra SANs for kube-apiserver cert
	NautikTailscaleTag    string
	NautikDeeplinkTest    bool
	AddonsDefaultExposure string
	AddonsTailscaleTag    string
	AddonsTailnetHostname string
	RawEnv                map[string]string
	BuildMark             string // notes of the VMs an installation makes, see install/unfinished.go
}

// EnvString returns the raw env value for key (or empty when unset).
func (c Config) EnvString(key string) string {
	if c.RawEnv == nil {
		return ""
	}
	return c.RawEnv[key]
}

// EnvBool parses the raw env value for key as a boolean, falling back to def.
func (c Config) EnvBool(key string, def bool) bool {
	v := strings.TrimSpace(c.EnvString(key))
	if v == "" {
		return def
	}
	return strings.EqualFold(v, "true")
}

// Load parses the env file at configPath (auto-detected when empty) and
// returns a populated Config with defaults applied.
func Load(configPath string) (Config, error) {
	cfg := defaultConfig()

	if configPath == "" {
		detected, err := AutoDetect()
		if err != nil {
			return cfg, err
		}
		configPath = detected
	}
	if configPath == "" {
		return cfg, errors.New("no config found – create one with: proxkube init (or pass --config <file>)")
	}
	env, err := ParseEnvFile(configPath)
	if err != nil {
		return cfg, err
	}
	cfg.RawEnv = env

	applyClusterEnv(&cfg, env)
	applyProxmoxEnv(&cfg, env)
	applyNetworkEnv(&cfg, env)
	applyVMSizingEnv(&cfg, env)
	applyAddonEnv(&cfg, env)
	if err := applyPostDefaults(&cfg, configPath); err != nil {
		return cfg, err
	}

	return cfg, nil
}

func defaultConfig() Config {
	home := os.Getenv("HOME")
	return Config{
		ClusterName:        "k8s",
		LogDir:             filepath.Join(home, ".k8s-cluster-logs"),
		ETCDBackupDir:      "/var/lib/etcd-backups",
		CNIPlugin:          "flannel",
		PodCIDR:            "10.244.0.0/16",
		ServiceCIDR:        "10.96.0.0/12",
		DNSDomain:          "cluster.local",
		ProxmoxUser:        "root",
		ProxmoxNode:        "pve",
		ProxmoxStorage:     "local-lvm",
		DiskFormat:         "raw",
		VMCPUType:          "host",
		TemplateUser:       "ubuntu",
		TemplateSSHKeyFile: filepath.Join(home, ".ssh", "id_rsa.pub"),
		KubectlOnProxmox:   true,
		CPIPStart:          "10.10.10.200",
		CPNetmask:          "24",
		WorkerIPStart:      "10.10.10.210",
		WorkerNetmask:      "24",
		CPCount:            1,
		CPVMIDStart:        200,
		TemplateVMID:       9000,
		CPCores:            2,
		CPMemory:           8192,
		CPDisk:             "50G",
		WorkerCount:        2,
		WorkerVMIDStart:    210,
		WorkerCores:        4,
		WorkerMemory:       8192,
		WorkerDisk:         "50G",
		LBVMID:             199,
		LBCount:            1,
		LBCores:            2,
		LBMemory:           2048,
		LBDisk:             "25G",
		WorkerLabels:       "node-role=worker",
	}
}

func applyClusterEnv(cfg *Config, env map[string]string) {
	setStr(&cfg.ClusterName, env["CLUSTER_NAME"])
	if v := env["LOG_DIR"]; v != "" {
		cfg.LogDir = ExpandHome(v)
	}
	setStr(&cfg.ETCDBackupDir, env["ETCD_BACKUP_DIR"])
	if v := env["KUBECONFIG_LOCAL"]; v != "" {
		cfg.KubeconfigPath = ExpandHome(v)
	}
	setTrimmed(&cfg.CNIPlugin, env["CNI_PLUGIN"])
	setTrimmed(&cfg.PodCIDR, env["POD_CIDR"])
	setTrimmed(&cfg.ServiceCIDR, env["SERVICE_CIDR"])
	setTrimmed(&cfg.DNSDomain, env["DNS_DOMAIN"])
}

func applyProxmoxEnv(cfg *Config, env map[string]string) {
	setStr(&cfg.ProxmoxHost, env["PROXMOX_HOST"])
	setStr(&cfg.ProxmoxUser, env["PROXMOX_USER"])
	if v := env["PROXMOX_SSH_KEY"]; v != "" {
		cfg.ProxmoxSSHKey = ExpandHome(v)
	}
	setStr(&cfg.ProxmoxNode, env["PROXMOX_NODE"])
	setTrimmed(&cfg.ProxmoxNodes, env["PROXMOX_NODES"])
	setTrimmed(&cfg.ProxmoxStorage, env["PROXMOX_STORAGE"])
	setTrimmed(&cfg.DiskFormat, env["DISK_FORMAT"])
	setTrimmed(&cfg.VMCPUType, env["VM_CPU_TYPE"])
	setTrimmed(&cfg.ProxmoxAPIURL, env["PROXMOX_API_URL"])
	setTrimmed(&cfg.ProxmoxTokenID, env["PROXMOX_API_TOKEN_ID"])
	setTrimmed(&cfg.ProxmoxTokenSecret, env["PROXMOX_API_TOKEN_SECRET"])
	if v := env["PROXMOX_API_INSECURE_TLS"]; v != "" {
		cfg.ProxmoxInsecureTLS = strings.EqualFold(strings.TrimSpace(v), "true")
	}
	setStr(&cfg.TemplateUser, env["TEMPLATE_USER"])
	if v := env["TEMPLATE_SSH_KEY_FILE"]; v != "" {
		cfg.TemplateSSHKeyFile = ExpandHome(v)
	}
	if v := env["KUBECTL_ON_PROXMOX"]; v != "" {
		cfg.KubectlOnProxmox = strings.EqualFold(v, "true")
	}
}

func applyNetworkEnv(cfg *Config, env map[string]string) {
	setStr(&cfg.CPIPStart, env["CP_IP_START"])
	setStr(&cfg.CPGateway, env["CP_GATEWAY"])
	setStr(&cfg.CPDNS, env["CP_DNS"])
	setStr(&cfg.CPNetmask, env["CP_NETMASK"])
	setStr(&cfg.WorkerIPStart, env["WORKER_IP_START"])
	setStr(&cfg.WorkerGateway, env["WORKER_GATEWAY"])
	setStr(&cfg.WorkerDNS, env["WORKER_DNS"])
	setStr(&cfg.WorkerNetmask, env["WORKER_NETMASK"])
	setTrimmed(&cfg.APIServerExtraSANs, env["APISERVER_EXTRA_SANS"])
	setStr(&cfg.LBIP, env["LB_IP"])
	setStr(&cfg.LBVIP, env["LB_VIP"])
	setStr(&cfg.LBGateway, env["LB_GATEWAY"])
	setStr(&cfg.LBDNS, env["LB_DNS"])
	setStr(&cfg.LBNetmask, env["LB_NETMASK"])
	if v := env["LB_ENABLED"]; v != "" {
		cfg.LBEnabled = strings.EqualFold(v, "true")
	}
	setStr(&cfg.LB2IP, env["LB2_IP"])
	setTrimmed(&cfg.CPExternalIPs, env["CP_EXTERNAL_IPS"])
}

func applyVMSizingEnv(cfg *Config, env map[string]string) {
	cfg.CPCount = IntDefault(env["CP_COUNT"], cfg.CPCount)
	cfg.CPVMIDStart = IntDefault(env["CP_VMID_START"], cfg.CPVMIDStart)
	cfg.TemplateVMID = IntDefault(env["TEMPLATE_VMID"], cfg.TemplateVMID)
	cfg.CPCores = IntDefault(env["CP_CORES"], cfg.CPCores)
	cfg.CPMemory = IntDefault(env["CP_MEMORY"], cfg.CPMemory)
	setTrimmed(&cfg.CPDisk, env["CP_DISK"])
	cfg.WorkerCount = IntDefault(env["WORKER_COUNT"], cfg.WorkerCount)
	cfg.WorkerVMIDStart = IntDefault(env["WORKER_VMID_START"], cfg.WorkerVMIDStart)
	cfg.WorkerCores = IntDefault(env["WORKER_CORES"], cfg.WorkerCores)
	cfg.WorkerMemory = IntDefault(env["WORKER_MEMORY"], cfg.WorkerMemory)
	setTrimmed(&cfg.WorkerDisk, env["WORKER_DISK"])
	cfg.LBVMID = IntDefault(env["LB_VMID"], cfg.LBVMID)
	cfg.LBCount = IntDefault(env["LB_COUNT"], cfg.LBCount)
	if cfg.LBCount < 1 {
		cfg.LBCount = 1
	}
	if cfg.LBCount > 2 {
		cfg.LBCount = 2
	}
	cfg.LB2VMID = IntDefault(env["LB2_VMID"], cfg.LBVMID-1)
	setTrimmed(&cfg.CPPveNodes, env["CP_PVE_NODES"])
	setTrimmed(&cfg.WorkerPveNodes, env["WORKER_PVE_NODES"])
	setTrimmed(&cfg.LBPveNodes, env["LB_PVE_NODES"])
	cfg.LBCores = IntDefault(env["LB_CORES"], cfg.LBCores)
	cfg.LBMemory = IntDefault(env["LB_MEMORY"], cfg.LBMemory)
	setTrimmed(&cfg.LBDisk, env["LB_DISK"])
	setTrimmed(&cfg.CPLabels, env["CP_LABELS"])
	setTrimmed(&cfg.CPTaints, env["CP_TAINTS"])
	setTrimmed(&cfg.WorkerLabels, env["WORKER_LABELS"])
	setTrimmed(&cfg.WorkerTaints, env["WORKER_TAINTS"])
}

func applyAddonEnv(cfg *Config, env map[string]string) {
	setTrimmed(&cfg.NautikTailscaleTag, env["NAUTIK_TAILSCALE_TAG"])
	if v := env["NAUTIK_DEEPLINK_TEST"]; v != "" {
		t := strings.TrimSpace(v)
		cfg.NautikDeeplinkTest = strings.EqualFold(t, "true") || t == "1"
	}
	if v := env["ADDONS_DEFAULT_EXPOSURE"]; v != "" {
		cfg.AddonsDefaultExposure = strings.ToLower(strings.TrimSpace(v))
	}
	setTrimmed(&cfg.AddonsTailscaleTag, env["ADDONS_TAILSCALE_TAG"])
	setTrimmed(&cfg.AddonsTailnetHostname, env["ADDONS_TAILNET_HOSTNAME"])
}

func applyPostDefaults(cfg *Config, configPath string) error {
	if cfg.ProxmoxHost == "" {
		return fmt.Errorf("PROXMOX_HOST missing in %s", configPath)
	}
	if cfg.ProxmoxSSHKey == "" {
		cfg.ProxmoxSSHKey = filepath.Join(os.Getenv("HOME"), ".ssh", "id_rsa")
	}
	if cfg.KubeconfigPath == "" {
		if v := strings.TrimSpace(os.Getenv("KUBECONFIG")); v != "" {
			cfg.KubeconfigPath = ExpandHome(strings.Split(v, ":")[0])
		} else {
			cfg.KubeconfigPath = filepath.Join(os.Getenv("HOME"), ".kube", "config-"+cfg.ClusterName)
		}
	}
	if cfg.ProxmoxAPIURL == "" {
		cfg.ProxmoxAPIURL = "https://" + cfg.ProxmoxHost + ":8006"
	}
	return nil
}

// setStr sets *dst to src if src is non-empty.
func setStr(dst *string, src string) {
	if src != "" {
		*dst = src
	}
}

// setTrimmed sets *dst to strings.TrimSpace(src) if src is non-empty.
func setTrimmed(dst *string, src string) {
	if src != "" {
		*dst = strings.TrimSpace(src)
	}
}

// AutoDetect searches well-known locations and the cwd for a proxkube env file.
func AutoDetect() (string, error) {
	home := os.Getenv("HOME")

	wellKnown := []string{
		filepath.Join(home, ".config", "proxkube", "proxkube.env"),
		"/etc/proxkube/proxkube.env",
	}
	for _, p := range wellKnown {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}

	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(cwd)
	if err != nil {
		return "", err
	}
	candidates := make([]string, 0, 3)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".env") || strings.Contains(e.Name(), ".example") {
			continue
		}
		candidates = append(candidates, filepath.Join(cwd, e.Name()))
	}
	if len(candidates) == 1 {
		return candidates[0], nil
	}
	for _, c := range candidates {
		b := filepath.Base(c)
		if b != "hetzner.env" && b != "onprem.env" {
			return c, nil
		}
	}
	if len(candidates) > 0 {
		return candidates[0], nil
	}
	return "", nil
}

// ParseEnvFile parses a shell-style KEY=VALUE file.  Honors `export` prefixes,
// `# ...` comments (leading or inline with `  # `), and quoted values.
// Configs that proxkube Desktop stored encrypted (DPAPI) are decrypted in memory.
func ParseEnvFile(path string) (map[string]string, error) {
	data, err := ReadConfigFile(path)
	if err != nil {
		return nil, err
	}

	out := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "export ") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		}
		eq := strings.Index(line, "=")
		if eq <= 0 {
			continue
		}
		k := strings.TrimSpace(line[:eq])
		v := strings.TrimSpace(line[eq+1:])
		if i := strings.Index(v, " #"); i >= 0 {
			v = strings.TrimSpace(v[:i])
		}
		v = strings.Trim(v, `"'`)
		out[k] = v
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// IntDefault parses s as int, falling back to def on empty or parse error.
func IntDefault(s string, def int) int {
	if s == "" {
		return def
	}
	v, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return def
	}
	return v
}

// ExpandHome resolves ~, ~/foo, and $HOME in path using the HOME env var.
func ExpandHome(path string) string {
	home := os.Getenv("HOME")
	if home == "" {
		return path
	}
	if strings.HasPrefix(path, "~/") || path == "~" {
		return home + path[1:]
	}
	return strings.ReplaceAll(path, "$HOME", home)
}

// IncrementIPv4 returns ip + n as a dotted-quad, or the original ip when
// parsing fails or the result overflows.
// OffsetIPv4 adds n (may be negative) to the last address; ip is returned unchanged when it is no IPv4.
func OffsetIPv4(ip string, n int) string {
	parsed := net.ParseIP(ip).To4()
	if parsed == nil {
		return ip
	}
	val := int64(parsed[0])<<24 | int64(parsed[1])<<16 | int64(parsed[2])<<8 | int64(parsed[3])
	val += int64(n)
	if val < 0 || val > 0xFFFFFFFF {
		return ip
	}
	return fmt.Sprintf("%d.%d.%d.%d", byte(val>>24), byte(val>>16), byte(val>>8), byte(val))
}

// ExternalCPIPs returns CP_EXTERNAL_IPS as a list.
func (c Config) ExternalCPIPs() []string {
	var out []string
	for _, ip := range strings.Split(c.CPExternalIPs, ",") {
		if ip = strings.TrimSpace(ip); ip != "" {
			out = append(out, ip)
		}
	}
	return out
}

// SecondLBIP is the address of the second load balancer: LB2_IP, else LB_VIP-1 (.197 by default).
func (c Config) SecondLBIP() string {
	if strings.TrimSpace(c.LB2IP) != "" {
		return strings.TrimSpace(c.LB2IP)
	}
	return OffsetIPv4(strings.TrimSpace(c.LBVIP), -1)
}

func IncrementIPv4(ip string, n int) string {
	parsed := net.ParseIP(ip).To4()
	if parsed == nil {
		return ip
	}
	val := uint32(parsed[0])<<24 | uint32(parsed[1])<<16 | uint32(parsed[2])<<8 | uint32(parsed[3])
	result := uint64(val) + uint64(n)
	if result > 0xFFFFFFFF {
		return ip
	}
	val = uint32(result)
	return fmt.Sprintf("%d.%d.%d.%d", byte(val>>24), byte(val>>16), byte(val>>8), byte(val))
}
