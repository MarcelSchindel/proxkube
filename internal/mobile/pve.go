package mobile

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// pveClient is a small Proxmox client: read the cluster and – when the token
// has the privilege – create VM snapshots. It verifies TLS against the cluster's
// own CA and falls back to the other hosts when one is down.
type pveClient struct {
	token string // user@realm!name=secret
	http  *http.Client

	mu   sync.Mutex
	urls []string // working host first
}

// newPVE returns nil when no token is configured.
func newPVE(apiURL, token, caPEM string) (*pveClient, error) {
	if apiURL == "" || token == "" {
		return nil, nil
	}
	if _, err := url.Parse(apiURL); err != nil {
		return nil, fmt.Errorf("proxmox url: %w", err)
	}
	// PROXMOX_API_URL is the address of the host, without the path of the API.
	base := strings.TrimSuffix(strings.TrimRight(apiURL, "/"), "/api2/json") + "/api2/json"
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM([]byte(caPEM))
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{
			// VerifyConnection below replaces the default check, it does not skip it.
			InsecureSkipVerify: true, //nolint:gosec
			VerifyConnection:   func(cs tls.ConnectionState) error { return verifyPVECert(cs, pool) },
		},
		DialContext:         (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
		TLSHandshakeTimeout: 5 * time.Second,
		IdleConnTimeout:     90 * time.Second,
	}
	return &pveClient{token: token, urls: []string{base}, http: &http.Client{Timeout: 15 * time.Second, Transport: tr}}, nil
}

// verifyPVECert accepts any certificate issued by the Proxmox cluster CA (hosts
// are often reached by an address that is not in the certificate) or a publicly
// trusted certificate for the requested name.
func verifyPVECert(cs tls.ConnectionState, clusterCA *x509.CertPool) error {
	if len(cs.PeerCertificates) == 0 {
		return errors.New("no server certificate")
	}
	inter := x509.NewCertPool()
	for _, c := range cs.PeerCertificates[1:] {
		inter.AddCert(c)
	}
	leaf := cs.PeerCertificates[0]
	_, err := leaf.Verify(x509.VerifyOptions{Roots: clusterCA, Intermediates: inter})
	if err == nil {
		return nil
	}
	if cs.ServerName != "" {
		if _, serr := leaf.Verify(x509.VerifyOptions{DNSName: cs.ServerName, Intermediates: inter}); serr == nil {
			return nil
		}
	}
	return err
}

// call sends the request to the first host that answers. Only reads are
// repeated on another host.
func (p *pveClient) call(ctx context.Context, method, path string, form url.Values, out any) error {
	p.mu.Lock()
	urls := slices.Clone(p.urls)
	p.mu.Unlock()
	var err error
	for i, base := range urls {
		var body io.Reader
		if form != nil {
			body = strings.NewReader(form.Encode())
		}
		req, rerr := http.NewRequestWithContext(ctx, method, base+path, body)
		if rerr != nil {
			return rerr
		}
		req.Header.Set("Authorization", "PVEAPIToken="+p.token)
		if form != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		var resp *http.Response
		resp, err = p.http.Do(req)
		if err != nil {
			if method != http.MethodGet {
				return err
			}
			continue
		}
		if i > 0 {
			p.mu.Lock()
			if j := slices.Index(p.urls, base); j > 0 {
				p.urls[0], p.urls[j] = p.urls[j], p.urls[0]
			}
			p.mu.Unlock()
		}
		return decodePVE(resp, out)
	}
	return err
}

func decodePVE(resp *http.Response, out any) error {
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("proxmox: %s", resp.Status)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&struct {
		Data any `json:"data"`
	}{out})
}

func (p *pveClient) get(ctx context.Context, path string, out any) error {
	return p.call(ctx, http.MethodGet, path, nil, out)
}

// PVE is the Proxmox part of the state.
type PVE struct {
	Hosts    []PVEHost    `json:"hosts"`
	Guests   []PVEGuest   `json:"guests"`
	Storages []PVEStorage `json:"storages"`
}

// PVEHost is one Proxmox host.
type PVEHost struct {
	Name   string  `json:"name"`
	Online bool    `json:"online"`
	CPU    float64 `json:"cpu"` // 0..1
	CPUs   int     `json:"cpus"`
	Mem    int64   `json:"mem"`
	MaxMem int64   `json:"maxMem"`
	Uptime int64   `json:"uptime"`
}

// PVEGuest is one VM or container.
type PVEGuest struct {
	ID       int     `json:"id"`
	Name     string  `json:"name"`
	Type     string  `json:"type"` // qemu | lxc
	Host     string  `json:"host"`
	Running  bool    `json:"running"`
	CPU      float64 `json:"cpu"`
	CPUs     int     `json:"cpus"`
	Mem      int64   `json:"mem"`
	MaxMem   int64   `json:"maxMem"`
	Uptime   int64   `json:"uptime"`
	Snapshot bool    `json:"snapshot"` // the token may create snapshots
}

// PVEStorage is one storage (shared ones appear once).
type PVEStorage struct {
	Name string `json:"name"`
	Host string `json:"host"` // "" when shared
	Used int64  `json:"used"`
	Max  int64  `json:"max"`
}

type pveResource struct {
	Type     string  `json:"type"`
	Node     string  `json:"node"`
	Status   string  `json:"status"`
	Name     string  `json:"name"`
	VMID     int     `json:"vmid"`
	Template int     `json:"template"`
	CPU      float64 `json:"cpu"`
	MaxCPU   float64 `json:"maxcpu"`
	Mem      int64   `json:"mem"`
	MaxMem   int64   `json:"maxmem"`
	Disk     int64   `json:"disk"`
	MaxDisk  int64   `json:"maxdisk"`
	Uptime   int64   `json:"uptime"`
	Storage  string  `json:"storage"`
	Shared   int     `json:"shared"`
}

