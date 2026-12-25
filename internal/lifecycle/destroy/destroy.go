// Package destroy contains all logic for tearing down a proxkube cluster:
// VM deletion, local file cleanup, SSH key removal, and third-party service
// cleanup (Cloudflare DNS, Tailscale devices).
package destroy

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/MarcelSchindel/proxkube/internal/cluster"
	"github.com/MarcelSchindel/proxkube/internal/core"
	installpkg "github.com/MarcelSchindel/proxkube/internal/install"
	k8shelpers "github.com/MarcelSchindel/proxkube/internal/k8s"
	"github.com/MarcelSchindel/proxkube/internal/proxmox"
	sshpkg "github.com/MarcelSchindel/proxkube/internal/ssh"
)

// DestroyVM describes one VM to be removed during cluster teardown.
type DestroyVM struct {
	VMID int
	Name string
	Node string
}

// CandidatePveNodes returns the ordered list of Proxmox nodes to try for VM
// operations. The preferred node comes first, followed by the config defaults.
func CandidatePveNodes(cfg core.Config, preferred string, extra ...string) []string {
	out := make([]string, 0, 4)
	add := func(n string) {
		n = strings.TrimSpace(n)
		if n == "" || slices.Contains(out, n) {
			return
		}
		out = append(out, n)
	}
	add(preferred)
	add(cfg.ProxmoxNode)
	for _, list := range append([]string{cfg.ProxmoxNodes}, extra...) {
		for _, n := range strings.Split(list, ",") {
			add(n)
		}
	}
	return out
}

// VMPlan returns the ordered list of VMs that should be removed for cfg.
func VMPlan(cfg core.Config, newClient func(core.Config) (proxmox.Client, error)) []DestroyVM {
	expected := map[int]DestroyVM{}
	vmPlanFromConfig(cfg, expected)
	vmPlanOverlayLive(cfg, expected, newClient)

	plan := make([]DestroyVM, 0, len(expected))
	for _, v := range expected {
		plan = append(plan, v)
	}
	slices.SortFunc(plan, func(a, b DestroyVM) int { return a.VMID - b.VMID })
	return plan
}

// vmPlanFromConfig populates expected with VMs derived from config fields.
func vmPlanFromConfig(cfg core.Config, expected map[int]DestroyVM) {
	for _, p := range installpkg.BuildVMPlan(cfg) {
		expected[p.VMID] = DestroyVM{VMID: p.VMID, Name: p.Name, Node: p.Node}
	}
}

// vmPlanOverlayLive overlays VMs found live in Proxmox that match the
// cluster prefix — catches workers/CPs added post-install not in .env.
func vmPlanOverlayLive(cfg core.Config, expected map[int]DestroyVM, newClient func(core.Config) (proxmox.Client, error)) {
	if cfg.ProxmoxTokenID == "" || cfg.ProxmoxTokenSecret == "" {
		return
	}
	pc, err := newClient(cfg)
	if err != nil {
		return
	}
	cpPrefix := cfg.ClusterName + "-cp-"
	workerPrefix := cfg.ClusterName + "-worker-"
	for _, node := range CandidatePveNodes(cfg, cfg.ProxmoxNode, cfg.CPPveNodes, cfg.WorkerPveNodes, cfg.LBPveNodes) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		vms, err := pc.ListQemuVMs(ctx, node)
		cancel()
		if err != nil {
			continue
		}
		for _, vm := range vms {
			name := strings.TrimSpace(vm.Name)
			if !cluster.IsLBName(cfg.ClusterName, name) && !strings.HasPrefix(name, cpPrefix) && !strings.HasPrefix(name, workerPrefix) {
				continue
			}
			expected[vm.VMID] = DestroyVM{VMID: vm.VMID, Name: name, Node: node}
		}
	}
}

