package gitops

// repo.go – the repository in Gitea. All calls go through the pod of Gitea, so
// it needs no address, and the token is handed over on stdin.

import (
	"bytes"
	"context"
	"crypto/sha1" //nolint:gosec // the ids of Git are SHA-1
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	org      = "proxkube"
	repoName = "cluster"
	branch   = "main"
	repoAPI  = "/repos/" + org + "/" + repoName
	// RepoURL is where Argo CD finds the repository.
	RepoURL = "http://gitea-http.gitea.svc.cluster.local:3000/" + org + "/" + repoName + ".git"
)

var errNotFound = errors.New("not found")

// execFunc runs a program in the container of Gitea.
type execFunc func(ctx context.Context, stdin io.Reader, argv ...string) (string, error)

type repo struct {
	exec  execFunc
	token string
}

const callScript = `IFS= read -r auth
if [ "$1" = GET ]; then set -- "$1" "$2"; else set -- "$1" "$2" --data-binary @-; fi
m=$1; u=$2; shift 2
exec curl -s -m 60 -w '\n%{http_code}' -X "$m" -H 'Content-Type: application/json' -H "$auth" "$@" "http://localhost:3000/api/v1$u"`

func (r *repo) call(ctx context.Context, method, path string, body, into any) error {
	var in bytes.Buffer
	in.WriteString("Authorization: token " + r.token + "\n")
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		in.Write(b)
	}
	out, err := r.exec(ctx, &in, "sh", "-c", callScript, "gitea-api", method, path)
	if err != nil {
		return fmt.Errorf("gitea: %w", err)
	}
	i := strings.LastIndex(strings.TrimRight(out, "\n"), "\n")
	code, _ := strconv.Atoi(strings.TrimSpace(out[i+1:]))
	text := strings.TrimSpace(out[:max(i, 0)])
	switch {
	case code == 404:
		return errNotFound
	case code < 200 || code > 299:
		var e struct{ Message string }
		_ = json.Unmarshal([]byte(text), &e)
		if e.Message == "" {
			e.Message = text
		}
		return fmt.Errorf("gitea %s %s: %d %s", method, path, code, e.Message)
	case into == nil:
		return nil
	}
	return json.Unmarshal([]byte(text), into)
}

// ensure creates the organisation and the repository, both private.
func (r *repo) ensure(ctx context.Context) error {
	err := r.call(ctx, "GET", "/orgs/"+org, nil, nil)
	if errors.Is(err, errNotFound) {
		err = r.call(ctx, "POST", "/orgs", map[string]any{"username": org, "visibility": "private"}, nil)
	}
	if err != nil {
		return err
	}
	err = r.call(ctx, "GET", repoAPI, nil, nil)
	if errors.Is(err, errNotFound) {
		err = r.call(ctx, "POST", "/orgs/"+org+"/repos", map[string]any{
			"name": repoName, "private": true, "auto_init": true, "default_branch": branch,
			"description": "What runs in the cluster. Written by proxkube, applied by Argo CD.",
		}, nil)
	}
	return err
}

// tree returns the files at a revision with the id of their content.
func (r *repo) tree(ctx context.Context, rev string) (map[string]string, error) {
	var t struct {
		Tree []struct{ Path, Type, SHA string }
	}
	if err := r.call(ctx, "GET", repoAPI+"/git/trees/"+url.PathEscape(rev)+"?recursive=1&per_page=1000", nil, &t); err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, f := range t.Tree {
		if f.Type == "blob" {
			out[f.Path] = f.SHA
		}
	}
	return out, nil
}

// file returns a file and the id of its content.
func (r *repo) file(ctx context.Context, path, rev string) (text, sha string, err error) {
	var f struct{ Content, SHA string }
	if err := r.call(ctx, "GET", repoAPI+"/contents/"+path+"?ref="+url.QueryEscape(rev), nil, &f); err != nil {
		return "", "", err
	}
	b, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(f.Content, "\n", ""))
	return string(b), f.SHA, err
}

func blobSHA(text string) string {
	h := sha1.New() //nolint:gosec // the ids of Git are SHA-1
	fmt.Fprintf(h, "blob %d\x00%s", len(text), text)
	return fmt.Sprintf("%x", h.Sum(nil))
}

// change is a file to write, or to delete if text is nil. sha is the content it
// replaces: if somebody changed it in the meantime, Gitea refuses.
type change struct {
	path string
	text *string
	sha  string
}

// commit writes all changes in one step.
func (r *repo) commit(ctx context.Context, message string, list []change) error {
	if len(list) == 0 {
		return nil
	}
	files := make([]map[string]any, len(list))
	for i, c := range list {
		f := map[string]any{"path": c.path, "operation": "create"}
		switch {
		case c.text == nil:
			f["operation"] = "delete"
		case c.sha != "":
			f["operation"] = "update"
		}
		if c.sha != "" {
			f["sha"] = c.sha
		}
		if c.text != nil {
			f["content"] = base64.StdEncoding.EncodeToString([]byte(*c.text))
		}
		files[i] = f
	}
	return r.call(ctx, "POST", repoAPI+"/contents", map[string]any{"branch": branch, "message": message, "files": files}, nil)
}

// diff returns what has to change so that the directory holds exactly these files.
func diff(have map[string]string, dir string, want map[string]string) []change {
	var out []change
	for name, text := range want {
		path := dir + "/" + name
		if have[path] != blobSHA(text) {
			out = append(out, change{path: path, text: &text, sha: have[path]})
		}
	}
	for path, sha := range have {
		if name, ok := strings.CutPrefix(path, dir+"/"); ok {
			if _, keep := want[name]; !keep {
				out = append(out, change{path: path, sha: sha})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })
	return out
}

// State is a change in Git.
type State struct {
	Rev     string    `json:"rev"`
	Time    time.Time `json:"time"`
	Who     string    `json:"who"`
	Message string    `json:"message"`
}

func (r *repo) history(ctx context.Context, dir string) ([]State, error) {
	var list []struct {
		SHA    string
		Commit struct {
			Message string
			Author  struct {
				Name string
				Date time.Time
			}
		}
	}
	if err := r.call(ctx, "GET", repoAPI+"/commits?stat=false&verification=false&files=false&limit=30&sha="+branch+"&path="+url.QueryEscape(dir), nil, &list); err != nil {
		return nil, err
	}
	out := make([]State, len(list))
	for i, c := range list {
		msg, _, _ := strings.Cut(c.Commit.Message, "\n")
		out[i] = State{Rev: c.SHA, Time: c.Commit.Author.Date, Who: c.Commit.Author.Name, Message: msg}
	}
	return out, nil
}
