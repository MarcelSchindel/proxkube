package main

// ─── field types ──────────────────────────────────────────────────────────────

type cfgFieldType int

const (
	cfgBool     cfgFieldType = iota // toggle ON/OFF
	cfgString                       // free text
	cfgPassword                     // free text, masked by default
	cfgSelect                       // predefined options
)

// ─── field definition ─────────────────────────────────────────────────────────

type cfgFieldDef struct {
	Key     string
	Type    cfgFieldType
	Label   string   // short friendly name shown in list
	Desc    string   // one-line hint shown below field in edit mode
	Options []string // for cfgSelect only
}

// ─── group ────────────────────────────────────────────────────────────────────

type cfgGroup struct {
	Title  string
	Fields []cfgFieldDef
}

// configGroups defines all known config keys, their types, and how they are
// organised in the Config Editor. Unknown keys from the .env are appended at
// the end under an "Other" group.
var configGroups = []cfgGroup{
	{
		Title: "CLUSTER IDENTITY",
		Fields: []cfgFieldDef{
			{Key: "CLUSTER_NAME", Type: cfgString, Label: "Cluster Name", Desc: "Used in kubeconfig context, labels, and DNS records"},
			{Key: "DEPLOY_TARGET", Type: cfgSelect, Label: "Deploy Target", Desc: "Deployment environment", Options: []string{"onprem", "hetzner"}},
		},
	},
	{
		Title: "PROXMOX CONNECTION",
		Fields: []cfgFieldDef{
			{Key: "PROXMOX_HOST", Type: cfgString, Label: "Proxmox host", Desc: "IP or hostname of the Proxmox server"},
			{Key: "PROXMOX_USER", Type: cfgString, Label: "Proxmox user", Desc: "SSH user (default: root)"},
			{Key: "PROXMOX_SSH_KEY", Type: cfgString, Label: "SSH key path", Desc: "Path to SSH private key — auto-generated if empty"},
			{Key: "PROXMOX_NODE", Type: cfgString, Label: "Proxmox node", Desc: "Proxmox node name (default: pve)"},
			{Key: "PROXMOX_NODES", Type: cfgString, Label: "Multi-node", Desc: "Comma-separated nodes for VM distribution (e.g. pve1,pve2,pve3)"},
			{Key: "CP_PVE_NODES", Type: cfgString, Label: "Control-plane hosts", Desc: "Proxmox node per control plane, comma-separated (e.g. pve1,pve2,pve3)"},
			{Key: "WORKER_PVE_NODES", Type: cfgString, Label: "Worker hosts", Desc: "Proxmox node per worker, comma-separated (repeats cyclically)"},
			{Key: "PROXMOX_STORAGE", Type: cfgString, Label: "Storage", Desc: "Proxmox storage ID (local-lvm | local-zfs | ceph | dir)"},
			{Key: "PROXMOX_BRIDGE", Type: cfgString, Label: "Network bridge", Desc: "Network bridge (vmbr0 = on-prem, vmbr1 = Hetzner private)"},
			{Key: "DISK_FORMAT", Type: cfgSelect, Label: "Disk format", Desc: "raw = faster; qcow2 = snapshot-capable", Options: []string{"raw", "qcow2"}},
			{Key: "VM_CPU_TYPE", Type: cfgString, Label: "CPU type", Desc: "QEMU CPU type (default: host)"},
		},
	},
	{
		Title: "PROXMOX API TOKEN",
		Fields: []cfgFieldDef{
			{Key: "PROXMOX_API_TOKEN_ID", Type: cfgString, Label: "Token ID", Desc: "e.g. root@pam!proxkube"},
			{Key: "PROXMOX_API_TOKEN_SECRET", Type: cfgPassword, Label: "Token secret", Desc: "API token secret value"},
			{Key: "PROXMOX_API_INSECURE_TLS", Type: cfgBool, Label: "Insecure TLS", Desc: "Skip TLS verification for self-signed certs"},
			{Key: "PROXMOX_API_TLS_SHA256", Type: cfgString, Label: "TLS key pin", Desc: "SHA-256 of the host's public key; accepts exactly this self-signed certificate"},
		},
	},
	{
		Title: "HETZNER (DEPLOY_TARGET=hetzner only)",
		Fields: []cfgFieldDef{
			{Key: "HETZNER_PUBLIC_IP", Type: cfgString, Label: "Public IP", Desc: "Public IP of the Hetzner dedicated server"},
			{Key: "HETZNER_SERVER_NUMBER", Type: cfgString, Label: "Server number", Desc: "Server number in Hetzner Robot (written by 'proxkube hetzner setup')"},
			{Key: "HETZNER_HOSTS", Type: cfgString, Label: "Servers", Desc: "All servers of a cluster over several servers: node=address,… (written by 'proxkube hetzner setup --servers')"},
			{Key: "HETZNER_ROBOT_USER", Type: cfgString, Label: "Robot user", Desc: "Web service user for 'proxkube hetzner' (Robot → Settings → Web service)"},
			{Key: "HETZNER_ROBOT_PASSWORD", Type: cfgPassword, Label: "Robot password", Desc: "Web service password for 'proxkube hetzner'"},
			{Key: "HETZNER_PRIVATE_NET", Type: cfgString, Label: "Private net base", Desc: "Private VM subnet base (e.g. 10.10.10)"},
			{Key: "HETZNER_VM_GW", Type: cfgString, Label: "VM gateway", Desc: "VM gateway IP (Proxmox host on vmbr1)"},
			{Key: "HETZNER_SSH_PORT_BASE", Type: cfgString, Label: "SSH port base", Desc: "Port-forward base (CP→base+1, Workers→base+10)"},
		},
	},
	{
		Title: "VM TEMPLATE",
		Fields: []cfgFieldDef{
			{Key: "TEMPLATE_VMID", Type: cfgString, Label: "Template VM ID", Desc: "Proxmox VM ID for the cloud-init template"},
			{Key: "TEMPLATE_USER", Type: cfgString, Label: "Template user", Desc: "Cloud-init default user (ubuntu | debian)"},
			{Key: "TEMPLATE_SSH_KEY_FILE", Type: cfgString, Label: "SSH public key", Desc: "Public key injected into VMs via cloud-init"},
			{Key: "TEMPLATE_AUTO_CREATE", Type: cfgBool, Label: "Auto-create template", Desc: "Build template automatically if TEMPLATE_VMID is missing"},
			{Key: "UBUNTU_CODENAME", Type: cfgSelect, Label: "OS codename", Desc: "Cloud image to use", Options: []string{"noble", "jammy", "bookworm"}},
		},
	},
	{
		Title: "KUBERNETES NETWORK",
		Fields: []cfgFieldDef{
			{Key: "CNI_PLUGIN", Type: cfgSelect, Label: "CNI plugin", Desc: "Pod network. Flannel does not enforce network policies, Cilium and Calico do", Options: []string{"flannel", "calico", "cilium"}},
			{Key: "POD_CIDR", Type: cfgString, Label: "Pod CIDR", Desc: "Pod network (flannel default: 10.244.0.0/16)"},
			{Key: "SERVICE_CIDR", Type: cfgString, Label: "Service CIDR", Desc: "Service network (default: 10.96.0.0/12)"},
			{Key: "DNS_DOMAIN", Type: cfgString, Label: "DNS domain", Desc: "Cluster DNS domain (default: cluster.local)"},
			{Key: "CALICO_VERSION", Type: cfgString, Label: "Calico version", Desc: "Pin Calico version — empty = latest stable"},
			{Key: "CALICO_BPF", Type: cfgSelect, Label: "Calico eBPF dataplane", Desc: "Enable eBPF dataplane (replaces kube-proxy, requires kernel ≥5.3)", Options: []string{"false", "true"}},
			{Key: "FLANNEL_VERSION", Type: cfgString, Label: "Flannel version", Desc: "Pin Flannel version — empty = latest stable"},
			{Key: "CILIUM_KUBE_PROXY_REPLACEMENT", Type: cfgSelect, Label: "Cilium kube-proxy replacement", Desc: "Replace kube-proxy with Cilium eBPF (requires kernel ≥5.3)", Options: []string{"false", "true"}},
			{Key: "CILIUM_ENCRYPTION", Type: cfgSelect, Label: "Encrypt pod traffic", Desc: "Traffic between the nodes goes through WireGuard (Cilium only, decided at the installation)", Options: []string{"false", "true"}},
			{Key: "CILIUM_HUBBLE", Type: cfgSelect, Label: "Cilium Hubble", Desc: "Enable Hubble relay + UI at install time", Options: []string{"false", "true"}},
		},
	},
	{
		Title: "CONTROL PLANE",
		Fields: []cfgFieldDef{
			{Key: "CP_COUNT", Type: cfgString, Label: "Node count", Desc: "1 = single, 3 = HA (requires LB_ENABLED=true)"},
			{Key: "CP_VMID_START", Type: cfgString, Label: "VMID start", Desc: "First control plane VMID (default: 200)"},
			{Key: "CP_CORES", Type: cfgString, Label: "vCPUs", Desc: "vCPU count per control plane node"},
			{Key: "CP_MEMORY", Type: cfgString, Label: "Memory (MB)", Desc: "RAM per control plane node in MB"},
			{Key: "CP_DISK", Type: cfgString, Label: "Disk size", Desc: "Root disk size (e.g. 50G)"},
			{Key: "CP_IP_START", Type: cfgString, Label: "IP start", Desc: "First control plane IP — auto-detected if empty"},
			{Key: "CP_GATEWAY", Type: cfgString, Label: "Gateway", Desc: "Gateway IP — auto-detected if empty"},
			{Key: "CP_DNS", Type: cfgString, Label: "DNS", Desc: "DNS server — auto-detected if empty"},
			{Key: "CP_NETMASK", Type: cfgString, Label: "Netmask", Desc: "Subnet mask — auto-detected if empty"},
			{Key: "CP_LABELS", Type: cfgString, Label: "Labels", Desc: "Node labels (key=value,key=value)"},
			{Key: "CP_TAINTS", Type: cfgString, Label: "Taints", Desc: "Node taints (key=value:Effect)"},
		},
	},
	{
		Title: "WORKERS",
		Fields: []cfgFieldDef{
			{Key: "WORKER_COUNT", Type: cfgString, Label: "Node count", Desc: "Number of worker nodes"},
			{Key: "WORKER_VMID_START", Type: cfgString, Label: "VMID start", Desc: "First worker VMID (default: 210)"},
			{Key: "WORKER_CORES", Type: cfgString, Label: "vCPUs", Desc: "vCPU count per worker node"},
			{Key: "WORKER_MEMORY", Type: cfgString, Label: "Memory (MB)", Desc: "RAM per worker node in MB"},
			{Key: "WORKER_DISK", Type: cfgString, Label: "Disk size", Desc: "Root disk size (e.g. 50G)"},
			{Key: "WORKER_IP_START", Type: cfgString, Label: "IP start", Desc: "First worker IP — auto-detected if empty"},
			{Key: "WORKER_GATEWAY", Type: cfgString, Label: "Gateway", Desc: "Gateway IP — auto-detected if empty"},
			{Key: "WORKER_DNS", Type: cfgString, Label: "DNS", Desc: "DNS server — auto-detected if empty"},
			{Key: "WORKER_NETMASK", Type: cfgString, Label: "Netmask", Desc: "Subnet mask — auto-detected if empty"},
			{Key: "WORKER_LABELS", Type: cfgString, Label: "Labels", Desc: "Node labels (key=value,key=value)"},
			{Key: "WORKER_TAINTS", Type: cfgString, Label: "Taints", Desc: "Node taints (key=value:Effect)"},
		},
	},
	{
		Title: "HAPROXY LOAD BALANCER (HA only)",
		Fields: []cfgFieldDef{
			{Key: "LB_ENABLED", Type: cfgBool, Label: "Enable LB", Desc: "Required when CP_COUNT=3 for HA control plane"},
			{Key: "LB_VMID", Type: cfgString, Label: "LB VMID", Desc: "VM ID for the HAProxy load balancer (default: 199)"},
			{Key: "LB_CORES", Type: cfgString, Label: "vCPUs", Desc: "vCPU count for LB VM (default: 1)"},
			{Key: "LB_MEMORY", Type: cfgString, Label: "Memory (MB)", Desc: "RAM for LB VM in MB (default: 1024)"},
			{Key: "LB_DISK", Type: cfgString, Label: "Disk size", Desc: "Root disk size (default: 25G)"},
			{Key: "LB_IP", Type: cfgString, Label: "LB IP", Desc: "LB VM IP — auto-detected if empty"},
			{Key: "LB_VIP", Type: cfgString, Label: "Virtual IP", Desc: "Keepalived VIP (e.g. .198 in host subnet)"},
			{Key: "LB_COUNT", Type: cfgString, Label: "LB count", Desc: "1 = one HAProxy VM, 2 = keepalived pair (no single point of failure)"},
			{Key: "LB2_IP", Type: cfgString, Label: "Second LB IP", Desc: "IP of the second LB (default: VIP-1, e.g. .197)"},
			{Key: "LB2_VMID", Type: cfgString, Label: "Second LB VMID", Desc: "VM ID of the second LB (default: LB_VMID-1)"},
			{Key: "LB_PVE_NODES", Type: cfgString, Label: "LB hosts", Desc: "Proxmox nodes for the LBs, comma-separated (e.g. pve1,pve2)"},
			{Key: "CP_EXTERNAL_IPS", Type: cfgString, Label: "External control planes", Desc: "IPs of control planes outside Proxmox (e.g. a Raspberry Pi), added to HAProxy"},
			{Key: "LB_GATEWAY", Type: cfgString, Label: "Gateway", Desc: "Gateway IP — auto-detected if empty"},
		},
	},
	{
		Title: "LOCAL ACCESS",
		Fields: []cfgFieldDef{
			{Key: "KUBECONFIG_LOCAL", Type: cfgString, Label: "Kubeconfig path", Desc: "Local path for the downloaded kubeconfig file"},
			{Key: "KUBECTL_ON_PROXMOX", Type: cfgBool, Label: "kubectl on Proxmox", Desc: "Install kubectl on the Proxmox host after cluster creation"},
		},
	},
	{
		Title: "CLOUDFLARE",
		Fields: []cfgFieldDef{
			{Key: "CLOUDFLARE_API_TOKEN", Type: cfgPassword, Label: "API Token", Desc: "Two permissions: Zone → DNS → Edit and Zone → Zone → Read"},
			{Key: "CLOUDFLARE_EMAIL", Type: cfgString, Label: "Email", Desc: "Account email for Let's Encrypt notifications"},
			{Key: "CLOUDFLARE_DOMAIN", Type: cfgString, Label: "Cluster domain", Desc: "Services at <addon>.<domain> (e.g. k8s.example.com)"},
			{Key: "CLOUDFLARE_ZONE", Type: cfgString, Label: "Root zone", Desc: "Root zone — leave empty if same as CLOUDFLARE_DOMAIN"},
			{Key: "CLOUDFLARE_PROXIED", Type: cfgBool, Label: "Proxied", Desc: "Route through Cloudflare CDN (orange cloud)"},
		},
	},
	{
		Title: "TRAEFIK",
		Fields: []cfgFieldDef{
			{Key: "ADDON_TRAEFIK", Type: cfgBool, Label: "Enable Traefik", Desc: "Ingress controller and TLS termination"},
			{Key: "ADDON_TRAEFIK_DASHBOARD", Type: cfgBool, Label: "Dashboard", Desc: "Expose Traefik dashboard (protected by BasicAuth)"},
			{Key: "ADMIN_UI_PASSWORD", Type: cfgPassword, Label: "Dashboard password", Desc: "BasicAuth password — auto-generated if empty"},
			{Key: "ADDON_TRAEFIK_LETS_ENCRYPT", Type: cfgBool, Label: "Let's Encrypt", Desc: "ACME HTTP01 (use cert-manager + Cloudflare for DNS01/wildcard)"},
			{Key: "ADDON_TRAEFIK_ACME_EMAIL", Type: cfgString, Label: "ACME email", Desc: "Required when Let's Encrypt is enabled"},
			{Key: "ADDON_TRAEFIK_ACME_DOMAIN", Type: cfgString, Label: "ACME domain", Desc: "Fallback domain when CLOUDFLARE_DOMAIN is not set"},
			{Key: "GATEWAY_API", Type: cfgBool, Label: "Gateway API", Desc: "Install Gateway API CRDs + Traefik GatewayClass"},
		},
	},
	{
		Title: "CERT-MANAGER",
		Fields: []cfgFieldDef{
			{Key: "ADDON_CERT_MANAGER", Type: cfgBool, Label: "Enable Cert-Manager", Desc: "Automatic TLS (DNS01 wildcard with Cloudflare, or HTTP01)"},
		},
	},
	{
		Title: "EXTERNAL-DNS",
		Fields: []cfgFieldDef{
			{Key: "ADDON_EXTERNAL_DNS", Type: cfgBool, Label: "Enable External-DNS", Desc: "Auto-create Cloudflare DNS records for Ingress/Services"},
		},
	},
	{
		Title: "METALLB",
		Fields: []cfgFieldDef{
			{Key: "ADDON_METALLB", Type: cfgBool, Label: "Enable MetalLB", Desc: "Assigns real IPs to LoadBalancer services (bare-metal only)"},
			{Key: "METALLB_IP_RANGE", Type: cfgString, Label: "IP Range", Desc: "e.g. 192.168.1.240-192.168.1.250 (must be free in subnet)"},
		},
	},
	{
		Title: "LOCAL PATH STORAGE",
		Fields: []cfgFieldDef{
			{Key: "ADDON_LOCAL_PATH", Type: cfgBool, Label: "Enable Local Path", Desc: "Node-local StorageClass (Rancher local-path) — light alternative to Longhorn for small/single-node clusters"},
			{Key: "LOCAL_PATH_DEFAULT_CLASS", Type: cfgBool, Label: "Default StorageClass", Desc: "Mark local-path as default (skipped if another default exists)"},
		},
	},
	{
		Title: "LONGHORN",
		Fields: []cfgFieldDef{
			{Key: "ADDON_LONGHORN", Type: cfgBool, Label: "Enable Longhorn", Desc: "Distributed replicated block storage (recommended for HA)"},
			{Key: "LONGHORN_REPLICA_COUNT", Type: cfgString, Label: "Replica count", Desc: "Replicas per volume — set to worker count for full HA"},
		},
	},
	{
		Title: "MONITORING",
		Fields: []cfgFieldDef{
			{Key: "ADDON_MONITORING", Type: cfgBool, Label: "Enable Monitoring", Desc: "Prometheus + Grafana + Loki + Alloy + Alertmanager (full observability stack)"},
			{Key: "MONITORING_GRAFANA_PASSWORD", Type: cfgPassword, Label: "Grafana password", Desc: "Grafana admin password — auto-generated if empty"},
			{Key: "MONITORING_PROFILE", Type: cfgSelect, Label: "Profile", Desc: "standard = Prometheus, Grafana, Loki, Alertmanager (~1.5 GiB RAM); small = Prometheus + Grafana with limits (~0.6 GiB)", Options: []string{"standard", "small"}},
			{Key: "MONITORING_RETENTION", Type: cfgString, Label: "Retention", Desc: "Prometheus metrics retention (e.g. 7d, 30d, 90d)"},
			{Key: "ALERTMANAGER_DISCORD_WEBHOOK", Type: cfgString, Label: "Discord webhook", Desc: "Discord webhook URL for alert notifications"},
			{Key: "ALERTMANAGER_SLACK_WEBHOOK", Type: cfgString, Label: "Slack webhook", Desc: "Slack incoming webhook URL"},
			{Key: "ALERTMANAGER_SLACK_CHANNEL", Type: cfgString, Label: "Slack channel", Desc: "Slack channel for alerts (e.g. #alerts)"},
			{Key: "ADDON_FALCO", Type: cfgBool, Label: "Enable Falco", Desc: "eBPF-based runtime security and threat detection"},
		},
	},
	{
		Title: "ARGOCD",
		Fields: []cfgFieldDef{
			{Key: "ADDON_ARGOCD", Type: cfgBool, Label: "Enable ArgoCD", Desc: "GitOps continuous delivery"},
		},
	},
	{
		Title: "GITEA",
		Fields: []cfgFieldDef{
			{Key: "ADDON_GITEA", Type: cfgBool, Label: "Enable Gitea", Desc: "Self-hosted Git server — single source of truth for GitOps"},
			{Key: "GITEA_ADMIN_PASSWORD", Type: cfgPassword, Label: "Admin password", Desc: "auto-generated if empty"},
			{Key: "GITEA_DOMAIN", Type: cfgString, Label: "Domain", Desc: "default: git.<CLOUDFLARE_DOMAIN>"},
			{Key: "GITEA_STORAGE", Type: cfgString, Label: "Storage size", Desc: "PVC size for repository data"},
			{Key: "GITEA_STORAGE_CLASS", Type: cfgString, Label: "Storage class", Desc: "empty = auto (longhorn > nfs-client > cluster default)"},
			{Key: "GITEA_VALKEY_STORAGE", Type: cfgString, Label: "Valkey storage", Desc: "PVC size for Valkey (cache/queue)"},
		},
	},
	{
		Title: "WOODPECKER CI",
		Fields: []cfgFieldDef{
			{Key: "ADDON_WOODPECKER", Type: cfgBool, Label: "Enable Woodpecker", Desc: "CI/CD pipeline runner (requires ADDON_GITEA=true)"},
			{Key: "WOODPECKER_DOMAIN", Type: cfgString, Label: "Domain", Desc: "default: ci.<CLOUDFLARE_DOMAIN>"},
			{Key: "WOODPECKER_GITEA_CLIENT", Type: cfgString, Label: "Gitea OAuth2 Client ID", Desc: "Create in Gitea → Settings → Applications"},
			{Key: "WOODPECKER_GITEA_SECRET", Type: cfgPassword, Label: "Gitea OAuth2 Secret", Desc: "OAuth2 client secret from Gitea"},
			{Key: "WOODPECKER_AGENT_REPLICAS", Type: cfgString, Label: "Agent replicas", Desc: "Parallel build agents (default: 2)"},
			{Key: "WOODPECKER_STORAGE", Type: cfgString, Label: "Storage size", Desc: "PVC size for build history"},
		},
	},
	{
		Title: "RENOVATE",
		Fields: []cfgFieldDef{
			{Key: "ADDON_RENOVATE", Type: cfgBool, Label: "Enable Renovate", Desc: "Automated dependency update PRs (requires ADDON_GITEA=true)"},
			{Key: "RENOVATE_CRON_SCHEDULE", Type: cfgString, Label: "Cron schedule", Desc: "When to run Renovate (default: 0 2 * * *)"},
			{Key: "RENOVATE_GITEA_TOKEN", Type: cfgPassword, Label: "Gitea token", Desc: "Gitea access token — auto-generated placeholder if empty"},
		},
	},
	{
		Title: "FLUX CD",
		Fields: []cfgFieldDef{
			{Key: "ADDON_FLUX", Type: cfgBool, Label: "Enable Flux", Desc: "Flux CD GitOps operator"},
		},
	},
	{
		Title: "GITOPS",
		Fields: []cfgFieldDef{
			{Key: "GITOPS_ENFORCE", Type: cfgBool, Label: "Enforce GitOps mode", Desc: "Lock all addon mutations to Git (requires Gitea + ArgoCD)"},
			{Key: "GITOPS_ARGO_GIT_URL_MODE", Type: cfgSelect, Label: "ArgoCD Git URL mode", Desc: "internal = cluster-internal Gitea; public = external Gitea URL", Options: []string{"internal", "public"}},
			{Key: "GITEA_URL", Type: cfgString, Label: "Gitea URL override", Desc: "Override auto-detected Gitea API base URL"},
			{Key: "GITEA_ROOT_URL", Type: cfgString, Label: "Gitea root URL override", Desc: "Alternative Gitea endpoint (e.g. external ingress URL)"},
			{Key: "GITEA_ADMIN_USER", Type: cfgString, Label: "Gitea admin user override", Desc: "Override auto-detected Gitea admin username"},
		},
	},
	{
		Title: "AUTHENTIK",
		Fields: []cfgFieldDef{
			{Key: "ADDON_AUTHENTIK", Type: cfgBool, Label: "Enable Authentik", Desc: "SSO / Identity Provider (OIDC, SAML, LDAP)"},
			{Key: "AUTHENTIK_ADMIN_PASSWORD", Type: cfgPassword, Label: "Admin password", Desc: "auto-generated if empty"},
			{Key: "AUTHENTIK_SECRET_KEY", Type: cfgPassword, Label: "Secret key", Desc: "auto-generated; DO NOT change after first install"},
		},
	},
	{
		Title: "TAILSCALE",
		Fields: []cfgFieldDef{
			{Key: "ADDON_TAILSCALE", Type: cfgBool, Label: "Enable Tailscale", Desc: "Tailscale VPN operator — exposes services via Tailnet"},
			{Key: "TAILSCALE_OAUTH_CLIENT_ID", Type: cfgString, Label: "OAuth2 Client ID", Desc: "From Tailscale admin → Settings → OAuth clients"},
			{Key: "TAILSCALE_OAUTH_CLIENT_SECRET", Type: cfgPassword, Label: "OAuth2 Secret", Desc: "OAuth2 client secret from Tailscale admin"},
		},
	},
	{
		Title: "VAULT",
		Fields: []cfgFieldDef{
			{Key: "ADDON_VAULT", Type: cfgBool, Label: "Enable Vault", Desc: "HashiCorp Vault secret management + KMS"},
			{Key: "VAULT_HA_REPLICAS", Type: cfgString, Label: "HA replicas", Desc: "1 = standalone, 3 = HA Raft cluster"},
			{Key: "VAULT_STORAGE", Type: cfgString, Label: "Storage size", Desc: "PVC size for Raft data (e.g. 5Gi)"},
		},
	},
	{
		Title: "EXTERNAL SECRETS",
		Fields: []cfgFieldDef{
			{Key: "ADDON_EXTERNAL_SECRETS", Type: cfgBool, Label: "Enable External-Secrets", Desc: "External-Secrets Operator — syncs Vault secrets into K8s"},
		},
	},
	{
		Title: "HARBOR",
		Fields: []cfgFieldDef{
			{Key: "ADDON_HARBOR", Type: cfgBool, Label: "Enable Harbor", Desc: "Private container registry"},
			{Key: "HARBOR_ADMIN_PASSWORD", Type: cfgPassword, Label: "Admin password", Desc: "auto-generated if empty"},
			{Key: "HARBOR_DOMAIN", Type: cfgString, Label: "Domain", Desc: "default: harbor.<CLOUDFLARE_DOMAIN>"},
			{Key: "HARBOR_STORAGE", Type: cfgString, Label: "Registry storage", Desc: "PVC size for container images"},
			{Key: "HARBOR_STORAGE_CLASS", Type: cfgString, Label: "Storage class", Desc: "StorageClass for Harbor PVCs"},
		},
	},
	{
		Title: "APP BACKUP",
		Fields: []cfgFieldDef{
			{Key: "APP_BACKUP_TARGET", Type: cfgSelect, Label: "Where to", Desc: "disk = a disk in a Proxmox server; nfs = a NAS; sftp = any server with SSH; s3 = a storage on the internet. Applied with: app-backup setup", Options: []string{"", "disk", "nfs", "sftp", "s3"}},
			{Key: "APP_BACKUP_ADDRESS", Type: cfgString, Label: "Address", Desc: "disk: /mnt/usb or pve2:/mnt/usb; nfs: 192.168.1.5:/volume1/backup; sftp: user@host:/path; s3: https://host/bucket"},
			{Key: "APP_BACKUP_S3_ACCESS_KEY", Type: cfgString, Label: "S3 access key", Desc: "S3 access key ID"},
			{Key: "APP_BACKUP_S3_SECRET_KEY", Type: cfgPassword, Label: "S3 secret key", Desc: "S3 secret access key"},
			{Key: "APP_BACKUP_S3_REGION", Type: cfgString, Label: "S3 region", Desc: "Only if your provider asks for one"},
			{Key: "APP_BACKUP_SCHEDULE", Type: cfgString, Label: "When", Desc: "cron expression (default: 30 2 * * *, every night at 02:30)"},
			{Key: "APP_BACKUP_KEEP", Type: cfgString, Label: "How many to keep", Desc: "days, weeks and months (default: 7 4 6)"},
			{Key: "APP_BACKUP_SKIP", Type: cfgString, Label: "Leave out", Desc: "Apps that are not backed up, separated by commas"},
			{Key: "APP_BACKUP_PASSWORD", Type: cfgPassword, Label: "Password", Desc: "Generated. Without it nobody can read the backups: keep a copy of it somewhere else"},
			{Key: "APP_BACKUP_SSH_KEY", Type: cfgPassword, Label: "SSH key", Desc: "Generated, for disk and sftp"},
			{Key: "APP_BACKUP_IMAGE", Type: cfgString, Label: "Image", Desc: "empty = the one of proxkube"},
		},
	},
	{
		Title: "VELERO",
		Fields: []cfgFieldDef{
			{Key: "ADDON_VELERO", Type: cfgBool, Label: "Enable Velero", Desc: "Cluster state + PVC backup"},
			{Key: "VELERO_BACKEND", Type: cfgSelect, Label: "Backend", Desc: "Storage backend", Options: []string{"s3", "pbs"}},
			{Key: "VELERO_S3_URL", Type: cfgString, Label: "S3 URL", Desc: "empty = AWS S3; or MinIO endpoint e.g. http://192.168.1.30:9000"},
			{Key: "VELERO_S3_BUCKET", Type: cfgString, Label: "S3 Bucket", Desc: "Bucket name for backup storage"},
			{Key: "VELERO_S3_REGION", Type: cfgString, Label: "S3 Region", Desc: "AWS region or arbitrary string for MinIO"},
			{Key: "VELERO_S3_ACCESS_KEY", Type: cfgString, Label: "S3 Access Key", Desc: "S3 access key ID"},
			{Key: "VELERO_S3_SECRET_KEY", Type: cfgPassword, Label: "S3 Secret Key", Desc: "S3 secret access key"},
			{Key: "VELERO_PBS_SIZE", Type: cfgString, Label: "PBS PVC size", Desc: "PV/PVC size for PBS mount (e.g. 100Gi)"},
			{Key: "VELERO_PBS_NFS_SERVER", Type: cfgString, Label: "PBS NFS server", Desc: "Proxmox host IP (auto-set in pbs mode)"},
			{Key: "VELERO_PBS_NFS_PATH", Type: cfgString, Label: "PBS NFS path", Desc: "NFS export path"},
		},
	},
	{
		Title: "VAULTWARDEN",
		Fields: []cfgFieldDef{
			{Key: "ADDON_VAULTWARDEN", Type: cfgBool, Label: "Enable Vaultwarden", Desc: "Bitwarden-compatible self-hosted password manager"},
			{Key: "VAULTWARDEN_DOMAIN", Type: cfgString, Label: "Domain", Desc: "default: vaultwarden.<CLOUDFLARE_DOMAIN>"},
			{Key: "VAULTWARDEN_VERSION", Type: cfgString, Label: "Version", Desc: "Empty = the version proxkube was tested with"},
			{Key: "VAULTWARDEN_ADMIN_TOKEN", Type: cfgPassword, Label: "Admin token", Desc: "auto-generated if empty"},
			{Key: "VAULTWARDEN_SIGNUPS_ALLOWED", Type: cfgBool, Label: "Open registration", Desc: "Anybody who finds the address can make an account. Off: invite people under /admin"},
			{Key: "VAULTWARDEN_STORAGE", Type: cfgString, Label: "Storage size", Desc: "PVC size for data"},
			{Key: "VAULTWARDEN_STORAGE_CLASS", Type: cfgString, Label: "Storage class", Desc: "StorageClass for Vaultwarden PVC"},
		},
	},
	{
		Title: "PROXKUBE MOBILE",
		Fields: []cfgFieldDef{
			{Key: "ADDON_MOBILE", Type: cfgBool, Label: "Enable iPhone app", Desc: "Web app for the home screen: cluster and Proxmox status with notifications"},
			{Key: "MOBILE_ACCESS", Type: cfgString, Label: "Access", Desc: "tailscale (default, only inside your tailnet) or domain (app.<domain> behind Authentik)"},
			{Key: "MOBILE_HOSTNAME", Type: cfgString, Label: "Tailnet name", Desc: "default: proxkube → https://proxkube.<tailnet>.ts.net"},
			{Key: "MOBILE_ACTIONS", Type: cfgBool, Label: "Allow actions", Desc: "Restart apps and create VM snapshots from the phone (default: read-only)"},
		},
	},
	{
		Title: "UPTIME KUMA",
		Fields: []cfgFieldDef{
			{Key: "ADDON_UPTIME_KUMA", Type: cfgBool, Label: "Enable Uptime Kuma", Desc: "Self-hosted uptime / status monitoring"},
			{Key: "UPTIME_KUMA_ADMIN_USER", Type: cfgString, Label: "Admin user", Desc: "Login for the automatic setup/monitor sync (default: admin)"},
			{Key: "UPTIME_KUMA_ADMIN_PASS", Type: cfgPassword, Label: "Admin password", Desc: "auto-generated if empty; set it if you created the account in the web UI yourself"},
			{Key: "UPTIME_KUMA_VERSION", Type: cfgString, Label: "Version", Desc: "Image tag — empty = 2-slim (no Chromium/embedded MariaDB); 2 = full image"},
			{Key: "UPTIME_KUMA_STORAGE", Type: cfgString, Label: "Storage size", Desc: "PVC size for monitor data"},
			{Key: "UPTIME_KUMA_STORAGE_CLASS", Type: cfgString, Label: "Storage class", Desc: "StorageClass for Uptime Kuma PVC"},
		},
	},
	{
		Title: "CLUSTER TOOLS",
		Fields: []cfgFieldDef{
			{Key: "ADDON_METRICS_SERVER", Type: cfgBool, Label: "Enable Metrics Server", Desc: "Required for kubectl top and HPA"},
			{Key: "ADDON_HEADLAMP", Type: cfgBool, Label: "Enable Headlamp", Desc: "Kubernetes web UI with token login"},
			{Key: "ADDON_KYVERNO", Type: cfgBool, Label: "Enable Kyverno", Desc: "Policy engine — audit + enforce best-practice policies"},
		},
	},
	{
		Title: "SECURITY BASELINE",
		Fields: []cfgFieldDef{
			{Key: "SECURITY_PROFILE", Type: cfgSelect, Label: "Profile", Desc: "hardened = Secrets encrypted in etcd, audit log, Pod Security everywhere, strict SSH and kernel settings. Decided at the installation", Options: []string{"standard", "hardened"}},
			{Key: "SECRETS_ENCRYPTION_KEY", Type: cfgPassword, Label: "Key for the Secrets", Desc: "Created by the template. Never change it for a running cluster, and keep a copy: a cluster backup needs it"},
			{Key: "NETWORK_POLICIES_ENABLED", Type: cfgBool, Label: "Default-deny NetworkPolicies", Desc: "Apply default-deny-ingress + DNS/same-ns/traefik/prom allow policies per app namespace (default: true)"},
			{Key: "NETWORK_POLICIES_STRICT_EGRESS", Type: cfgBool, Label: "Strict egress (advanced)", Desc: "Also deny egress by default — requires per-app egress rules, may break pulls/APIs"},
			{Key: "KYVERNO_RESTRICT_PRIVILEGED_NS", Type: cfgBool, Label: "Restrict privileged namespaces", Desc: "Kyverno audits any new PSA=privileged namespace outside the known allowlist"},
			{Key: "FALCO_RESPONSE_MODE", Type: cfgSelect, Label: "Falco response engine", Desc: "off = detect only; annotate = tag offending pod; kill = delete offending pod (homelab-risky)", Options: []string{"off", "annotate", "kill"}},
		},
	},
}

// knownKeys returns a set of all keys defined in the schema for O(1) lookup.
func knownKeys() map[string]bool {
	m := map[string]bool{}
	for _, g := range configGroups {
		for _, f := range g.Fields {
			m[f.Key] = true
		}
	}
	return m
}