func (p *pveClient) collect(ctx context.Context) (*PVE, error) {
	var res []pveResource
	if err := p.get(ctx, "/cluster/resources", &res); err != nil {
		return nil, err
	}
	perms := map[string]map[string]int{}
	_ = p.get(ctx, "/access/permissions", &perms) // without it no guest offers a snapshot
	p.learnHosts(ctx)

	out := &PVE{Hosts: []PVEHost{}, Guests: []PVEGuest{}, Storages: []PVEStorage{}}
	shared := map[string]bool{}
	for _, r := range res {
		switch r.Type {
		case "node":
			out.Hosts = append(out.Hosts, PVEHost{Name: r.Node, Online: r.Status == "online", CPU: r.CPU, CPUs: int(r.MaxCPU), Mem: r.Mem, MaxMem: r.MaxMem, Uptime: r.Uptime})
		case "qemu", "lxc":
			if r.Template == 1 {
				continue
			}
			out.Guests = append(out.Guests, PVEGuest{
				ID: r.VMID, Name: r.Name, Type: r.Type, Host: r.Node, Running: r.Status == "running",
				CPU: r.CPU, CPUs: int(r.MaxCPU), Mem: r.Mem, MaxMem: r.MaxMem, Uptime: r.Uptime,
				Snapshot: r.Type == "qemu" && hasPriv(perms, "/vms/"+strconv.Itoa(r.VMID), "VM.Snapshot"),
			})
		case "storage":
			if r.Status != "available" || r.MaxDisk == 0 || r.Shared == 1 && shared[r.Storage] {
				continue
			}
			host := r.Node
			if r.Shared == 1 {
				shared[r.Storage], host = true, ""
			}
			out.Storages = append(out.Storages, PVEStorage{Name: r.Storage, Host: host, Used: r.Disk, Max: r.MaxDisk})
		}
	}
	slices.SortFunc(out.Hosts, func(a, b PVEHost) int { return strings.Compare(a.Name, b.Name) })
	slices.SortFunc(out.Guests, func(a, b PVEGuest) int { return a.ID - b.ID })
	slices.SortFunc(out.Storages, func(a, b PVEStorage) int { return strings.Compare(a.Host+"/"+a.Name, b.Host+"/"+b.Name) })
	return out, nil
}

// hasPriv looks up priv on the most specific path that has an entry.
func hasPriv(perms map[string]map[string]int, path, priv string) bool {
	for _, p := range []string{path, "/vms", "/"} {
		if m, ok := perms[p]; ok {
			_, has := m[priv]
			return has
		}
	}
	return false
}

// learnHosts remembers the addresses of all cluster hosts as fallbacks.
func (p *pveClient) learnHosts(ctx context.Context) {
	var members []struct {
		Type string `json:"type"`
		IP   string `json:"ip"`
	}
	if p.get(ctx, "/cluster/status", &members) != nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, m := range members {
		u, err := url.Parse(p.urls[0])
		if err != nil || m.Type != "node" || net.ParseIP(m.IP) == nil {
			continue
		}
		port := u.Port()
		if port == "" {
			port = "443"
		}
		u.Host = net.JoinHostPort(m.IP, port)
		if s := u.String(); !slices.Contains(p.urls, s) {
			p.urls = append(p.urls, s)
		}
	}
}

// Snapshot is one VM snapshot.
type Snapshot struct {
	Name string `json:"name"`
	Time int64  `json:"time"`
	Desc string `json:"desc"`
}

func (p *pveClient) snapshots(ctx context.Context, host string, id int) ([]Snapshot, error) {
	var raw []struct {
		Name        string `json:"name"`
		SnapTime    int64  `json:"snaptime"`
		Description string `json:"description"`
	}
	if err := p.get(ctx, fmt.Sprintf("/nodes/%s/qemu/%d/snapshot", url.PathEscape(host), id), &raw); err != nil {
		return nil, err
	}
	out := []Snapshot{}
	for _, s := range raw {
		if s.Name != "current" { // pseudo entry for the live state
			out = append(out, Snapshot{Name: s.Name, Time: s.SnapTime, Desc: strings.TrimSpace(s.Description)})
		}
	}
	slices.SortFunc(out, func(a, b Snapshot) int { return int(b.Time - a.Time) })
	return out, nil
}

// createSnapshot starts the snapshot and waits for the task to finish.
func (p *pveClient) createSnapshot(ctx context.Context, host string, id int, name string) error {
	var upid string
	form := url.Values{"snapname": {name}, "description": {"Created with proxkube Mobile"}}
	if err := p.call(ctx, http.MethodPost, fmt.Sprintf("/nodes/%s/qemu/%d/snapshot", url.PathEscape(host), id), form, &upid); err != nil {
		return err
	}
	for {
		var st struct {
			Status     string `json:"status"`
			ExitStatus string `json:"exitstatus"`
		}
		if err := p.get(ctx, fmt.Sprintf("/nodes/%s/tasks/%s/status", url.PathEscape(host), url.PathEscape(upid)), &st); err != nil {
			return err
		}
		if st.Status == "stopped" {
			if st.ExitStatus != "OK" {
				return fmt.Errorf("proxmox: %s", st.ExitStatus)
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}
