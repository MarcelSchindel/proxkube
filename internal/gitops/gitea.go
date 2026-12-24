package gitops

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"k8s.io/client-go/kubernetes"
)

// GiteaClient is an authenticated Gitea API client.
// It can route requests directly over HTTP, via the k8s api-proxy, or via
// kubectl exec (for environments where the cluster endpoint is unreachable).
type GiteaClient struct {
	BaseURL string
	HTTP    *http.Client
	Token   string
	Login   string
	Kube    *kubernetes.Clientset
	Cfg     core.Config
	Debug   bool
	deps    *Deps
}

// EnsureToken creates or refreshes the "proxkube-gitops" API token for user/pass.
func (g *GiteaClient) EnsureToken(user, pass string) error {
	loginResp, err := g.Request("GET", "/api/v1/user", nil, user, pass)
	if err != nil {
		return err
	}
	authUser := strings.TrimSpace(loginResp["login"])
	if authUser == "" {
		authUser = strings.TrimSpace(user)
	}
	g.Login = authUser

	_, _ = g.Request("DELETE", "/api/v1/users/"+authUser+"/tokens/proxkube-gitops", nil, user, pass)
	body := map[string]any{
		"name": "proxkube-gitops",
		"scopes": []string{
			"read:repository", "write:repository", "write:organization", "write:user",
		},
	}
	resp, err := g.Request("POST", "/api/v1/users/"+authUser+"/tokens", body, user, pass)
	if err != nil {
		return err
	}
	token := strings.TrimSpace(resp["sha1"])
	if token == "" {
		return fmt.Errorf("gitea token create failed: missing sha1 in response")
	}
	g.Token = token
	return nil
}

// ResolveLoginWithToken validates an existing token and stores the login name.
func (g *GiteaClient) ResolveLoginWithToken() error {
	resp, err := g.Request("GET", "/api/v1/user", nil, "", "")
	if err != nil {
		return err
	}
	login := strings.TrimSpace(resp["login"])
	if login == "" {
		return fmt.Errorf("token auth succeeded but login field missing")
	}
	g.Login = login
	return nil
}

// EnsureOrg creates the Gitea organisation if it does not already exist.
func (g *GiteaClient) EnsureOrg(org string) error {
	resp, _ := g.Request("GET", "/api/v1/orgs/"+org, nil, "", "")
	if strings.TrimSpace(resp["name"]) == org {
		return nil
	}
	_, err := g.Request("POST", "/api/v1/orgs", map[string]any{
		"username":   org,
		"visibility": "private",
	}, "", "")
	return err
}

// EnsureRepo creates the Gitea repository if it does not already exist.
func (g *GiteaClient) EnsureRepo(org, repo string) error {
	resp, _ := g.Request("GET", "/api/v1/repos/"+org+"/"+repo, nil, "", "")
	if strings.TrimSpace(resp["name"]) == repo {
		return nil
	}
	_, err := g.Request("POST", "/api/v1/orgs/"+org+"/repos", map[string]any{
		"name":           repo,
		"private":        true,
		"auto_init":      true,
		"default_branch": "main",
	}, "", "")
	return err
}

// UpsertFile creates or updates a file in the Gitea repository.
func (g *GiteaClient) UpsertFile(org, repo, path, content, message string, opts SetupOptions, stats *RepoSyncStats) error {
	existing, _ := g.Request("GET", "/api/v1/repos/"+org+"/"+repo+"/contents/"+path, nil, "", "")
	sha := strings.TrimSpace(existing["sha"])
	if sha != "" {
		if skip, err := g.upsertFileExisting(repo, path, content, existing["content"], opts, stats); skip {
			return err
		}
	} else if opts.ReportOnly {
		fmt.Printf("    - report-only: would create %s/%s\n", repo, path)
		if stats != nil {
			stats.Created++
		}
		return nil
	}
	return g.upsertFileWrite(org, repo, path, content, message, sha, stats)
}

func (g *GiteaClient) upsertFileExisting(repo, path, newContent, rawExisting string, opts SetupOptions, stats *RepoSyncStats) (bool, error) {
	oldContent := DecodeGiteaContent(rawExisting)
	if strings.TrimSpace(oldContent) == strings.TrimSpace(newContent) {
		if stats != nil {
			stats.Unchanged++
		}
		return true, nil
	}
	switch opts.SyncMode {
	case "preserve":
		fmt.Printf("    - preserve: keep existing %s/%s\n", repo, path)
		if stats != nil {
			stats.Skipped++
		}
		return true, nil
	case "prompt":
		fmt.Printf("    - diff detected in %s/%s, overwrite? [y/N]: ", repo, path)
		var in string
		_, _ = fmt.Fscanln(os.Stdin, &in)
		in = strings.TrimSpace(strings.ToLower(in))
		if in != "y" && in != "yes" {
			if stats != nil {
				stats.Skipped++
			}
			return true, nil
		}
	}
	if opts.ReportOnly {
		fmt.Printf("    - report-only: would update %s/%s\n", repo, path)
		if stats != nil {
			stats.Updated++
		}
		return true, nil
	}
	return false, nil
}

