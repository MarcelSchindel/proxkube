// Package proxmox provides a typed HTTP client for the Proxmox VE REST API.
// The Client interface is the only surface that callers depend on; the concrete
// *client implementation is package-private.  Tests supply a fake via the
// Client interface without touching the network.
package proxmox

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

// Client is the interface for all Proxmox VE API operations.
// The concrete implementation is *client; tests use a fake that satisfies this
// interface without hitting the network.
type Client interface {
	ListNodes(ctx context.Context) ([]NodeStatus, error)
	ListStorages(ctx context.Context, node string) ([]StorageStatus, error)
	ListQemuVMs(ctx context.Context, node string) ([]VMStatus, error)
	CloneVM(ctx context.Context, node string, templateVMID, vmid int, name, storage, format, targetNode, description string) error
	SetVMConfig(ctx context.Context, node string, vmid int, params map[string]string) error
	ResizeVM(ctx context.Context, node string, vmid int, disk, size string) error
	WaitForTask(ctx context.Context, node, upid string) error
	// VMDescription returns the notes of a VM.
	VMDescription(ctx context.Context, node string, vmid int) (string, error)
	GetVMDiskSize(ctx context.Context, node string, vmid int, disk string) (string, error)
	StartVM(ctx context.Context, node string, vmid int) error
	StopVM(ctx context.Context, node string, vmid int) error
	// ShutdownVM asks the system in the VM to shut down and waits for it. After timeout it is switched off.
	ShutdownVM(ctx context.Context, node string, vmid int, timeout time.Duration) error
	DeleteVM(ctx context.Context, node string, vmid int) error
	GetVMCurrentStatus(ctx context.Context, node string, vmid int) (VMCurrentStatus, error)
	GetVMFsInfo(ctx context.Context, node string, vmid int) ([]FsInfoEntry, error)
	ListVMSnapshots(ctx context.Context, node string, vmid int) ([]VMSnapshot, error)
	CreateVMSnapshot(ctx context.Context, node string, vmid int, name, desc string) error
	DeleteVMSnapshot(ctx context.Context, node string, vmid int, snapname string, force bool) error
	RollbackVMSnapshot(ctx context.Context, node string, vmid int, snapname string) error
	// MigrateVM moves a stopped VM (with its local disks) to targetNode; targetStorage "" keeps the storage name.
	MigrateVM(ctx context.Context, node string, vmid int, targetNode, targetStorage string) error
}

// VMStatus is the summary status of a QEMU VM as returned by the Proxmox API.
type VMStatus struct {
	VMID     int    `json:"vmid"`
	Name     string `json:"name"`
	Status   string `json:"status"`
	Template int    `json:"template,omitempty"` // 1 when the VM is a template
	Mem      int64  `json:"mem,omitempty"`      // bytes in use
	MaxMem   int64  `json:"maxmem,omitempty"`
}

// StorageStatus describes one Proxmox storage pool.
type StorageStatus struct {
	Storage string `json:"storage"`
	Type    string `json:"type"`
	Content string `json:"content"`
	Enabled int    `json:"enabled,omitempty"`
	Active  int    `json:"active,omitempty"`
	Total   int64  `json:"total,omitempty"`
	Used    int64  `json:"used,omitempty"`
	Avail   int64  `json:"avail,omitempty"`
	Shared  int    `json:"shared,omitempty"`
}

// NodeStatus is the summary status of a Proxmox cluster node.
type NodeStatus struct {
	Node   string  `json:"node"`
	Status string  `json:"status"`
	CPU    float64 `json:"cpu,omitempty"` // share in use, 0…1
	MaxCPU int     `json:"maxcpu,omitempty"`
	Mem    int64   `json:"mem,omitempty"`
	MaxMem int64   `json:"maxmem,omitempty"`
}

