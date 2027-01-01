package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	addonpkg "github.com/MarcelSchindel/proxkube/internal/addon"
	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/ha"
	"github.com/MarcelSchindel/proxkube/internal/hostsetup"
	installpkg "github.com/MarcelSchindel/proxkube/internal/install"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// production.go – one template for a cluster that is meant to be relied on:
// hardened, without a single server it depends on when there are three, with
// policies, detection, monitoring and backups.
//
//	production plan     what would be written, and what is still missing
//	production setup    write it into the configuration (before the installation)
//	production up       install the cluster and everything that belongs to it.
//	                    What is there already is skipped, so it can be repeated

const productionUsage = `usage:
  proxkube production plan [--json]
  proxkube production setup [--first-ip <address>] [--domain k8s.example.net]
                            the Cloudflare token for the domain comes from CLOUDFLARE_API_TOKEN
  proxkube production up`

// productionPlan is what the template does with one configuration.
type productionPlan struct {
	Installed bool        `json:"installed"`          // too late, this is decided at the installation
	Saved     bool        `json:"saved"`              // the configuration uses the template
	HA        bool        `json:"ha"`                 // survives the loss of a server
	Addresses int         `json:"addresses"`          // free ones in a row that are needed, 0: none
	FirstIP   string      `json:"firstIP,omitempty"`  // a suggestion for the first of them
	Values    [][2]string `json:"values"`             // for the configuration
	Missing   []string    `json:"missing,omitempty"`  // works without, but is not ready for production
	Problems  []string    `json:"problems,omitempty"` // does not work
}

func runProductionCLI(cfg runtimeConfig, cfgPath string, args []string) error {
	rest := collectCommandArgs(args, "production")
	sub := ""
	if len(rest) > 0 {
		sub = rest[0]
	}
	switch sub {
	case "plan":
		p, err := gatherProduction(cfg, cfgPath, flagString(rest, "--first-ip"))
		if err != nil {
			return err
		}
		if hasFlag(rest, "--json") {
			b, err := json.MarshalIndent(p, "", "  ")
			fmt.Println(string(b))
			return err
		}
		printProduction(p)
		return nil
	case "setup":
		if d := flagString(rest, "--domain"); d != "" {
			token := firstNonEmpty(os.Getenv("CLOUDFLARE_API_TOKEN"), cfg.EnvString("CLOUDFLARE_API_TOKEN"))
			zones, err := cloudflareZones(context.Background(), token)
			if err != nil {
				return err
			}
			if cfg, err = writeDomain(cfgPath, strings.ToLower(d), token, zones); err != nil {
				return err
			}
			fmt.Println("✓ The apps get addresses under " + d)
		}
		return setupProduction(cfg, cfgPath, flagString(rest, "--first-ip"))
	case "up":
		return productionUp(cfg, cfgPath)
	}
	return errors.New(productionUsage)
}

// writeDomain saves the domain with the zone it belongs to.
func writeDomain(path, domain, token string, zones []string) (runtimeConfig, error) {
	if path == "" {
		path = core.DefaultConfigPath()
	}
	zone := ""
	for _, z := range zones {
		if (domain == z || strings.HasSuffix(domain, "."+z)) && len(z) > len(zone) {
			zone = z
		}
	}
	if zone == "" {
		return runtimeConfig{}, fmt.Errorf("%s does not belong to a domain this token sees (%s)", domain, strings.Join(zones, ", "))
	}
	if err := core.SetConfigValues(path, map[string]string{"CLOUDFLARE_API_TOKEN": token, "CLOUDFLARE_ZONE": zone, "CLOUDFLARE_DOMAIN": domain}); err != nil {
		return runtimeConfig{}, err
	}
	return core.Load(path)
}

func gatherProduction(cfg runtimeConfig, cfgPath, first string) (productionPlan, error) {
	d, err := haDiscover(cfg)
	if err != nil {
		return productionPlan{}, err
	}
	var f hostsetup.Facts
	if out, err := pveSSH(cfg, hostsetup.Script); err == nil {
		f, _ = hostsetup.Parse(out) // only for the suggestion of addresses
	}
	return finishedOnly(planProduction(cfg, d, f.FreeIP, first), cfgPath), nil
}

// finishedOnly corrects the plan while an installation runs or was cut off: its
// VMs are not a cluster yet, and the next start replaces them.
func finishedOnly(p productionPlan, cfgPath string) productionPlan {
	if cfgPath == "" {
		cfgPath = core.DefaultConfigPath()
	}
	if installpkg.ReadState(installerStatePath(cfgPath)).Building != "" {
		p.Installed = false
	}
	return p
}

// Sizes that are tried for the workers, the first one that fits is taken.
var productionWorkerMiB = []int{8192, 6144, 4096}

const productionCPMiB, productionLBMiB = 4096, 1024