// DestroyVMByID stops and deletes the VM identified by vmid on the best
// matching node. onEvent is called with a human-readable status line on
// success or fallback. Returns nil if the VM is already gone.
func DestroyVMByID(cfg core.Config, pc proxmox.Client, vmid int, preferredNode string, onEvent func(string)) error {
	nodes := CandidatePveNodes(cfg, preferredNode)
	var lastErr error
	for _, node := range nodes {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err := pc.StopVM(ctx, node, vmid)
		cancel()
		_ = err // StopVM error is non-fatal; DeleteVM below will surface the real problem
		WaitVMStopped(pc, node, vmid)
		ctx, cancel = context.WithTimeout(context.Background(), 30*time.Second)
		err = pc.DeleteVM(ctx, node, vmid)
		cancel()
		if err == nil {
			onEvent(fmt.Sprintf("  - removed VMID %d on node %s", vmid, node))
			return nil
		}
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "does not exist") || strings.Contains(msg, "not found") || strings.Contains(msg, "500 vm") || strings.Contains(msg, "configuration file") {
			lastErr = err
			continue
		}
		// Fallback for stubborn/locked VMs: force-stop and destroy via qm CLI.
		ok, ferr := destroyVMQMFallback(cfg, vmid, node, err, onEvent)
		if ok {
			return nil
		}
		lastErr = ferr
		continue
	}
	if lastErr == nil {
		return nil
	}
	msg := strings.ToLower(lastErr.Error())
	if strings.Contains(msg, "does not exist") || strings.Contains(msg, "not found") || strings.Contains(msg, "configuration file") {
		return nil
	}
	return lastErr
}

// WaitVMStopped polls up to 20s for a VM to leave the "running" state.
func WaitVMStopped(pc proxmox.Client, node string, vmid int) {
	for i := 0; i < 10; i++ {
		time.Sleep(2 * time.Second)
		vms, lerr := pc.ListQemuVMs(context.Background(), node)
		if lerr != nil {
			break
		}
		running := false
		for _, vm := range vms {
			if vm.VMID == vmid && strings.EqualFold(strings.TrimSpace(vm.Status), "running") {
				running = true
				break
			}
		}
		if !running {
			break
		}
	}
}

// destroyVMQMFallback force-stops and destroys a VM via qm CLI when the API
// delete failed. Returns (true, nil) on success, (false, err) on failure.
func destroyVMQMFallback(cfg core.Config, vmid int, node string, apiErr error, onEvent func(string)) (bool, error) {
	out, ferr := sshpkg.Run(cfg, fmt.Sprintf(
		"bash -lc 'qm stop %d --skiplock 1 >/dev/null 2>&1 || true; qm destroy %d --purge 1 --destroy-unreferenced-disks 1 >/dev/null 2>&1 || true; if qm config %d >/dev/null 2>&1; then echo __STILL_PRESENT__; fi'",
		vmid, vmid, vmid,
	))
	if ferr == nil && !strings.Contains(out, "__STILL_PRESENT__") {
		onEvent(fmt.Sprintf("  - removed VMID %d on node %s (qm fallback)", vmid, node))
		return true, nil
	}
	if ferr != nil {
		return false, fmt.Errorf("api delete failed: %w; qm fallback failed: %w", apiErr, ferr)
	}
	return false, fmt.Errorf("vmid %d still present on node %s after API+qm cleanup", vmid, node)
}

// ExportWildcardTLS backs up the wildcard-tls secret from the first CP node
// before cluster deletion so it can be re-imported on reinstall.
func ExportWildcardTLS(cfg core.Config, cp1 string) {
	domain := strings.TrimSpace(cfg.EnvString("CLOUDFLARE_DOMAIN"))
	if domain == "" {
		return
	}
	out, err := sshpkg.VM(cfg, cp1, "kubectl -n traefik get secret wildcard-tls -o jsonpath='{.data.tls\\.crt}{\"\\n\"}{.data.tls\\.key}' 2>/dev/null")
	if err != nil {
		fmt.Printf("  warn: wildcard-tls export failed: %v\n", err)
		return
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) < 2 || strings.TrimSpace(lines[0]) == "" || strings.TrimSpace(lines[1]) == "" {
		fmt.Println("  warn: wildcard-tls export skipped (empty secret data).")
		return
	}
	p := filepath.Join(cfg.LogDir, fmt.Sprintf("%s-wildcard-tls.yaml", cfg.ClusterName))
	body := fmt.Sprintf("TLS_CRT=%s\nTLS_KEY=%s\n", strings.TrimSpace(lines[0]), strings.TrimSpace(lines[1]))
	if err := os.MkdirAll(cfg.LogDir, 0o700); err != nil {
		fmt.Printf("  warn: wildcard-tls backup dir: %v\n", err)
		return
	}
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		fmt.Printf("  warn: wildcard-tls write failed: %v\n", err)
		return
	}
	fmt.Printf("  wildcard-tls exported to %s\n", p)
}

