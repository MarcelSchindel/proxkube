// Package hetzner turns a Hetzner dedicated server into a Proxmox host for a
// proxkube cluster: it talks to the Robot web service (servers, rescue system,
// server auction, orders) and provisions the machine over SSH.
//
// Two rules shape the client. A wrong password is never tried twice, because
// Hetzner blocks the IP for ten minutes after three failed logins. And an order
// is sent exactly once: there is no retry, no connection reuse and no redirect
// that could repeat it (see orders.go).
package hetzner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// DefaultURL is the Robot web service.
const DefaultURL = "https://robot-ws.your-server.de"

// ErrNoCredentials is returned when no web service login is configured.
var ErrNoCredentials = errors.New("no Hetzner Robot login: set HETZNER_ROBOT_USER and HETZNER_ROBOT_PASSWORD (Robot → Settings → Web service and app settings)")

// APIError is an error answer of the Robot web service.
type APIError struct {
	Status  int
	Code    string
	Message string
	Path    string
}

// Maintenance reports whether Robot is down for a while. That says nothing about
// the servers or the login.
func (e *APIError) Maintenance() bool {
	return e.Code == "MAINTENANCE" || e.Status == http.StatusServiceUnavailable
}

func (e *APIError) Error() string {
	switch {
	case e.Status == http.StatusUnauthorized && strings.HasPrefix(e.Path, "/order/"):
		// The same login works for everything else until ordering is enabled.
		return "Hetzner does not allow this login to order servers yet – enable ordering in Robot → Settings → Web service and app settings → Ordering. If it is enabled, check user, password and the allowed IP addresses"
	case e.Status == http.StatusUnauthorized:
		return "Hetzner Robot rejected the login – check user and password of the web service (not your Hetzner account) and the allowed IP addresses. Do not keep trying: after 3 failed logins Hetzner blocks your IP for 10 minutes"
	case e.Maintenance():
		return "Hetzner is doing maintenance on Robot. Your servers keep running, please try again later"
	case e.Code == "RATE_LIMIT_EXCEEDED":
		return "Hetzner Robot: too many requests – wait a while and try again"
	case e.Code == "PRECONDITION_FAILED":
		return "Hetzner does not accept this order through the API – place it on the website or enable ordering first (Robot → Settings → Web service and app settings → Ordering)"
	}
	return fmt.Sprintf("Hetzner Robot: %s (%s, HTTP %d)", e.Message, e.Code, e.Status)
}

func isNotFound(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == http.StatusNotFound
}

// Client talks to the Robot web service.
type Client struct {
	base, user, password string
	http                 *http.Client
	authFailed           error
	clockOffset          atomic.Int64 // Hetzner's clock minus ours, in nanoseconds
}

// Now is the current time by Hetzner's clock (the PC's may be wrong, and
// finding a lost order again depends on comparable times).
func (c *Client) Now() time.Time { return time.Now().Add(time.Duration(c.clockOffset.Load())).UTC() }