func planProduction(cfg runtimeConfig, d ha.Discovery, freeIP func(int) string, first string) productionPlan {
	p := productionPlan{Saved: installpkg.Hardened(cfg)}
	names := map[string]bool{}
	for _, m := range membersFromPlan(cfg) {
		names[m.Name] = true
	}
	p.Installed = slices.ContainsFunc(d.Guests, func(g ha.Guest) bool { return names[g.Name] })
	set := func(k, v string) { p.Values = append(p.Values, [2]string{k, v}) }

	// what protects every cluster, of any size
	set("SECURITY_PROFILE", "hardened")
	set("CNI_PLUGIN", "cilium") // enforces network policies
	set("CILIUM_ENCRYPTION", "true")
	set("NETWORK_POLICIES_ENABLED", "true")
	set("KYVERNO_RESTRICT_PRIVILEGED_NS", "true")
	set("FALCO_RESPONSE_MODE", "annotate")
	for _, a := range []string{"METRICS_SERVER", "TRAEFIK", "KYVERNO", "FALCO", "MONITORING"} {
		set("ADDON_"+a, "true")
	}
	if cfg.EnvString("CLOUDFLARE_API_TOKEN") != "" && clusterDomain(cfg) != "" {
		set("ADDON_CERT_MANAGER", "true")
		set("ADDON_EXTERNAL_DNS", "true") // without it nobody finds the addresses
		set("ADDON_AUTHENTIK", "true")
	} else {
		p.Missing = append(p.Missing, "No domain: no certificates and no single sign-on. Settings → Domain at Cloudflare")
	}
	if cfg.EnvString("APP_BACKUP_TARGET") == "" {
		p.Missing = append(p.Missing, "No target for the backup of the apps. Backups → App backup, as soon as the cluster runs")
	}

	online := 0
	for _, n := range d.Nodes {
		if n.Online {
			online++
		}
	}
	switch {
	case cfg.CPCount+len(cfg.ExternalCPIPs()) >= 3 && cfg.LBEnabled: // somebody has planned this already
		p.HA = true
		if cfg.WorkerCount > 1 { // or the data would be gone with its server
			set("ADDON_LONGHORN", "true")
			set("LONGHORN_REPLICA_COUNT", strconv.Itoa(min(3, cfg.WorkerCount)))
			set("ADDON_LOCAL_PATH", "false")
		}
	case online >= 3:
		p.spread(cfg, d, freeIP, first)
	case online == 2:
		p.Missing = append(p.Missing, "Two servers: the third vote is missing. When one fails, the cluster may stop. Plan it with “Spread over several servers” and a small third device")
	default:
		p.Missing = append(p.Missing, "One server: when it fails, everything is down until it runs again")
	}
	return p
}

// spread puts three control planes, two load balancers and the workers onto
// different servers, all in one block of addresses.
func (p *productionPlan) spread(cfg runtimeConfig, d ha.Discovery, freeIP func(int) string, first string) {
	workers := max(cfg.WorkerCount, 3)
	var place ha.Placement
	mem := 0
	for _, mem = range productionWorkerMiB {
		place = ha.Place(d, ha.PlanOptions{Workers: workers, CPMemMiB: productionCPMiB, WorkerMemMiB: mem, LBMemMiB: productionLBMiB, LBCount: 2})
		if len(place.Problems) == 0 {
			break
		}
	}
	p.Problems = append(p.Problems, place.Problems...)
	p.HA, p.Addresses = len(place.Problems) == 0, 3+3+workers
	if p.FirstIP = first; first == "" && freeIP != nil {
		p.FirstIP = freeIP(p.Addresses)
	}
	set := func(k, v string) { p.Values = append(p.Values, [2]string{k, v}) }
	set("PROXMOX_NODES", strings.Join(pveVotes(d), ","))
	set("CP_COUNT", "3")
	set("CP_MEMORY", strconv.Itoa(max(cfg.CPMemory, productionCPMiB)))
	set("CP_PVE_NODES", strings.Join(place.CPNodes, ","))
	set("WORKER_COUNT", strconv.Itoa(workers))
	set("WORKER_MEMORY", strconv.Itoa(mem))
	set("WORKER_PVE_NODES", strings.Join(place.WorkerNodes, ","))
	set("LB_ENABLED", "true")
	set("LB_COUNT", "2")
	set("LB_MEMORY", strconv.Itoa(productionLBMiB))
	set("LB_PVE_NODES", strings.Join(place.LBNodes, ","))
	set("ADDON_LONGHORN", "true")
	set("LONGHORN_REPLICA_COUNT", "3")
	set("ADDON_LOCAL_PATH", "false")
	if a, err := netip.ParseAddr(p.FirstIP); err == nil && a.Is4() {
		for i, k := range []string{"LB_VIP", "LB_IP", "LB2_IP", "CP_IP_START", "WORKER_IP_START"} {
			if k == "WORKER_IP_START" {
				i = 6 // after three control planes
			}
			set(k, core.IncrementIPv4(a.String(), i))
		}
	} else {
		p.FirstIP = ""
	}
}

