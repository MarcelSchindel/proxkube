package lifecycle

// oci.go — fetch the list of chart tags from an OCI registry.
// Only ghcr.io is exercised today (woodpecker), but the implementation also
// handles docker.io and any registry using the standard OAuth bearer flow
// described in the OCI distribution spec.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const ociHTTPTimeout = 8 * time.Second

// FetchOCIChartTags returns the list of tags published under the OCI chart
// reference (e.g. "oci://ghcr.io/woodpecker-ci/helm/woodpecker").
// When the registry requires a bearer token it follows the 401
// Www-Authenticate challenge to obtain an anonymous pull token.
func FetchOCIChartTags(ociRef string) ([]string, error) {
	ref := strings.TrimPrefix(strings.TrimSpace(ociRef), "oci://")
	if ref == "" {
		return nil, fmt.Errorf("empty oci ref")
	}
	slash := strings.IndexByte(ref, '/')
	if slash < 0 {
		return nil, fmt.Errorf("oci ref missing repository: %s", ociRef)
	}
	host := ref[:slash]
	repo := ref[slash+1:]

	resp, err := ociRequest(http.MethodGet, fmt.Sprintf("https://%s/v2/%s/tags/list?n=200", host, repo), "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("oci tags list: status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, err
	}
	var payload struct {
		Tags []string `json:"tags"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("parse tags: %w", err)
	}
	return payload.Tags, nil
}

// ociRequest asks a registry, with an anonymous token if it wants one.
func ociRequest(method, url, accept string) (*http.Response, error) {
	hc := &http.Client{Timeout: ociHTTPTimeout}
	token := ""
	for {
		req, err := http.NewRequest(method, url, http.NoBody)
		if err != nil {
			return nil, err
		}
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := hc.Do(req)
		if err != nil || resp.StatusCode != http.StatusUnauthorized || token != "" {
			return resp, err
		}
		resp.Body.Close()
		if token, err = fetchOCIAnonymousToken(hc, resp.Header.Get("Www-Authenticate")); err != nil {
			return nil, fmt.Errorf("oci auth: %w", err)
		}
	}
}

// ImageDigest returns what a tag points to now, such as sha256:….
func ImageDigest(image string) (string, error) {
	host, rest, ok := strings.Cut(image, "/")
	if !ok || !strings.ContainsAny(host, ".:") && host != "localhost" {
		host, rest = "docker.io", image
	}
	if host == "docker.io" {
		host = "registry-1.docker.io"
		if !strings.Contains(rest, "/") {
			rest = "library/" + rest
		}
	}
	repo, tag := rest, "latest"
	if i := strings.LastIndex(rest, ":"); i > strings.LastIndex(rest, "/") {
		repo, tag = rest[:i], rest[i+1:]
	}
	resp, err := ociRequest(http.MethodHead, fmt.Sprintf("https://%s/v2/%s/manifests/%s", host, repo, tag),
		"application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json")
	if err != nil {
		return "", err
	}
	resp.Body.Close()
	d := resp.Header.Get("Docker-Content-Digest")
	if resp.StatusCode != http.StatusOK || d == "" {
		return "", fmt.Errorf("%s: the registry answers %s", image, resp.Status)
	}
	return d, nil
}

// fetchOCIAnonymousToken parses a Www-Authenticate "Bearer realm=... service=... scope=..."
// challenge and requests a short-lived anonymous pull token from the realm.
func fetchOCIAnonymousToken(hc *http.Client, challenge string) (string, error) {
	const prefix = "Bearer "
	if !strings.HasPrefix(challenge, prefix) {
		return "", fmt.Errorf("unsupported auth scheme: %q", challenge)
	}
	params := map[string]string{}
	for _, part := range splitAuthParams(challenge[len(prefix):]) {
		eq := strings.IndexByte(part, '=')
		if eq < 0 {
			continue
		}
		k := strings.TrimSpace(part[:eq])
		v := strings.Trim(strings.TrimSpace(part[eq+1:]), `"`)
		params[k] = v
	}
	realm := params["realm"]
	if realm == "" {
		return "", fmt.Errorf("challenge missing realm: %q", challenge)
	}
	req, err := http.NewRequest(http.MethodGet, realm, nil)
	if err != nil {
		return "", err
	}
	q := req.URL.Query()
	if v := params["service"]; v != "" {
		q.Set("service", v)
	}
	if v := params["scope"]; v != "" {
		q.Set("scope", v)
	}
	req.URL.RawQuery = q.Encode()

	resp, err := hc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("token endpoint status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return "", err
	}
	var tok struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(body, &tok); err != nil {
		return "", err
	}
	if tok.Token != "" {
		return tok.Token, nil
	}
	if tok.AccessToken != "" {
		return tok.AccessToken, nil
	}
	return "", fmt.Errorf("token endpoint returned empty token")
}

// splitAuthParams splits an OAuth Www-Authenticate parameter list on commas
// that are not inside double quotes.
func splitAuthParams(s string) []string {
	var out []string
	var b strings.Builder
	inQuotes := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '"' {
			inQuotes = !inQuotes
		}
		if c == ',' && !inQuotes {
			out = append(out, b.String())
			b.Reset()
			continue
		}
		b.WriteByte(c)
	}
	if b.Len() > 0 {
		out = append(out, b.String())
	}
	return out
}