// VMCurrentStatus holds live resource-usage metrics for a running VM.
type VMCurrentStatus struct {
	Name    string  `json:"name"`
	Status  string  `json:"status"`
	CPU     float64 `json:"cpu"`     // fraction of allocated CPUs used (0..cpus)
	Mem     uint64  `json:"mem"`     // bytes currently used
	MaxMem  uint64  `json:"maxmem"`  // bytes allocated
	Disk    uint64  `json:"disk"`    // disk bytes used
	MaxDisk uint64  `json:"maxdisk"` // disk bytes allocated
	NetIn   uint64  `json:"netin"`
	NetOut  uint64  `json:"netout"`
	CPUs    int     `json:"cpus"` // number of vCPUs
}

// FsInfoEntry is one filesystem entry returned by the QEMU guest agent.
type FsInfoEntry struct {
	Name       string `json:"name"`
	MountPoint string `json:"mountpoint"`
	TotalBytes uint64 `json:"total-bytes"`
	UsedBytes  uint64 `json:"used-bytes"`
	Type       string `json:"type"`
}

// VMSnapshot is one snapshot entry for a QEMU VM.
type VMSnapshot struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	SnapTime    int64  `json:"snaptime"`
	Parent      string `json:"parent"`
	VMState     int    `json:"vmstate"`
	SnapState   string `json:"snapstate"` // set while it is made or deleted, and when that was broken off
}

// compile-time proof that *client satisfies the interface.
var _ Client = (*client)(nil)

type client struct {
	baseURL     string
	tokenID     string
	tokenSecret string
	httpClient  *http.Client
}

// New constructs a Proxmox API client from the provided cluster configuration.
// It returns an error when the API URL is missing or malformed.
func New(cfg core.Config) (Client, error) {
	if strings.TrimSpace(cfg.ProxmoxAPIURL) == "" {
		return nil, fmt.Errorf("PROXMOX_API_URL is empty")
	}
	u, err := url.Parse(cfg.ProxmoxAPIURL)
	if err != nil {
		return nil, fmt.Errorf("invalid PROXMOX_API_URL: %w", err)
	}
	transport := &http.Transport{TLSClientConfig: tlsConfig(cfg)}
	return &client{
		baseURL:     strings.TrimSuffix(u.String(), "/"),
		tokenID:     strings.TrimSpace(cfg.ProxmoxTokenID),
		tokenSecret: strings.TrimSpace(cfg.ProxmoxTokenSecret),
		httpClient: &http.Client{
			Timeout:   60 * time.Second,
			Transport: transport,
		},
	}, nil
}

// tlsConfig pins the host's public key when one is configured: Proxmox has a
// self-signed certificate, and over the internet "skip the check" would hand
// the API token to anyone in between. Renewed certificates keep their key.
func tlsConfig(cfg core.Config) *tls.Config {
	pin := strings.ToLower(strings.TrimSpace(cfg.EnvString("PROXMOX_API_TLS_SHA256")))
	if pin == "" {
		return &tls.Config{InsecureSkipVerify: cfg.ProxmoxInsecureTLS} //nolint:gosec // the user's choice
	}
	return &tls.Config{
		InsecureSkipVerify: true, //nolint:gosec // replaced by the stricter check below
		VerifyConnection: func(s tls.ConnectionState) error {
			if len(s.PeerCertificates) > 0 {
				sum := sha256.Sum256(s.PeerCertificates[0].RawSubjectPublicKeyInfo)
				if slices.Contains(strings.Split(strings.ReplaceAll(pin, " ", ""), ","), hex.EncodeToString(sum[:])) {
					return nil
				}
			}
			return fmt.Errorf("the Proxmox certificate does not match PROXMOX_API_TLS_SHA256 (replaced certificate, or someone is intercepting the connection)")
		},
	}
}

func (c *client) ListNodes(ctx context.Context) ([]NodeStatus, error) {
	var resp struct {
		Data []NodeStatus `json:"data"`
	}
	if err := c.getJSON(ctx, "/api2/json/nodes", &resp); err != nil {
		return nil, err
	}
	return resp.Data, nil
}

