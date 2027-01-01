package manifest

// Manifest name constants — use these instead of raw strings to avoid typos.
const (
	AlertmanagerSecret = "alertmanager/secret.yaml"

	CertManagerCFToken    = "cert-manager/cloudflare-api-token-secret.yaml"
	CertManagerHTTP01     = "cert-manager/cluster-issuer-http01.yaml"
	CertManagerDNS01      = "cert-manager/cluster-issuers-dns01.yaml"
	CertManagerTLSStore   = "cert-manager/traefik-tlsstore-default.yaml"
	CertManagerWildcard   = "cert-manager/wildcard-certificate.yaml"
	CertManagerTLSRestore = "cert-manager/wildcard-tls-restore-secret.yaml"

	CalicoInstallation = "cni/calico-installation.yaml"

	ExternalDNSCFToken = "external-dns/cloudflare-api-token-secret.yaml"

	FalcoResponder = "falco/responder.yaml"

	ExternalSecretsStore = "external-secrets/clustersecretstore.yaml"

	HeadlampIngress     = "headlamp/ingress.yaml"
	HeadlampRBAC        = "headlamp/rbac.yaml"
	HeadlampTokenSecret = "headlamp/token-secret.yaml"

	SimpleIngress = "ingress/addon-ingress.yaml"

	KyvernoPolicies             = "kyverno/validating-policies.yaml"
	KyvernoRestrictPrivilegedNS = "kyverno/restrict-privileged-namespaces.yaml"

	MetallbPool = "metallb/ipaddresspool.yaml"

	AllowArgocdIngress        = "network-policies/allow-argocd-ingress.yaml"
	AllowDNSEgress            = "network-policies/allow-dns-egress.yaml"
	AllowKubeAPIEgress        = "network-policies/allow-kube-api-egress.yaml"
	AllowPrometheusScrape     = "network-policies/allow-prometheus-scrape.yaml"
	AllowSameNamespace        = "network-policies/allow-same-namespace.yaml"
	AllowTraefikIngress       = "network-policies/allow-traefik-ingress.yaml"
	AllowTraefikBackendEgress = "network-policies/allow-traefik-backend-egress.yaml"
	AllowExternalToTraefik    = "network-policies/allow-external-to-traefik.yaml"
	DefaultDenyAll            = "network-policies/default-deny-all.yaml"
	DefaultDenyIngress        = "network-policies/default-deny-ingress.yaml"

	MobileStack            = "mobile/stack.yaml"
	MobileTailscaleIngress = "mobile/tailscale-ingress.yaml"

	RenovateCronJob = "renovate/cronjob.yaml"

	TraefikAdminAuth = "traefik/admin-auth-middleware.yaml"
	TraefikDashboard = "traefik/dashboard-ingressroute.yaml"
	TraefikGateway   = "traefik/gateway-class.yaml"

	ArgocdCMPatch = "argocd/argocd-cm-ingress-health-mergepatch.yaml"

	AuthentikForwardAuth = "authentik/forward-auth-middleware.yaml"

	HubbleUIIngress = "hubble-ui/ingress.yaml"

	LonghornIngress = "longhorn/ingress.yaml"

	UptimeKumaStack  = "uptime-kuma/stack.yaml"
	LocalPathStorage = "local-path/local-path-storage.yaml"

	VaultwardenDeploy  = "vaultwarden/deployment-service.yaml"
	VaultwardenIngress = "vaultwarden/ingress.yaml"
	VaultwardenPVC     = "vaultwarden/pvc.yaml"

	VeleroMinio  = "velero/minio.yaml"
	VeleroPBSPVC = "velero/pbs-pv-pvc.yaml"
)

// ── Typed vars structs ────────────────────────────────────────────────────────

// AlertmanagerVars renders alertmanager/secret.yaml.
// GlobalBlock is the full global: section (with trailing newline) or "".
// ReceiversBlock is the extra config lines for the default receiver (indented 6 spaces) or "".
type AlertmanagerVars struct {
	GlobalBlock    string
	ReceiversBlock string
}

// CloudflareTokenVars renders cert-manager/cloudflare-api-token-secret.yaml
// and external-dns/cloudflare-api-token-secret.yaml.
type CloudflareTokenVars struct {
	CloudflareAPIToken string `manifest:"required"`
}

// FalcoResponderVars renders falco/responder.yaml.
// ResponseMode is one of: "annotate", "kill".
type FalcoResponderVars struct {
	ResponseMode string `manifest:"required"`
}

// CertManagerHTTP01Vars renders cert-manager/cluster-issuer-http01.yaml.
type CertManagerHTTP01Vars struct {
	ACMEEmail string `manifest:"required"`
}