func (g *GiteaClient) upsertFileWrite(org, repo, path, content, message, sha string, stats *RepoSyncStats) error {
	body := map[string]any{
		"message": message,
		"content": base64.StdEncoding.EncodeToString([]byte(content)),
	}
	method := "POST"
	urlPath := "/api/v1/repos/" + org + "/" + repo + "/contents/" + path
	if sha != "" {
		body["sha"] = sha
		method = "PUT"
	}
	_, err := g.Request(method, urlPath, body, "", "")
	if err == nil && stats != nil {
		if sha == "" {
			stats.Created++
		} else {
			stats.Updated++
		}
	}
	return err
}

// DecodeGiteaContent base64-decodes a Gitea API file content field.
func DecodeGiteaContent(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	b, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return ""
	}
	return string(b)
}

// Request performs a Gitea API request and returns the JSON response as a
// flat string map.  It routes via kubectl exec when the base URL starts with
// "k8s-proxy://".
func (g *GiteaClient) Request(method, path string, body any, basicUser, basicPass string) (map[string]string, error) {
	if g.Debug {
		authMode := "none"
		switch {
		case basicUser != "":
			authMode = "basic"
		case g.Token != "":
			authMode = "token"
		}
		fmt.Printf("[gitops-debug] gitea request %s %s%s auth=%s\n", method, g.BaseURL, path, authMode)
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(g.BaseURL)), "k8s-proxy://") {
		return g.requestViaExec(method, path, body, basicUser, basicPass)
	}
	var r io.Reader
	if body != nil {
		j, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		r = bytes.NewReader(j)
	}
	req, err := http.NewRequest(method, g.BaseURL+path, r)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if basicUser != "" {
		req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(basicUser+":"+basicPass)))
	} else if g.Token != "" {
		req.Header.Set("Authorization", "token "+g.Token)
	}
	res, err := g.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	out := map[string]string{}
	_ = json.Unmarshal(b, &out)
	if res.StatusCode >= 300 {
		msg := strings.TrimSpace(out["message"])
		if msg == "" {
			msg = strings.TrimSpace(string(b))
		}
		return out, fmt.Errorf("gitea api %s %s failed: %s", method, path, msg)
	}
	if g.Debug {
		fmt.Printf("[gitops-debug] gitea response %s %s -> %d\n", method, path, res.StatusCode)
	}
	return out, nil
}

// requestViaExec runs the Gitea API call via curl inside the Gitea pod.
func (g *GiteaClient) requestViaExec(method, path string, body any, basicUser, basicPass string) (map[string]string, error) {
	args := []string{
		"exec", "-n", "gitea", "deploy/gitea", "-c", "gitea", "--",
		"curl", "-s", "-w", "\n%{http_code}", "-X", strings.ToUpper(method),
		"-H", "Content-Type: application/json",
	}
	if basicUser != "" {
		args = append(args, "-u", basicUser+":"+basicPass)
	} else if g.Token != "" {
		args = append(args, "-H", "Authorization: token "+g.Token)
	}
	if body != nil {
		j, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		args = append(args, "-d", string(j))
	}
	args = append(args, "http://localhost:3000"+path)

	if g.Debug {
		fmt.Printf("[gitops-debug] exec curl %s http://localhost:3000%s user=%s\n", method, path, basicUser)
	}

	out, err := g.deps.KubectlRunTimeout(g.Cfg, args...)
	if err != nil {
		return nil, fmt.Errorf("exec curl %s %s failed: %w", method, path, err)
	}
	i := strings.LastIndex(out, "\n")
	var statusCode, rawBody string
	if i >= 0 {
		statusCode = strings.TrimSpace(out[i+1:])
		rawBody = strings.TrimSpace(out[:i])
	} else {
		statusCode = strings.TrimSpace(out)
	}

	result := map[string]string{}
	_ = json.Unmarshal([]byte(rawBody), &result)
	if statusCode >= "300" || statusCode == "" {
		msg := strings.TrimSpace(result["message"])
		if msg == "" {
			msg = rawBody
		}
		if statusCode == "" {
			statusCode = "?"
		}
		return result, fmt.Errorf("gitea api %s %s failed (HTTP %s): %s", method, path, statusCode, msg)
	}
	return result, nil
}

// HTTPClientGiteaTimeout is the default timeout for Gitea API calls.
const HTTPClientGiteaTimeout = 20 * time.Second

// giteaBase64Encode returns the standard base64 encoding of s, as expected by
// the Gitea contents API.  Used by setup.go (same package) to avoid re-importing
// encoding/base64 there.
func giteaBase64Encode(s string) string {
	return base64.StdEncoding.EncodeToString([]byte(s))
}