func printProduction(p productionPlan) {
	if p.Installed {
		fmt.Println("This cluster is installed already. Encryption, network and the number of control planes are decided at the installation.")
	}
	for _, v := range p.Values {
		fmt.Printf("  %s=%s\n", v[0], v[1])
	}
	if p.Addresses > 0 && p.FirstIP == "" {
		fmt.Printf("  ! Needs %d free addresses in a row: --first-ip <address>\n", p.Addresses)
	}
	for _, m := range p.Problems {
		fmt.Println("  ✗ " + m)
	}
	for _, m := range p.Missing {
		fmt.Println("  ! " + m)
	}
}

func setupProduction(cfg runtimeConfig, cfgPath, first string) error {
	p, err := gatherProduction(cfg, cfgPath, first)
	if err != nil {
		return err
	}
	if p.Installed && p.Saved {
		fmt.Println("✓ The cluster uses the template already")
		return nil
	}
	printProduction(p)
	return writeProduction(cfg, cfgPath, p)
}

func writeProduction(cfg runtimeConfig, cfgPath string, p productionPlan) error {
	switch {
	case p.Installed:
		return errors.New("nothing was changed: the template is for a new cluster")
	case len(p.Problems) > 0:
		return errors.New("nothing was changed, the cluster does not fit: " + strings.Join(p.Problems, " "))
	case p.Addresses > 0 && p.FirstIP == "":
		return fmt.Errorf("nothing was changed: please give the first of %d free addresses with --first-ip", p.Addresses)
	}
	values := map[string]string{}
	for _, v := range p.Values {
		values[v[0]] = v[1]
	}
	if cfg.EnvString(installpkg.EncryptionKey) == "" {
		values[installpkg.EncryptionKey] = installpkg.NewEncryptionKey()
	}
	path := cfgPath
	if path == "" {
		path = core.DefaultConfigPath()
	}
	if err := core.SetConfigValues(path, values); err != nil {
		return err
	}
	fmt.Println("✓ Written to " + path)
	fmt.Println("  The key for the Secrets is in it too (" + installpkg.EncryptionKey + "). Keep a copy: without it a cluster backup cannot be used on new servers.")
	return nil
}

// productionOrder is what other add-ons need first.
var productionOrder = []string{"local-path", "longhorn", "metrics-server", "metallb", "cert-manager", "external-dns", "traefik", "kyverno", "monitoring", "falco"}

// enabledAddons are the ones of the configuration, in the order to install them.
func enabledAddons(cfg runtimeConfig) []string {
	on := func(name string) bool {
		return envBool(cfg, "ADDON_"+strings.ReplaceAll(strings.ToUpper(name), "-", "_"), false)
	}
	var out []string
	for _, n := range productionOrder {
		if on(n) {
			out = append(out, n)
		}
	}
	for _, d := range addonpkg.Registry {
		if on(d.Name) && !slices.Contains(out, d.Name) {
			out = append(out, d.Name)
		}
	}
	return out
}

func clusterAnswers(cfg runtimeConfig) bool {
	client, err := newKubernetesClient(cfg)
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	nodes, err := client.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	return err == nil && len(nodes.Items) > 0
}

func productionUp(cfg runtimeConfig, cfgPath string) error {
	if !installpkg.Hardened(cfg) {
		return errors.New("the configuration does not use the template yet: proxkube production setup")
	}
	if clusterAnswers(cfg) {
		fmt.Println("✓ The cluster runs already")
	} else if err := runInstallNative(cfg, cfgPath, installOptions{}); err != nil {
		return err
	}
	var failed []string
	try := func(what string, do func() error) {
		fmt.Println("→ " + what)
		if err := do(); err != nil {
			fmt.Printf("✗ %s: %v\n", what, err)
			failed = append(failed, what)
		}
	}
	unfinished := unfinishedAddons(cfg)
	for _, a := range enabledAddons(cfg) {
		if isAddonInstalled(cfg, a) && !unfinished[a] {
			fmt.Println("✓ " + a + " is there already")
			continue
		}
		try("Install "+a, func() error {
			err := runAddonInstall(cfg, a, true)
			noteUnfinished(cfg, a, err != nil)
			return err
		})
	}
	try("Back up the cluster every night", func() error {
		return runBackupScheduleCLI(cfg, []string{"enable-etcd", "--schedule", "0 3 * * *", "--keep", "14"})
	})
	if cfg.EnvString("APP_BACKUP_TARGET") != "" {
		try("Back up the apps every night", func() error { return setupAppBackup(context.Background(), cfg, cfgPath, nil) })
	}
	if runtime.GOOS != "windows" { // the Windows app has its own schedule
		try("Maintenance every Sunday", func() error { return productionMaintenance(cfg, cfgPath) })
	}
	try("Check the security", func() error { return runSecurityOverview(cfg) })
	if len(failed) > 0 {
		return fmt.Errorf("not done: %s. Run it again, what is there already is skipped", strings.Join(failed, ", "))
	}
	fmt.Println("✓ The cluster is set up")
	return nil
}

func productionMaintenance(cfg runtimeConfig, cfgPath string) error {
	if p, err := readMaintenancePlan(cfg); err == nil && p.On {
		return nil // somebody has chosen a day
	}
	return setMaintenance(cfg, cfgPath, &maintenancePlan{On: true, Day: 0, Hour: 4})
}