// CleanupLocalFiles removes local kubeconfig, progress file, and installer state.
func CleanupLocalFiles(cfg core.Config, cfgPath string, statePath string) error {
	if p := strings.TrimSpace(cfg.KubeconfigPath); p != "" {
		_ = os.Remove(core.ExpandHome(p))
	}
	_ = os.Remove(filepath.Join(cfg.LogDir, cfg.ClusterName+".progress"))
	_ = os.Remove(statePath)
	return nil
}

// CleanupKnownHostsLocal removes cluster IPs from the local ~/.ssh/known_hosts.
func CleanupKnownHostsLocal(cfg core.Config) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	known := filepath.Join(home, ".ssh", "known_hosts")
	for _, ip := range ClusterIPs(cfg) {
		_ = exec.Command("ssh-keygen", "-R", ip, "-f", known).Run()
	}
}

// CleanupKnownHostsOnProxmox removes cluster IPs from the Proxmox host's known_hosts.
func CleanupKnownHostsOnProxmox(cfg core.Config) {
	for _, ip := range ClusterIPs(cfg) {
		_, _ = sshpkg.Run(cfg, fmt.Sprintf("ssh-keygen -R '%s' -f /root/.ssh/known_hosts 2>/dev/null || true", ip))
	}
}

// ClusterIPs returns all expected cluster IP addresses (LB, CP, workers, live k8s nodes).
func ClusterIPs(cfg core.Config) []string {
	seen := map[string]bool{}
	out := make([]string, 0, cfg.CPCount+cfg.WorkerCount+1)
	add := func(ip string) {
		ip = strings.TrimSpace(ip)
		if ip == "" || seen[ip] {
			return
		}
		seen[ip] = true
		out = append(out, ip)
	}
	for _, lb := range installpkg.LBPlans(cfg) {
		add(lb.IP)
	}
	for i := 0; i < cfg.CPCount; i++ {
		add(core.IncrementIPv4(cfg.CPIPStart, i))
	}
	for i := 0; i < cfg.WorkerCount; i++ {
		add(core.IncrementIPv4(cfg.WorkerIPStart, i))
	}
	// Overlay live node IPs from k8s — catches workers added post-install.
	if cs, err := core.NewK8sClient(cfg); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if nodes, err := cs.CoreV1().Nodes().List(ctx, metav1.ListOptions{}); err == nil {
			for _, n := range nodes.Items {
				add(k8shelpers.NodeInternalIP(n))
			}
		}
	}
	return out
}

// CleanupKubeConfigContextLocal deletes the cluster context from the local kubeconfig.
func CleanupKubeConfigContextLocal(cfg core.Config) {
	_ = exec.Command("kubectl", "config", "delete-cluster", cfg.ClusterName).Run()
	_ = exec.Command("kubectl", "config", "delete-context", cfg.ClusterName).Run()
}

// CleanupKubectlOnProxmox removes cluster kubeconfig, kubectl/helm binaries,
// and the KUBECONFIG lines in /root/.bashrc on the Proxmox host.
func CleanupKubectlOnProxmox(cfg core.Config, shellEscape func(string) string) {
	target := fmt.Sprintf("/root/.kube/config-%s", cfg.ClusterName)
	sentinel := fmt.Sprintf("# pkgo-kubeconfig-%s", cfg.ClusterName)
	cmd := fmt.Sprintf(
		`rm -f %s /root/.kube/config /usr/local/bin/kubectl /usr/local/bin/helm 2>/dev/null || true; `+
			`sed -i '/%s/d' /root/.bashrc 2>/dev/null || true; `+
			`sed -i '/config-%s/d' /root/.bashrc 2>/dev/null || true`,
		shellEscape(target), sentinel, cfg.ClusterName,
	)
	_, _ = sshpkg.Run(cfg, cmd)
}