func (c *client) ListStorages(ctx context.Context, node string) ([]StorageStatus, error) {
	var resp struct {
		Data []StorageStatus `json:"data"`
	}
	if err := c.getJSON(ctx, fmt.Sprintf("/api2/json/nodes/%s/storage", node), &resp); err != nil {
		return nil, err
	}
	return resp.Data, nil
}

func (c *client) ListQemuVMs(ctx context.Context, node string) ([]VMStatus, error) {
	var resp struct {
		Data []VMStatus `json:"data"`
	}
	if err := c.getJSON(ctx, fmt.Sprintf("/api2/json/nodes/%s/qemu", node), &resp); err != nil {
		return nil, err
	}
	return resp.Data, nil
}

func (c *client) CloneVM(ctx context.Context, node string, templateVMID, vmid int, name, storage, format, targetNode, description string) error {
	endpoint := fmt.Sprintf("/api2/json/nodes/%s/qemu/%d/clone", node, templateVMID)
	form := url.Values{}
	form.Set("newid", strconv.Itoa(vmid))
	if strings.TrimSpace(name) != "" {
		form.Set("name", strings.TrimSpace(name))
	}
	form.Set("full", "1")
	if description != "" {
		form.Set("description", description)
	}
	if strings.TrimSpace(storage) != "" {
		form.Set("storage", strings.TrimSpace(storage))
	}
	if strings.TrimSpace(format) != "" {
		form.Set("format", strings.TrimSpace(format))
	}
	if strings.TrimSpace(targetNode) != "" && targetNode != node {
		form.Set("target", strings.TrimSpace(targetNode))
	}
	var resp struct {
		Data string `json:"data"` // UPID
	}
	if err := c.postForm(ctx, endpoint, form, &resp); err != nil {
		return err
	}
	upid := strings.TrimSpace(resp.Data)
	if upid == "" {
		return nil
	}
	// Clone task runs on the source node; for cross-node clones the UPID still
	// belongs to the source node, so we pass node (not targetNode) here.
	return c.WaitForTask(ctx, node, upid)
}

func (c *client) VMDescription(ctx context.Context, node string, vmid int) (string, error) {
	var resp struct {
		Data struct {
			Description string `json:"description"`
		} `json:"data"`
	}
	err := c.getJSON(ctx, fmt.Sprintf("/api2/json/nodes/%s/qemu/%d/config", node, vmid), &resp)
	return resp.Data.Description, err
}

// Agent is the setting of the guest agent for the VMs of a cluster. Without the
// second part Proxmox freezes the disks of a VM for a snapshot. Longhorn keeps
// the copies of a volume on several VMs: frozen together, each one waits for
// the others to write, and none of them comes back.
const Agent = "enabled=1,freeze-fs-on-backup=0"

func (c *client) SetVMConfig(ctx context.Context, node string, vmid int, params map[string]string) error {
	endpoint := fmt.Sprintf("/api2/json/nodes/%s/qemu/%d/config", node, vmid)
	form := url.Values{}
	for k, v := range params {
		if strings.TrimSpace(v) == "" {
			continue
		}
		form.Set(k, v)
	}
	return c.postForm(ctx, endpoint, form, nil)
}

func (c *client) ResizeVM(ctx context.Context, node string, vmid int, disk, size string) error {
	endpoint := fmt.Sprintf("/api2/json/nodes/%s/qemu/%d/resize", node, vmid)
	form := url.Values{}
	form.Set("disk", disk)
	form.Set("size", size)
	var resp struct {
		Data string `json:"data"` // UPID
	}
	if err := c.putForm(ctx, endpoint, form, &resp); err != nil {
		return err
	}
	upid := strings.TrimSpace(resp.Data)
	if upid == "" {
		return nil // already at target size, no task created
	}
	return c.WaitForTask(ctx, node, upid)
}

