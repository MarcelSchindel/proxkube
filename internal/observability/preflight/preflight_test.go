package preflight

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

// ─── helpers ──────────────────────────────────────────────────────────────────

// cfgWithEnv returns a minimal Config whose RawEnv is populated from the given
// key/value pairs.
func cfgWithEnv(pairs ...string) core.Config {
	if len(pairs)%2 != 0 {
		panic("cfgWithEnv: pairs must be even")
	}
	raw := map[string]string{}
	for i := 0; i < len(pairs); i += 2 {
		raw[pairs[i]] = pairs[i+1]
	}
	return core.Config{
		ClusterName: "testcluster",
		LogDir:      os.TempDir(),
		RawEnv:      raw,
	}
}

// itemsSelected returns an []Item slice with the named addons selected and
// not yet installed.
func itemsSelected(names ...string) []Item {
	items := make([]Item, len(names))
	for i, n := range names {
		items[i] = Item{Name: n, Selected: true, Installed: false}
	}
	return items
}

// ─── RunChecks — no items ─────────────────────────────────────────────────────

func TestRunChecks_NoItems(t *testing.T) {
	results := RunChecks(cfgWithEnv(), nil)
	if len(results) != 1 {
		t.Fatalf("expected 1 result for no items, got %d", len(results))
	}
	r := results[0]
	if r.Status != StatusOK {
		t.Errorf("status = %v, want StatusOK", r.Status)
	}
	if r.Name == "" {
		t.Error("result Name should not be empty")
	}
}

func TestRunChecks_EmptySlice(t *testing.T) {
	results := RunChecks(cfgWithEnv(), []Item{})
	if len(results) != 1 {
		t.Fatalf("expected 1 result for empty items, got %d", len(results))
	}
	if results[0].Status != StatusOK {
		t.Errorf("status = %v, want StatusOK", results[0].Status)
	}
}

// ─── RunChecks — addons selected but none requiring external credentials ──────

func TestRunChecks_NoCredsRequired(t *testing.T) {
	// metallb and metrics-server don't need external API credentials.
	items := []Item{
		{Name: "metallb", Selected: true, Installed: false},
		{Name: "metrics-server", Selected: true, Installed: false},
	}
	results := RunChecks(cfgWithEnv(), items)
	if len(results) != 1 {
		t.Fatalf("expected 1 result (no-creds), got %d", len(results))
	}
	if results[0].Status != StatusOK {
		t.Errorf("status = %v, want StatusOK", results[0].Status)
	}
}

func TestRunChecks_AlreadyInstalledNotChecked(t *testing.T) {
	// Even if an addon that requires creds is in the list, if Installed=true it
	// should be excluded from checks → no-credentials result expected.
	items := []Item{
		{Name: "external-dns", Selected: true, Installed: true},
	}
	results := RunChecks(cfgWithEnv(), items)
	if len(results) != 1 {
		t.Fatalf("expected 1 result (already installed), got %d", len(results))
	}
	if results[0].Status != StatusOK {
		t.Errorf("status = %v, want StatusOK", results[0].Status)
	}
}

// ─── Cloudflare — mock HTTP ───────────────────────────────────────────────────

// buildCFPayload creates the JSON that Cloudflare's /user/tokens/verify endpoint
// returns.
func buildCFPayload(success bool, status string, errMsg string) []byte {
	type errEntry struct {
		Message string `json:"message"`
	}
	type resultBlock struct {
		Status string `json:"status"`
	}
	type payload struct {
		Success bool        `json:"success"`
		Result  resultBlock `json:"result"`
		Errors  []errEntry  `json:"errors"`
	}
	p := payload{Success: success, Result: resultBlock{Status: status}}
	if errMsg != "" {
		p.Errors = append(p.Errors, errEntry{Message: errMsg})
	}
	b, _ := json.Marshal(p)
	return b
}

func TestRunChecks_Cloudflare_OK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write(buildCFPayload(true, "active", ""))
	}))
	defer srv.Close()

	// Patch the URL used by checkCloudflareToken by calling it directly with a
	// custom client pointed at the test server.
	cfg := cfgWithEnv("CLOUDFLARE_API_TOKEN", "test-token")
	client := &http.Client{}

	// We need to redirect the real CF URL to our test server. Do this by
	// constructing a transport that rewrites the host.
	client.Transport = rewriteHostTransport(srv.URL)

	r := checkCloudflareToken(cfg, client)
	if r.Status != StatusOK {
		t.Errorf("status = %v, want StatusOK; detail: %s", r.Status, r.Detail)
	}
}