// NewClient returns a client for the web service login. baseURL "" means the
// real service; anything else must be HTTPS or local (tests).
func NewClient(baseURL, user, password string) (*Client, error) {
	if strings.TrimSpace(user) == "" || password == "" {
		return nil, ErrNoCredentials
	}
	if baseURL == "" {
		baseURL = DefaultURL
	}
	u, err := url.Parse(baseURL)
	if err != nil {
		return nil, fmt.Errorf("invalid Robot URL: %w", err)
	}
	ip := net.ParseIP(u.Hostname())
	if u.Scheme != "https" && (ip == nil || !ip.IsLoopback()) {
		return nil, fmt.Errorf("refusing to send the Robot login unencrypted to %s", u.Host)
	}
	return &Client{
		base: strings.TrimRight(baseURL, "/"), user: strings.TrimSpace(user), password: password,
		http: &http.Client{
			Timeout: 60 * time.Second,
			// One connection per request and no redirects: nothing below this
			// layer may send a request (an order!) a second time.
			Transport:     &http.Transport{Proxy: http.ProxyFromEnvironment, DisableKeepAlives: true},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// call sends one request and decodes the JSON answer into out (may be nil).
func (c *Client) call(ctx context.Context, method, path string, form url.Values, out any) error {
	if c.authFailed != nil {
		return c.authFailed
	}
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	req.SetBasicAuth(c.user, c.password)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("hetzner Robot not reachable: %w", err)
	}
	defer resp.Body.Close()
	if d, err := http.ParseTime(resp.Header.Get("Date")); err == nil {
		c.clockOffset.Store(int64(time.Until(d)))
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return fmt.Errorf("read Hetzner Robot answer: %w", err)
	}
	if resp.StatusCode/100 != 2 {
		ae := &APIError{Status: resp.StatusCode, Code: "HTTP", Message: http.StatusText(resp.StatusCode), Path: path}
		var e struct {
			Error struct{ Code, Message string } `json:"error"`
		}
		if json.Unmarshal(raw, &e) == nil && e.Error.Code != "" {
			ae.Code, ae.Message = e.Error.Code, e.Error.Message
		}
		if ae.Status == http.StatusUnauthorized {
			c.authFailed = ae
		}
		return ae
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("unexpected answer from Hetzner Robot: %w", err)
	}
	return nil
}

// Server is one dedicated server of the account.
type Server struct {
	Number    int    `json:"server_number"`
	Name      string `json:"server_name"`
	IP        string `json:"server_ip"`
	Product   string `json:"product"`
	DC        string `json:"dc"`
	Status    string `json:"status"`
	Cancelled bool   `json:"cancelled"`
	PaidUntil string `json:"paid_until"`
	Reset     bool   `json:"reset"`
	Rescue    bool   `json:"rescue"`
}

// Servers lists the servers of the account.
func (c *Client) Servers(ctx context.Context) ([]Server, error) {
	var raw []struct {
		Server Server `json:"server"`
	}
	if err := c.call(ctx, http.MethodGet, "/server", nil, &raw); err != nil {
		if isNotFound(err) {
			return nil, nil // Robot answers 404 for an account without servers
		}
		return nil, err
	}
	out := make([]Server, 0, len(raw))
	for _, s := range raw {
		out = append(out, s.Server)
	}
	return out, nil
}

// Server returns one server.
func (c *Client) Server(ctx context.Context, number int) (Server, error) {
	var raw struct {
		Server Server `json:"server"`
	}
	// The detail answer has reset/rescue availability, the list does not.
	err := c.call(ctx, http.MethodGet, "/server/"+strconv.Itoa(number), nil, &raw)
	return raw.Server, err
}

type sshKey struct {
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"`
	Data        string `json:"data"`
}

// EnsureKey makes sure the public key is stored in Robot and returns its fingerprint.
func (c *Client) EnsureKey(ctx context.Context, publicKey string) (string, error) {
	want := keyBlob(publicKey)
	if want == "" {
		return "", fmt.Errorf("not a public SSH key")
	}
	find := func() (string, error) {
		var raw []struct {
			Key sshKey `json:"key"`
		}
		if err := c.call(ctx, http.MethodGet, "/key", nil, &raw); err != nil && !isNotFound(err) {
			return "", err
		}
		for _, k := range raw {
			if keyBlob(k.Key.Data) == want {
				return k.Key.Fingerprint, nil
			}
		}
		return "", nil
	}
	if fp, err := find(); err != nil || fp != "" {
		return fp, err
	}
	var raw struct {
		Key sshKey `json:"key"`
	}
	err := c.call(ctx, http.MethodPost, "/key", url.Values{"name": {"proxkube"}, "data": {strings.TrimSpace(publicKey)}}, &raw)
	if err != nil {
		return "", fmt.Errorf("store SSH key in Robot: %w", err)
	}
	return raw.Key.Fingerprint, nil
}

// keyBlob returns the base64 part of an OpenSSH public key.
func keyBlob(line string) string {
	f := strings.Fields(line)
	if len(f) < 2 || (!strings.HasPrefix(f[0], "ssh-") && !strings.HasPrefix(f[0], "ecdsa-")) {
		return ""
	}
	return f[1]
}

var md5Fingerprint = regexp.MustCompile(`(?i)\b[0-9a-f]{2}(?::[0-9a-f]{2}){15}\b`)

// ActivateRescue switches the next boot of the server to the rescue system with
// the given key and returns the MD5 fingerprints of its host keys, when Robot
// knows them.
func (c *Client) ActivateRescue(ctx context.Context, number int, keyFingerprint string) ([]string, error) {
	path := fmt.Sprintf("/boot/%d/rescue", number)
	var state struct {
		Rescue struct {
			Active bool `json:"active"`
		} `json:"rescue"`
	}
	if err := c.call(ctx, http.MethodGet, path, nil, &state); err != nil {
		return nil, err
	}
	if state.Rescue.Active { // possibly activated with another key
		if err := c.call(ctx, http.MethodDelete, path, nil, nil); err != nil {
			return nil, err
		}
	}
	var raw struct {
		Rescue struct {
			HostKey json.RawMessage `json:"host_key"`
		} `json:"rescue"`
	}
	form := url.Values{"os": {"linux"}, "authorized_key[]": {keyFingerprint}}
	if err := c.call(ctx, http.MethodPost, path, form, &raw); err != nil {
		return nil, err
	}
	return md5Fingerprint.FindAllString(string(raw.Rescue.HostKey), -1), nil
}

// Reset presses the reset button of the server.
func (c *Client) Reset(ctx context.Context, number int) error {
	return c.call(ctx, http.MethodPost, fmt.Sprintf("/reset/%d", number), url.Values{"type": {"hw"}}, nil)
}