// CertManagerDNS01Vars renders cert-manager/cluster-issuers-dns01.yaml.
type CertManagerDNS01Vars struct {
	CloudflareEmail  string // optional, Let's Encrypt does not need one
	CloudflareDomain string `manifest:"required"`
}

// WildcardCertVars renders cert-manager/wildcard-certificate.yaml.
type WildcardCertVars struct {
	CloudflareDomain string `manifest:"required"`
	DomainDashed     string `manifest:"required"`
}

// VaultwardenVersion is installed unless VAULTWARDEN_VERSION says otherwise.
const VaultwardenVersion = "1.38.0"

// TLSRestoreVars renders cert-manager/wildcard-tls-restore-secret.yaml.
// The ownership annotations (cert-manager.io/*) and fao label are required:
// without them, cert-manager treats the restored Secret as foreign and issues
// a fresh cert anyway — burning the LE 5-duplicates/168h rate limit.
type TLSRestoreVars struct {
	TLSCrt       string `manifest:"required"`
	TLSKey       string `manifest:"required"`
	DomainDashed string `manifest:"required"`
	CommonName   string `manifest:"required"`
	AltNames     string `manifest:"required"`
}

// CalicoVars renders cni/calico-installation.yaml.
type CalicoVars struct {
	PodCIDR string `manifest:"required"`
}

// ClusterSecretStoreVars renders external-secrets/clustersecretstore.yaml.
type ClusterSecretStoreVars struct {
	APIVersion string `manifest:"required"`
}

// HeadlampIngressVars renders headlamp/ingress.yaml.
// Annotation fields hold pre-formatted YAML annotation lines (with indentation
// and trailing newline) or "" to omit them.
type HeadlampIngressVars struct {
	Domain           string `manifest:"required"`
	IngressClassName string `manifest:"required"`
	IssuerAnnotation string
	EDNSAnnotation   string
	TLSSection       string
}

// IngressVars renders ingress/addon-ingress.yaml (SimpleIngress) and
// longhorn/ingress.yaml. Annotation fields hold pre-formatted YAML lines or "".
type IngressVars struct {
	Name             string `manifest:"required"`
	Namespace        string `manifest:"required"`
	FQDN             string `manifest:"required"`
	ServiceName      string `manifest:"required"`
	ServicePort      int    `manifest:"required"`
	IngressClassName string `manifest:"required"`
	IssuerAnnotation string
	EDNSAnnotation   string
	AuthAnnotation   string
	TLSSection       string
}

// MobileVars renders mobile/stack.yaml.
type MobileVars struct {
	Image      string `manifest:"required"`
	Actions    bool
	ConfigHash string `manifest:"required"`
}

// MobileTailscaleIngressVars renders mobile/tailscale-ingress.yaml.
type MobileTailscaleIngressVars struct {
	Hostname string `manifest:"required"`
	Tag      string
}

// MetallbVars renders metallb/ipaddresspool.yaml.
type MetallbVars struct {
	IPRange string `manifest:"required"`
}

// RenovateVars renders renovate/cronjob.yaml.
type RenovateVars struct {
	Schedule string `manifest:"required"`
}

// TraefikDashboardVars renders traefik/dashboard-ingressroute.yaml.
type TraefikDashboardVars struct {
	FQDN           string `manifest:"required"`
	EDNSAnnotation string
}

// LocalPathVars renders local-path/local-path-storage.yaml.
type LocalPathVars struct {
	// DefaultClassAnnotation is either empty or the "annotations:" block that
	// marks the StorageClass as cluster default.
	DefaultClassAnnotation string
}

// UptimeKumaVars renders uptime-kuma/stack.yaml.
type UptimeKumaVars struct {
	Storage          string `manifest:"required"`
	Version          string `manifest:"required"`
	StorageClassLine string
}

// VaultwardenDeployVars renders vaultwarden/deployment-service.yaml.
type VaultwardenDeployVars struct {
	Version        string `manifest:"required"`
	DomainEnvBlock string
}

// VaultwardenIngressVars renders vaultwarden/ingress.yaml.
type VaultwardenIngressVars struct {
	Domain           string `manifest:"required"`
	IngressClassName string `manifest:"required"`
	IssuerAnnotation string
	EDNSAnnotation   string
	TLSSection       string
}

// VaultwardenPVCVars renders vaultwarden/pvc.yaml.
type VaultwardenPVCVars struct {
	Storage          string `manifest:"required"`
	StorageClassLine string
}

// MinioVars renders velero/minio.yaml.
type MinioVars struct {
	Bucket string
}

// VeleroPBSVars renders velero/pbs-pv-pvc.yaml.
type VeleroPBSVars struct {
	Size      string `manifest:"required"`
	NFSServer string `manifest:"required"`
	NFSPath   string `manifest:"required"`
}
