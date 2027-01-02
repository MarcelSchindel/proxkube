// Package mobile is the server behind the proxkube web app for phones: it
// collects the state of the cluster and the Proxmox hosts, shows it in an
// installable web app and sends push notifications. It runs in the cluster
// (add-on "mobile", binary cmd/proxkube-mobile) with read-only rights; restart
// and snapshot need the extra rights the add-on grants with MOBILE_ACTIONS.
package mobile

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

//go:embed web
var webFS embed.FS

const (
	collectInterval = 30 * time.Second
	staleAfter      = 3 * time.Minute
	logLines        = 300
)

// Config is read from the environment by cmd/proxkube-mobile.
type Config struct {
	Cluster    string
	Version    string
	Namespace  string
	AccessCode string
	APIKeyHash string // of the status API, "" switches it off
	Actions    bool
	PVEURL     string
	PVEToken   string // user@realm!name=secret
	PVECA      string // PEM
}

// Server holds the latest state and serves the app.
type Server struct {
	cfg  Config
	auth *auth
	col  *collector
	push *pusher
	poll time.Duration

	cur        atomic.Pointer[State]
	mu         sync.Mutex
	restarting map[string]bool
	since      map[string]time.Time // problem → first seen
}

// New connects the parts; Run starts them.
func New(ctx context.Context, cfg Config, rc *rest.Config) (*Server, error) {
	if len(normalizeCode(cfg.AccessCode)) < 12 {
		return nil, errors.New("the access code must have at least 12 letters or digits")
	}
	rc.QPS, rc.Burst = 20, 40
	client, err := kubernetes.NewForConfig(rc)
	if err != nil {
		return nil, err
	}
	pve, err := newPVE(cfg.PVEURL, cfg.PVEToken, cfg.PVECA)
	if err != nil {
		return nil, err
	}
	push, err := newPusher(ctx, client, cfg.Namespace)
	if err != nil {
		return nil, err
	}
	host := rc.Host
	if u, uerr := url.Parse(rc.Host); uerr == nil && u.Host != "" {
		host = u.Host
	}
	return &Server{
		cfg: cfg, auth: newAuth(cfg.AccessCode), push: push, poll: 3 * time.Second, restarting: map[string]bool{},
		col: &collector{
			k8s: client, raw: client.Discovery().RESTClient(), apiHost: host, pve: pve, updates: newUpdateChecker(),
			base: State{Cluster: cfg.Cluster, Version: cfg.Version, Actions: cfg.Actions},
		},
	}, nil
}

// Run refreshes the state until ctx ends.
func (s *Server) Run(ctx context.Context) {
	go s.col.updates.run(ctx)
	for {
		c, cancel := context.WithTimeout(ctx, collectInterval)
		if st, err := s.col.collect(c); err != nil {
			log.Printf("collect: %v", err)
		} else {
			s.remember(st)
			s.cur.Store(st)
			s.push.update(c, st)
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-time.After(collectInterval):
		}
	}
}

func (s *Server) state() *State { return s.cur.Load() }

// Handler returns the HTTP handler of the app.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.Handle("GET /", staticFiles())
	mux.HandleFunc("POST /api/login", s.handleLogin)
	mux.HandleFunc("POST /api/logout", func(w http.ResponseWriter, _ *http.Request) {
		c := s.auth.cookie()
		c.Value, c.MaxAge = "", -1
		http.SetCookie(w, c)
		w.WriteHeader(http.StatusNoContent)
	})
	api := func(pattern string, h func(http.ResponseWriter, *http.Request) error) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if !s.auth.valid(r) {
				writeError(w, http.StatusUnauthorized, "login required")
				return
			}
			if err := h(w, r); err != nil {
				writeError(w, statusOf(err), err.Error())
			}
		})
	}
	s.statusAPI(mux)
	api("GET /api/state", s.handleState)
	api("GET /api/logs", s.handleLogs)
	api("GET /api/snapshots", s.handleSnapshots)
	api("GET /api/push", func(w http.ResponseWriter, _ *http.Request) error {
		return writeJSON(w, map[string]string{"key": s.push.st.Public})
	})
	api("POST /api/push/subscribe", func(w http.ResponseWriter, r *http.Request) error {
		var d device
		if err := readJSON(r, &d); err != nil {
			return err
		}
		return noContent(w, s.push.subscribe(r.Context(), d))
	})
	api("POST /api/push/unsubscribe", func(w http.ResponseWriter, r *http.Request) error {
		var d device
		if err := readJSON(r, &d); err != nil {
			return err
		}
		return noContent(w, s.push.unsubscribe(r.Context(), d.Endpoint))
	})
	api("POST /api/push/test", func(w http.ResponseWriter, r *http.Request) error { return noContent(w, s.push.test(r.Context())) })
	if s.cfg.Actions {
		api("POST /api/restart", s.handleRestart)
		api("POST /api/snapshot", s.handleSnapshot)
	}
	return secure(mux)
}