func TestRunChecks_Cloudflare_Invalid(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write(buildCFPayload(false, "disabled", "This API Token is not valid"))
	}))
	defer srv.Close()

	cfg := cfgWithEnv("CLOUDFLARE_API_TOKEN", "bad-token")
	client := &http.Client{Transport: rewriteHostTransport(srv.URL)}

	r := checkCloudflareToken(cfg, client)
	if r.Status != StatusInvalid {
		t.Errorf("status = %v, want StatusInvalid; detail: %s", r.Status, r.Detail)
	}
	if r.Detail == "" {
		t.Error("expected non-empty detail for invalid token")
	}
}

func TestRunChecks_Cloudflare_HTTPError(t *testing.T) {
	// Server returns 403 with no body.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()

	cfg := cfgWithEnv("CLOUDFLARE_API_TOKEN", "forbidden-token")
	client := &http.Client{Transport: rewriteHostTransport(srv.URL)}

	r := checkCloudflareToken(cfg, client)
	if r.Status != StatusInvalid {
		t.Errorf("status = %v, want StatusInvalid; detail: %s", r.Status, r.Detail)
	}
}

func TestRunChecks_Cloudflare_Missing(t *testing.T) {
	// No CLOUDFLARE_API_TOKEN set.
	cfg := cfgWithEnv()
	r := checkCloudflareToken(cfg, &http.Client{})
	if r.Status != StatusMissing {
		t.Errorf("status = %v, want StatusMissing; detail: %s", r.Status, r.Detail)
	}
}

func TestRunChecks_Cloudflare_NetworkError(t *testing.T) {
	// Point at a server that's immediately closed.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	srv.Close() // closed before the request arrives

	cfg := cfgWithEnv("CLOUDFLARE_API_TOKEN", "any-token")
	client := &http.Client{Transport: rewriteHostTransport(srv.URL)}

	r := checkCloudflareToken(cfg, client)
	if r.Status != StatusError {
		t.Errorf("status = %v, want StatusError; detail: %s", r.Status, r.Detail)
	}
}

// ─── Tailscale — mock HTTP ────────────────────────────────────────────────────