// CleanupTemplateVM stops and deletes the template VM used to clone cluster nodes.
func CleanupTemplateVM(cfg core.Config, pc proxmox.Client) {
	if !cfg.EnvBool("TEMPLATE_AUTO_CREATE", true) {
		return
	}
	templateVMID := cfg.TemplateVMID
	if templateVMID == 0 {
		return
	}
	fmt.Printf("  removing template VM %d\n", templateVMID)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_ = pc.StopVM(ctx, cfg.ProxmoxNode, templateVMID)
	time.Sleep(2 * time.Second)
	ctx2, cancel2 := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel2()
	if err := pc.DeleteVM(ctx2, cfg.ProxmoxNode, templateVMID); err != nil {
		_, _ = sshpkg.Run(cfg, fmt.Sprintf(
			"qm destroy %d --purge 1 --destroy-unreferenced-disks 1 >/dev/null 2>&1 || true",
			templateVMID,
		))
	}
}

// CleanupHelmOnProxmox removes the Helm binary from the Proxmox host.
func CleanupHelmOnProxmox(cfg core.Config) {
	fmt.Println("  removing Helm from Proxmox host")
	_, _ = sshpkg.Run(cfg, "rm -f /usr/local/bin/helm 2>/dev/null || true")
}

// CleanupHetznerPortForwarding removes iptables NAT rules that were added for
// Hetzner deployments.
func CleanupHetznerPortForwarding(cfg core.Config) {
	if strings.ToLower(strings.TrimSpace(cfg.EnvString("DEPLOY_TARGET"))) != "hetzner" {
		return
	}
	workerIP := installpkg.HetznerIngressIP(cfg)
	fmt.Println("  removing Hetzner port-forwarding rules")
	cmd := fmt.Sprintf(`bash -lc '
del_rule() { iptables -t nat -D "$@" 2>/dev/null || true; }
del_fwd()  { iptables -D "$@" 2>/dev/null || true; }
del_rule PREROUTING ! -i vmbr1 -p tcp --dport 80  -j DNAT --to-destination %s:30080
del_rule PREROUTING ! -i vmbr1 -p tcp --dport 443 -j DNAT --to-destination %s:30443
del_fwd  FORWARD -p tcp -d %s --dport 30080 -j ACCEPT
del_fwd  FORWARD -p tcp -d %s --dport 30443 -j ACCEPT
del_rule POSTROUTING -p tcp -d %s --dport 30080 -j MASQUERADE
del_rule POSTROUTING -p tcp -d %s --dport 30443 -j MASQUERADE
iptables -t nat -S | grep -E -- "--dport 6443 " | sed "s/^-A/-D/" | while read -r r; do iptables -t nat $r; done
iptables -S FORWARD | grep -E -- "--dport 6443 " | sed "s/^-A/-D/" | while read -r r; do iptables $r; done
iptables-save > /etc/iptables/rules.v4 2>/dev/null || true
'`, workerIP, workerIP, workerIP, workerIP, workerIP, workerIP)
	_, _ = sshpkg.Run(cfg, cmd)
}

// ── Cloudflare DNS cleanup ────────────────────────────────────────────────────

// cfRecord is a single Cloudflare DNS record.
type cfRecord struct {
	ID      string
	Name    string
	Type    string
	Content string
}

// CleanupCloudflareRecords deletes all DNS records that external-dns created
// for this cluster. Returns a human-readable list of "TYPE name" strings for
// each record actually deleted.
func CleanupCloudflareRecords(cfg core.Config, httpTimeout time.Duration) ([]string, error) {
	token := strings.TrimSpace(cfg.EnvString("CLOUDFLARE_API_TOKEN"))
	zone := strings.TrimSpace(cfg.EnvString("CLOUDFLARE_ZONE"))
	if zone == "" {
		zone = strings.TrimSpace(cfg.EnvString("CLOUDFLARE_DOMAIN"))
	}
	if token == "" || zone == "" {
		fmt.Println("  cloudflare: CLOUDFLARE_API_TOKEN / CLOUDFLARE_ZONE not set — skipping")
		return nil, nil
	}
	fmt.Printf("  cloudflare: searching for records owned by %q in zone %q\n", cfg.ClusterName, zone)

	client := &http.Client{Timeout: httpTimeout}
	zoneID, err := cloudflareZoneID(client, token, zone)
	if err != nil {
		return nil, fmt.Errorf("zone lookup: %w", err)
	}
	if zoneID == "" {
		return nil, fmt.Errorf("zone %q not found in this account", zone)
	}

	all, err := cloudflareAllRecords(client, token, zoneID)
	if err != nil {
		return nil, fmt.Errorf("list records: %w", err)
	}

	toDelete := cloudflareRecordsToDelete(cfg.ClusterName, all)
	if len(toDelete) == 0 {
		fmt.Printf("  cloudflare: no records found with owner=%q (checked %d records in zone)\n",
			cfg.ClusterName, len(all))
		return nil, nil
	}
	fmt.Printf("  cloudflare: found %d record(s) to delete\n", len(toDelete))

	deleted := cloudflareDeleteRecords(client, token, zoneID, toDelete)
	fmt.Printf("  cloudflare: %d of %d record(s) deleted\n", len(deleted), len(toDelete))
	return deleted, nil
}