// secure sets the security headers and rejects cross-site writes: browsers
// cannot send the custom header from another origin.
func secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; "+
			"manifest-src 'self'; worker-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Strict-Transport-Security", "max-age=31536000")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
			if r.Method != http.MethodGet && r.Header.Get("X-Proxkube") != "1" {
				writeError(w, http.StatusForbidden, "missing header")
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		}
		next.ServeHTTP(w, r)
	})
}

// staticFiles serves the embedded web app; the ETag changes with the content.
func staticFiles() http.Handler {
	type file struct {
		body []byte
		etag string
	}
	files := map[string]file{}
	_ = fs.WalkDir(webFS, "web", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := webFS.ReadFile(p)
		sum := sha256.Sum256(b)
		files[strings.TrimPrefix(p, "web")] = file{b, `"` + hex.EncodeToString(sum[:8]) + `"`}
		return err
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Path
		if name == "/" {
			name = "/index.html"
		}
		f, ok := files[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		ct := mime.TypeByExtension(path.Ext(name))
		switch path.Ext(name) { // not in every system's MIME table
		case ".webmanifest":
			ct = "application/manifest+json"
		case ".js":
			ct = "text/javascript; charset=utf-8"
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("ETag", f.etag)
		if r.Header.Get("If-None-Match") == f.etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		_, _ = w.Write(f.body)
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code string `json:"code"`
	}
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	switch s.auth.login(in.Code) {
	case loginOK:
		http.SetCookie(w, s.auth.cookie())
		w.WriteHeader(http.StatusNoContent)
	case loginLocked:
		writeError(w, http.StatusTooManyRequests, "too many attempts")
	default:
		log.Print("login: wrong access code")
		writeError(w, http.StatusUnauthorized, "wrong code")
	}
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) error {
	st := s.state()
	if st == nil {
		return errStarting
	}
	http.SetCookie(w, s.auth.cookie()) // stays valid while the app is used
	w.Header().Set("Content-Type", "application/json")
	out := struct {
		*State
		Stale bool `json:"stale"`
	}{st, time.Since(st.Time) > staleAfter}
	if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		return json.NewEncoder(w).Encode(out)
	}
	w.Header().Set("Content-Encoding", "gzip")
	gz := gzip.NewWriter(w)
	defer gz.Close()
	return json.NewEncoder(gz).Encode(out)
}

// handleLogs returns the last lines of a container of a known pod.
func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	tail := int64(logLines)
	limit := int64(512 << 10)
	stream, err := s.col.k8s.CoreV1().Pods(q.Get("ns")).GetLogs(q.Get("pod"), &corev1.PodLogOptions{
		Container: q.Get("container"), TailLines: &tail, LimitBytes: &limit, Previous: q.Get("previous") == "1",
	}).Stream(r.Context())
	if err != nil {
		return err
	}
	defer stream.Close()
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, err = io.Copy(w, stream)
	return err
}

func (s *Server) handleSnapshots(w http.ResponseWriter, r *http.Request) error {
	id, _ := strconv.Atoi(r.URL.Query().Get("id"))
	g := s.findGuest(id)
	if g == nil || g.Type != "qemu" {
		return errUnknown
	}
	snaps, err := s.col.pve.snapshots(r.Context(), g.Host, id)
	if err != nil {
		return err
	}
	return writeJSON(w, snaps)
}

func (s *Server) handleRestart(w http.ResponseWriter, r *http.Request) error {
	var in struct{ NS, Kind, Name string }
	if err := readJSON(r, &in); err != nil {
		return err
	}
	return noContent(w, s.restart(r.Context(), in.NS, in.Kind, in.Name))
}

func (s *Server) handleSnapshot(w http.ResponseWriter, r *http.Request) error {
	var in struct{ ID int }
	if err := readJSON(r, &in); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	name, err := s.snapshot(ctx, in.ID)
	if err != nil {
		return err
	}
	return writeJSON(w, map[string]string{"name": name})
}

// ── helpers ───────────────────────────────────────────────────────────────────

var (
	errStarting   = errors.New("still collecting data")
	errBadRequest = errors.New("invalid request")
)

func statusOf(err error) int {
	var api k8serrors.APIStatus
	switch {
	case errors.Is(err, errStarting):
		return http.StatusServiceUnavailable
	case errors.Is(err, errBadRequest):
		return http.StatusBadRequest
	case errors.Is(err, errUnknown):
		return http.StatusNotFound
	case errors.Is(err, errBusy), errors.Is(err, errTooManySnaps):
		return http.StatusConflict
	case errors.As(err, &api) && k8serrors.IsTooManyRequests(err):
		return http.StatusConflict // a PodDisruptionBudget forbids the eviction
	case errors.As(err, &api) && k8serrors.IsNotFound(err):
		return http.StatusNotFound
	}
	return http.StatusBadGateway
}

func readJSON(r *http.Request, out any) error {
	if err := json.NewDecoder(r.Body).Decode(out); err != nil {
		return errBadRequest
	}
	return nil
}

func writeJSON(w http.ResponseWriter, v any) error {
	w.Header().Set("Content-Type", "application/json")
	return json.NewEncoder(w).Encode(v)
}

func noContent(w http.ResponseWriter, err error) error {
	if err == nil {
		w.WriteHeader(http.StatusNoContent)
	}
	return err
}

func writeError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