func TestRunChecks_Tailscale_OK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"access_token":"tok","token_type":"bearer"}`))
	}))
	defer srv.Close()

	cfg := cfgWithEnv(
		"TAILSCALE_OAUTH_CLIENT_ID", "client-id",
		"TAILSCALE_OAUTH_CLIENT_SECRET", "client-secret",
	)
	client := &http.Client{Transport: rewriteHostTransport(srv.URL)}

	r := checkTailscaleOAuth(cfg, client)
	if r.Status != StatusOK {
		t.Errorf("status = %v, want StatusOK; detail: %s", r.Status, r.Detail)
	}
}

func TestRunChecks_Tailscale_Invalid(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`invalid client_id`))
	}))
	defer srv.Close()

	cfg := cfgWithEnv(
		"TAILSCALE_OAUTH_CLIENT_ID", "bad-id",
		"TAILSCALE_OAUTH_CLIENT_SECRET", "bad-secret",
	)
	client := &http.Client{Transport: rewriteHostTransport(srv.URL)}

	r := checkTailscaleOAuth(cfg, client)
	if r.Status != StatusInvalid {
		t.Errorf("status = %v, want StatusInvalid; detail: %s", r.Status, r.Detail)
	}
}

func TestRunChecks_Tailscale_Missing(t *testing.T) {
	// Neither ID nor secret set.
	cfg := cfgWithEnv()
	r := checkTailscaleOAuth(cfg, &http.Client{})
	if r.Status != StatusMissing {
		t.Errorf("status = %v, want StatusMissing; detail: %s", r.Status, r.Detail)
	}
}

func TestRunChecks_Tailscale_MissingSecret(t *testing.T) {
	// ID set but no secret.
	cfg := cfgWithEnv("TAILSCALE_OAUTH_CLIENT_ID", "only-id")
	r := checkTailscaleOAuth(cfg, &http.Client{})
	if r.Status != StatusMissing {
		t.Errorf("status = %v, want StatusMissing; detail: %s", r.Status, r.Detail)
	}
}

func TestRunChecks_Tailscale_NetworkError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	srv.Close()

	cfg := cfgWithEnv(
		"TAILSCALE_OAUTH_CLIENT_ID", "id",
		"TAILSCALE_OAUTH_CLIENT_SECRET", "secret",
	)
	client := &http.Client{Transport: rewriteHostTransport(srv.URL)}

	r := checkTailscaleOAuth(cfg, client)
	if r.Status != StatusError {
		t.Errorf("status = %v, want StatusError; detail: %s", r.Status, r.Detail)
	}
}

// ─── cert-manager / TLS backup ────────────────────────────────────────────────

func TestCheckTLSBackup_ValidFile(t *testing.T) {
	dir := t.TempDir()
	cfg := core.Config{
		ClusterName: "mycluster",
		LogDir:      dir,
	}
	backupPath := filepath.Join(dir, "mycluster-wildcard-tls.yaml")
	content := "TLS_CRT=abc123\nTLS_KEY=def456\n"
	if err := os.WriteFile(backupPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write backup: %v", err)
	}

	r := checkTLSBackup(cfg)
	if r.Status != StatusOK {
		t.Errorf("status = %v, want StatusOK; detail: %s", r.Status, r.Detail)
	}
}

func TestCheckTLSBackup_MissingFile(t *testing.T) {
	cfg := core.Config{
		ClusterName: "mycluster",
		LogDir:      t.TempDir(),
	}
	r := checkTLSBackup(cfg)
	if r.Status != StatusMissing {
		t.Errorf("status = %v, want StatusMissing; detail: %s", r.Status, r.Detail)
	}
}

func TestCheckTLSBackup_IncompleteMissingKey(t *testing.T) {
	dir := t.TempDir()
	cfg := core.Config{ClusterName: "mycluster", LogDir: dir}
	backupPath := filepath.Join(dir, "mycluster-wildcard-tls.yaml")
	// Only TLS_CRT, no TLS_KEY.
	if err := os.WriteFile(backupPath, []byte("TLS_CRT=abc\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	r := checkTLSBackup(cfg)
	if r.Status != StatusMissing {
		t.Errorf("status = %v, want StatusMissing (incomplete backup); detail: %s", r.Status, r.Detail)
	}
}

func TestCheckTLSBackup_IncompleteMissingCrt(t *testing.T) {
	dir := t.TempDir()
	cfg := core.Config{ClusterName: "mycluster", LogDir: dir}
	backupPath := filepath.Join(dir, "mycluster-wildcard-tls.yaml")
	// Only TLS_KEY, no TLS_CRT.
	if err := os.WriteFile(backupPath, []byte("TLS_KEY=def\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	r := checkTLSBackup(cfg)
	if r.Status != StatusMissing {
		t.Errorf("status = %v, want StatusMissing (incomplete backup); detail: %s", r.Status, r.Detail)
	}
}

func TestCheckTLSBackup_EmptyFile(t *testing.T) {
	dir := t.TempDir()
	cfg := core.Config{ClusterName: "mycluster", LogDir: dir}
	backupPath := filepath.Join(dir, "mycluster-wildcard-tls.yaml")
	if err := os.WriteFile(backupPath, []byte(""), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	r := checkTLSBackup(cfg)
	if r.Status != StatusMissing {
		t.Errorf("status = %v, want StatusMissing for empty backup; detail: %s", r.Status, r.Detail)
	}
}

// ─── RunChecks integration — multiple addons ──────────────────────────────────

func TestRunChecks_CertManagerAndTailscale(t *testing.T) {
	// Selecting cert-manager triggers both Cloudflare check and TLS backup check.
	// Selecting tailscale triggers Tailscale OAuth check.
	// With all credentials missing and no backup file, we expect 3 results all
	// with StatusMissing (the checks run but creds/files are absent).
	cfg := cfgWithEnv() // no credentials
	items := itemsSelected("cert-manager", "tailscale")

	results := RunChecks(cfg, items)
	// cert-manager → cloudflare + tls backup; tailscale → oauth → 3 checks total
	if len(results) != 3 {
		t.Fatalf("expected 3 results, got %d: %+v", len(results), results)
	}
	for _, r := range results {
		if r.Status == StatusOK {
			t.Errorf("result %q has StatusOK but no credentials were provided", r.Name)
		}
	}
}

func TestRunChecks_ExternalDNS_NoCreds(t *testing.T) {
	cfg := cfgWithEnv()
	items := itemsSelected("external-dns")
	results := RunChecks(cfg, items)
	// external-dns → cloudflare only → 1 check
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	if results[0].Status != StatusMissing {
		t.Errorf("expected StatusMissing for missing CF token, got %v", results[0].Status)
	}
}

// ─── rewriteHostTransport ────────────────────────────────────────────────────

// rewriteHostTransport returns an http.RoundTripper that rewrites every
// request's URL host to the host portion of targetBase, allowing tests to
// redirect real-URL calls to a local httptest server.
type hostRewriteTransport struct {
	targetScheme string
	targetHost   string
}

func rewriteHostTransport(targetBase string) http.RoundTripper {
	// targetBase looks like "http://127.0.0.1:PORT"
	// Strip the scheme.
	scheme := "http"
	host := targetBase
	if len(host) >= 7 && host[:7] == "http://" {
		host = host[7:]
	} else if len(host) >= 8 && host[:8] == "https://" {
		scheme = "https"
		host = host[8:]
	}
	return &hostRewriteTransport{targetScheme: scheme, targetHost: host}
}

func (t *hostRewriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.URL.Scheme = t.targetScheme
	clone.URL.Host = t.targetHost
	return http.DefaultTransport.RoundTrip(clone)
}