// cloudflareRecordsToDelete performs two passes over all zone records:
// pass 1 finds TXT ownership records for this cluster; pass 2 adds the
// corresponding A/AAAA/CNAME records that those TXT records guard.
func cloudflareRecordsToDelete(clusterName string, all []cfRecord) []cfRecord {
	ownedHostnames := map[string]bool{}
	var toDelete []cfRecord

	for _, r := range all {
		if r.Type != "TXT" {
			continue
		}
		if !strings.Contains(r.Content, "external-dns/owner="+clusterName) {
			continue
		}
		toDelete = append(toDelete, r)
		host := r.Name
		if strings.HasPrefix(host, "_edns.") {
			host = strings.TrimPrefix(host, "_edns.")
			for _, pfx := range []string{"a-", "aaaa-", "cname-", "txt-"} {
				if strings.HasPrefix(host, pfx) {
					host = strings.TrimPrefix(host, pfx)
					break
				}
			}
		}
		ownedHostnames[host] = true
	}

	for _, r := range all {
		if !ownedHostnames[r.Name] {
			continue
		}
		if r.Type == "A" || r.Type == "AAAA" || r.Type == "CNAME" {
			toDelete = append(toDelete, r)
		}
	}
	return toDelete
}

// cloudflareDeleteRecords deletes the given records and returns a list of
// "TYPE  name" strings for each successfully deleted record.
func cloudflareDeleteRecords(client *http.Client, token, zoneID string, toDelete []cfRecord) []string {
	var deleted []string
	for _, r := range toDelete {
		req, _ := http.NewRequest(http.MethodDelete,
			fmt.Sprintf("https://api.cloudflare.com/client/v4/zones/%s/dns_records/%s", zoneID, r.ID), nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := client.Do(req)
		if err != nil {
			fmt.Printf("  cloudflare: warn: delete %s %s: %v\n", r.Type, r.Name, err)
			continue
		}
		_ = resp.Body.Close()
		if resp.StatusCode >= 200 && resp.StatusCode <= 299 {
			entry := fmt.Sprintf("%s  %s", r.Type, r.Name)
			deleted = append(deleted, entry)
			fmt.Printf("  cloudflare: deleted %s\n", entry)
		} else {
			fmt.Printf("  cloudflare: warn: delete %s %s → HTTP %d\n", r.Type, r.Name, resp.StatusCode)
		}
	}
	return deleted
}

func cloudflareZoneID(client *http.Client, token, zone string) (string, error) {
	req, _ := http.NewRequest(http.MethodGet, "https://api.cloudflare.com/client/v4/zones?name="+url.QueryEscape(zone), nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var payload struct {
		Result []struct {
			ID string `json:"id"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return "", err
	}
	if len(payload.Result) == 0 {
		return "", nil
	}
	return payload.Result[0].ID, nil
}

// cloudflareAllRecords fetches every DNS record in a zone (paginates automatically).
func cloudflareAllRecords(client *http.Client, token, zoneID string) ([]cfRecord, error) {
	var all []cfRecord
	for page := 1; ; page++ {
		apiURL := fmt.Sprintf(
			"https://api.cloudflare.com/client/v4/zones/%s/dns_records?per_page=100&page=%d",
			zoneID, page)
		req, _ := http.NewRequest(http.MethodGet, apiURL, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		var payload struct {
			Result []struct {
				ID      string `json:"id"`
				Name    string `json:"name"`
				Type    string `json:"type"`
				Content string `json:"content"`
			} `json:"result"`
			ResultInfo struct {
				TotalPages int `json:"total_pages"`
			} `json:"result_info"`
		}
		err = json.NewDecoder(resp.Body).Decode(&payload)
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		for _, r := range payload.Result {
			all = append(all, cfRecord{ID: r.ID, Name: r.Name, Type: r.Type, Content: r.Content})
		}
		if page >= payload.ResultInfo.TotalPages || payload.ResultInfo.TotalPages == 0 {
			break
		}
	}
	return all, nil
}

// ── Tailscale cleanup ─────────────────────────────────────────────────────────

// CleanupTailscaleDevices removes all Tailscale devices that belong to the cluster.
func CleanupTailscaleDevices(cfg core.Config, httpTimeout time.Duration) error {
	if !cfg.EnvBool("ADDON_TAILSCALE", false) {
		return nil
	}
	id := strings.TrimSpace(cfg.EnvString("TAILSCALE_OAUTH_CLIENT_ID"))
	secret := strings.TrimSpace(cfg.EnvString("TAILSCALE_OAUTH_CLIENT_SECRET"))
	if id == "" || secret == "" {
		return nil
	}
	client := &http.Client{Timeout: httpTimeout}
	accessToken, err := tailscaleOAuthToken(client, id, secret)
	if err != nil {
		return err
	}
	if accessToken == "" {
		return nil
	}
	devices, err := tailscaleListDevices(client, accessToken)
	if err != nil {
		return err
	}
	removed := tailscaleRemoveClusterDevices(client, accessToken, cfg, devices)
	if removed > 0 {
		fmt.Printf("  tailscale: removed %d devices\n", removed)
	}
	return nil
}

// tailscaleOAuthToken exchanges client credentials for an access token.
func tailscaleOAuthToken(client *http.Client, id, secret string) (string, error) {
	form := url.Values{}
	form.Set("client_id", id)
	form.Set("client_secret", secret)
	form.Set("grant_type", "client_credentials")
	resp, err := client.PostForm("https://api.tailscale.com/api/v2/oauth/token", form)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tok); err != nil {
		return "", err
	}
	return tok.AccessToken, nil
}

// tailscaleListDevices fetches all devices in the tailnet.
func tailscaleListDevices(client *http.Client, accessToken string) ([]struct {
	ID       string `json:"id"`
	Hostname string `json:"hostname"`
}, error) {
	req, _ := http.NewRequest(http.MethodGet, "https://api.tailscale.com/api/v2/tailnet/-/devices", nil)
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var payload struct {
		Devices []struct {
			ID       string `json:"id"`
			Hostname string `json:"hostname"`
		} `json:"devices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	return payload.Devices, nil
}

// tailscaleRemoveClusterDevices deletes devices belonging to the cluster and
// returns the count of successfully removed devices.
func tailscaleRemoveClusterDevices(client *http.Client, accessToken string, cfg core.Config, devices []struct {
	ID       string `json:"id"`
	Hostname string `json:"hostname"`
}) int {
	cpPrefix := cfg.ClusterName + "-cp-"
	workerPrefix := cfg.ClusterName + "-worker-"
	lbName := cfg.ClusterName + "-lb"
	matches := func(host string) bool {
		if host == "tailscale-operator" || host == lbName {
			return true
		}
		if host == "k8s-gw" || strings.HasPrefix(host, "k8s-gw-") {
			return true
		}
		if host == "proxkube-k8s-api" || strings.HasPrefix(host, "proxkube-k8s-api-") {
			return true
		}
		return strings.HasPrefix(host, cpPrefix) || strings.HasPrefix(host, workerPrefix)
	}
	removed := 0
	for _, d := range devices {
		host := strings.Split(d.Hostname, ".")[0]
		if !matches(host) {
			continue
		}
		req, _ := http.NewRequest(http.MethodDelete, "https://api.tailscale.com/api/v2/device/"+d.ID, nil)
		req.Header.Set("Authorization", "Bearer "+accessToken)
		r, err := client.Do(req)
		if err == nil && r != nil {
			_ = r.Body.Close()
			if r.StatusCode >= 200 && r.StatusCode <= 299 {
				removed++
			}
		}
	}
	return removed
}