// WaitForTask polls a Proxmox UPID until the task finishes (status != "running").
// The URL is built as a raw string to avoid double-encoding the UPID (which contains colons).
func (c *client) WaitForTask(ctx context.Context, node, upid string) error {
	taskURL := strings.TrimSuffix(c.baseURL, "/") +
		"/api2/json/nodes/" + url.PathEscape(node) +
		"/tasks/" + url.PathEscape(upid) +
		"/status"
	for wait := 250 * time.Millisecond; ; wait = min(wait*2, 2*time.Second) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, taskURL, nil)
		if err != nil {
			return err
		}
		if c.tokenID != "" && c.tokenSecret != "" {
			req.Header.Set("Authorization", fmt.Sprintf("PVEAPIToken=%s=%s", c.tokenID, c.tokenSecret))
		}
		resp, err := c.httpClient.Do(req)
		if err != nil {
			return fmt.Errorf("poll task %s: %w", upid, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			return fmt.Errorf("poll task %s: %s (%s)", upid, resp.Status, strings.TrimSpace(string(body)))
		}
		var result struct {
			Data struct {
				Status     string `json:"status"`
				ExitStatus string `json:"exitstatus"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &result); err != nil {
			return fmt.Errorf("poll task %s: decode: %w", upid, err)
		}
		if result.Data.Status == "running" {
			continue
		}
		if result.Data.ExitStatus != "OK" && result.Data.ExitStatus != "" {
			return fmt.Errorf("task %s failed: %s", upid, result.Data.ExitStatus)
		}
		return nil
	}
}

// GetVMDiskSize returns the current size string (e.g. "20G") of the given disk
// (e.g. "scsi0") by reading the VM config. Returns ("", nil) when the disk
// field is absent — callers should treat that as "unknown, proceed with resize".
func (c *client) GetVMDiskSize(ctx context.Context, node string, vmid int, disk string) (string, error) {
	var resp struct {
		Data map[string]json.RawMessage `json:"data"`
	}
	if err := c.getJSON(ctx, fmt.Sprintf("/api2/json/nodes/%s/qemu/%d/config", node, vmid), &resp); err != nil {
		return "", err
	}
	raw, ok := resp.Data[disk]
	if !ok {
		return "", nil
	}
	var val string
	if err := json.Unmarshal(raw, &val); err != nil {
		return "", nil //nolint:nilerr
	}
	// val looks like "storage:vm-199-disk-0,size=20G,iothread=1"
	for _, part := range strings.Split(val, ",") {
		if strings.HasPrefix(part, "size=") {
			return strings.TrimPrefix(part, "size="), nil
		}
	}
	return "", nil
}

func (c *client) MigrateVM(ctx context.Context, node string, vmid int, targetNode, targetStorage string) error {
	form := url.Values{}
	form.Set("target", targetNode)
	form.Set("with-local-disks", "1")
	if strings.TrimSpace(targetStorage) != "" {
		form.Set("targetstorage", strings.TrimSpace(targetStorage))
	}
	var resp struct {
		Data string `json:"data"` // UPID
	}
	if err := c.postForm(ctx, fmt.Sprintf("/api2/json/nodes/%s/qemu/%d/migrate", node, vmid), form, &resp); err != nil {
		return err
	}
	if upid := strings.TrimSpace(resp.Data); upid != "" {
		return c.WaitForTask(ctx, node, upid)
	}
	return nil
}

func (c *client) StartVM(ctx context.Context, node string, vmid int) error {
	return c.task(ctx, node, fmt.Sprintf("/api2/json/nodes/%s/qemu/%d/status/start", node, vmid), url.Values{})
}

func (c *client) StopVM(ctx context.Context, node string, vmid int) error {
	return c.task(ctx, node, fmt.Sprintf("/api2/json/nodes/%s/qemu/%d/status/stop", node, vmid), url.Values{})
}

func (c *client) ShutdownVM(ctx context.Context, node string, vmid int, timeout time.Duration) error {
	form := url.Values{"forceStop": {"1"}, "timeout": {strconv.Itoa(int(timeout.Seconds()))}}
	return c.task(ctx, node, fmt.Sprintf("/api2/json/nodes/%s/qemu/%d/status/shutdown", node, vmid), form)
}

// task starts something that Proxmox does in the background and waits for its
// end: a VM that does not start, because the host has too little memory, is
// only reported there.
func (c *client) task(ctx context.Context, node, endpoint string, form url.Values) error {
	var resp struct {
		Data string `json:"data"` // UPID
	}
	if err := c.postForm(ctx, endpoint, form, &resp); err != nil {
		return err
	}
	if strings.TrimSpace(resp.Data) == "" {
		return nil
	}
	return c.WaitForTask(ctx, node, resp.Data)
}

func (c *client) DeleteVM(ctx context.Context, node string, vmid int) error {
	return c.doForm(ctx, http.MethodDelete, fmt.Sprintf("/api2/json/nodes/%s/qemu/%d", node, vmid), url.Values{}, nil)
}

func (c *client) GetVMCurrentStatus(ctx context.Context, node string, vmid int) (VMCurrentStatus, error) {
	var resp struct {
		Data VMCurrentStatus `json:"data"`
	}
	endpoint := fmt.Sprintf("/api2/json/nodes/%s/qemu/%d/status/current", node, vmid)
	if err := c.getJSON(ctx, endpoint, &resp); err != nil {
		return VMCurrentStatus{}, err
	}
	return resp.Data, nil
}

// GetVMFsInfo queries the QEMU guest agent for filesystem info. Returns an error
// if the agent is not running (VM stopped or agent not installed).
func (c *client) GetVMFsInfo(ctx context.Context, node string, vmid int) ([]FsInfoEntry, error) {
	var resp struct {
		Data struct {
			Result []FsInfoEntry `json:"result"`
		} `json:"data"`
	}
	endpoint := fmt.Sprintf("/api2/json/nodes/%s/qemu/%d/agent/get-fsinfo", node, vmid)
	if err := c.getJSON(ctx, endpoint, &resp); err != nil {
		return nil, err
	}
	return resp.Data.Result, nil
}

func (c *client) ListVMSnapshots(ctx context.Context, node string, vmid int) ([]VMSnapshot, error) {
	var resp struct {
		Data []VMSnapshot `json:"data"`
	}
	if err := c.getJSON(ctx, fmt.Sprintf("/api2/json/nodes/%s/qemu/%d/snapshot", node, vmid), &resp); err != nil {
		return nil, err
	}
	return resp.Data, nil
}

func (c *client) CreateVMSnapshot(ctx context.Context, node string, vmid int, name, desc string) error {
	endpoint := fmt.Sprintf("/api2/json/nodes/%s/qemu/%d/snapshot", node, vmid)
	form := url.Values{}
	form.Set("snapname", name)
	if desc != "" {
		form.Set("description", desc)
	}
	form.Set("vmstate", "0")
	var resp struct {
		Data string `json:"data"` // UPID
	}
	if err := c.postForm(ctx, endpoint, form, &resp); err != nil {
		return err
	}
	if upid := strings.TrimSpace(resp.Data); upid != "" {
		return c.WaitForTask(ctx, node, upid)
	}
	return nil
}

// DeleteVMSnapshot removes a snapshot. With force the entry goes even if there
// is no disk for it, as after a snapshot that was broken off.
func (c *client) DeleteVMSnapshot(ctx context.Context, node string, vmid int, snapname string, force bool) error {
	endpoint := fmt.Sprintf("/api2/json/nodes/%s/qemu/%d/snapshot/%s", node, vmid, snapname)
	u, err := url.Parse(c.baseURL)
	if err != nil {
		return err
	}
	u.Path = path.Join(u.Path, endpoint)
	if force {
		u.RawQuery = "force=1"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, u.String(), nil)
	if err != nil {
		return err
	}
	if c.tokenID != "" && c.tokenSecret != "" {
		req.Header.Set("Authorization", fmt.Sprintf("PVEAPIToken=%s=%s", c.tokenID, c.tokenSecret))
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		b, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("proxmox api DELETE %s: %s (%s)", endpoint, resp.Status, strings.TrimSpace(string(b)))
	}
	var result struct {
		Data string `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil //nolint:nilerr
	}
	if upid := strings.TrimSpace(result.Data); upid != "" {
		return c.WaitForTask(ctx, node, upid)
	}
	return nil
}

func (c *client) RollbackVMSnapshot(ctx context.Context, node string, vmid int, snapname string) error {
	endpoint := fmt.Sprintf("/api2/json/nodes/%s/qemu/%d/snapshot/%s/rollback", node, vmid, snapname)
	var resp struct {
		Data string `json:"data"`
	}
	if err := c.postForm(ctx, endpoint, url.Values{}, &resp); err != nil {
		return err
	}
	if upid := strings.TrimSpace(resp.Data); upid != "" {
		return c.WaitForTask(ctx, node, upid)
	}
	return nil
}

// ── HTTP helpers ──────────────────────────────────────────────────────────────

func (c *client) getJSON(ctx context.Context, endpoint string, out any) error {
	u, err := url.Parse(c.baseURL)
	if err != nil {
		return err
	}
	u.Path = path.Join(u.Path, endpoint)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return err
	}
	if c.tokenID != "" && c.tokenSecret != "" {
		req.Header.Set("Authorization", fmt.Sprintf("PVEAPIToken=%s=%s", c.tokenID, c.tokenSecret))
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("proxmox api %s: %s (%s)", endpoint, resp.Status, strings.TrimSpace(string(body)))
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (c *client) postForm(ctx context.Context, endpoint string, form url.Values, out any) error {
	return c.doForm(ctx, http.MethodPost, endpoint, form, out)
}

func (c *client) putForm(ctx context.Context, endpoint string, form url.Values, out any) error {
	return c.doForm(ctx, http.MethodPut, endpoint, form, out)
}

func (c *client) doForm(ctx context.Context, method, endpoint string, form url.Values, out any) error {
	u, err := url.Parse(c.baseURL)
	if err != nil {
		return err
	}
	u.Path = path.Join(u.Path, endpoint)
	body := strings.NewReader(encodeFormStrict(form))
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if c.tokenID != "" && c.tokenSecret != "" {
		req.Header.Set("Authorization", fmt.Sprintf("PVEAPIToken=%s=%s", c.tokenID, c.tokenSecret))
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		b, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("proxmox api %s %s: %s (%s)", method, endpoint, resp.Status, strings.TrimSpace(string(b)))
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func encodeFormStrict(form url.Values) string {
	if len(form) == 0 {
		return ""
	}
	keys := make([]string, 0, len(form))
	for k := range form {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	pairs := make([]string, 0, len(keys))
	for _, k := range keys {
		vals := form[k]
		if len(vals) == 0 {
			pairs = append(pairs, strictQueryEscape(k)+"=")
			continue
		}
		for _, v := range vals {
			if k == "sshkeys" {
				// Proxmox expects already URL-encoded ssh key payload here.
				pairs = append(pairs, strictQueryEscape(k)+"="+v)
			} else {
				pairs = append(pairs, strictQueryEscape(k)+"="+strictQueryEscape(v))
			}
		}
	}
	return strings.Join(pairs, "&")
}

func strictQueryEscape(s string) string {
	// Proxmox API rejects '+' for spaces in some fields (e.g. sshkeys).
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}
