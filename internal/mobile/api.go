package mobile

// api.go – the status API for other programs, such as Home Assistant. It can only
// read, has a key of its own, and is off until somebody makes one
// (proxkube mobile api on). The form of /api/v1 is a promise: fields may be
// added, but never change their meaning or go away.

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"slices"
	"strings"
	"time"
)

// HashKey is what is kept of a key: the key itself is shown once and nowhere stored.
func HashKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func (s *Server) keyValid(r *http.Request) bool {
	key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return ok && s.cfg.APIKeyHash != "" && subtle.ConstantTimeCompare([]byte(HashKey(strings.TrimSpace(key))), []byte(s.cfg.APIKeyHash)) == 1
}

// apiStatus is the answer of GET /api/v1/status.
type apiStatus struct {
	OK           bool         `json:"ok"`    // no problems and not stale
	Stale        bool         `json:"stale"` // the cluster has not answered for minutes
	Time         time.Time    `json:"time"`
	Cluster      string       `json:"cluster"`
	Kubernetes   string       `json:"kubernetes"`
	Problems     []apiProblem `json:"problems"`
	Nodes        []apiNode    `json:"nodes"`
	Apps         []apiApp     `json:"apps"`
	Certificates []apiCert    `json:"certificates"`
	Backup       *apiBackup   `json:"backup"` // null: not set up
	Updates      []apiUpdate  `json:"updates"`
	Hosts        []apiHost    `json:"hosts"` // the Proxmox servers
}

type apiProblem struct {
	ID       string    `json:"id"`
	Critical bool      `json:"critical"`
	Text     string    `json:"text"`
	Since    time.Time `json:"since"`
}

type apiNode struct {
	Name   string `json:"name"`
	Role   string `json:"role"`
	Ready  bool   `json:"ready"`
	CPU    *int   `json:"cpu_percent"` // null: not known
	Memory *int   `json:"memory_percent"`
	Pods   int    `json:"pods"`
}

type apiApp struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	OK        bool   `json:"ok"`
	Ready     int32  `json:"ready"`
	Want      int32  `json:"want"`
}

type apiCert struct {
	Name    string    `json:"name"`
	Expires time.Time `json:"expires"`
	Days    int       `json:"days"`
}

type apiBackup struct {
	OK          bool       `json:"ok"`
	LastRun     *time.Time `json:"last_run"`
	LastSuccess *time.Time `json:"last_success"`
}

type apiUpdate struct {
	Addon     string `json:"addon"`
	Installed string `json:"installed"`
	Latest    string `json:"latest"`
}

type apiHost struct {
	Name   string `json:"name"`
	Online bool   `json:"online"`
	CPU    *int   `json:"cpu_percent"`
	Memory *int   `json:"memory_percent"`
}

func percent(used, all float64) *int {
	if used < 0 || all <= 0 {
		return nil
	}
	p := int(used/all*100 + 0.5)
	return &p
}

// remember notes since when every problem is there.
func (s *Server) remember(st *State) {
	s.mu.Lock()
	defer s.mu.Unlock()
	since := map[string]time.Time{}
	for _, p := range st.Problems {
		first, ok := s.since[p.ID]
		if !ok {
			first = st.Time
		}
		since[p.ID] = first
	}
	s.since = since
}

// lasting are the problems that are there long enough to matter. An app that
// restarts for an update is none.
func (s *Server) lasting(st *State, lang string, now time.Time) []apiProblem {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []apiProblem{}
	for _, p := range st.Problems {
		first, ok := s.since[p.ID]
		if !ok || now.Sub(first) < p.hold {
			continue
		}
		out = append(out, apiProblem{ID: p.ID, Critical: p.Critical, Text: pick(lang, p.DE, p.EN), Since: first})
	}
	return out
}

func (s *Server) status(st *State, lang string, now time.Time) apiStatus {
	out := apiStatus{
		Stale: now.Sub(st.Time) > staleAfter, Time: st.Time, Cluster: st.Cluster, Kubernetes: st.K8s, Problems: s.lasting(st, lang, now),
		Nodes: []apiNode{}, Apps: []apiApp{}, Certificates: []apiCert{}, Updates: []apiUpdate{}, Hosts: []apiHost{},
	}
	out.OK = !out.Stale && len(out.Problems) == 0
	for _, n := range st.Nodes {
		out.Nodes = append(out.Nodes, apiNode{Name: n.Name, Role: n.Role, Ready: n.Ready, Pods: n.Pods,
			CPU: percent(float64(n.CPU), float64(n.MaxCPU)), Memory: percent(float64(n.Mem), float64(n.MaxMem))})
	}
	for _, a := range st.Apps {
		out.Apps = append(out.Apps, apiApp{Namespace: a.NS, Name: a.Name, OK: a.Ready >= a.Want, Ready: a.Ready, Want: a.Want})
	}
	for _, c := range st.Certs {
		if !c.Expires.IsZero() {
			out.Certificates = append(out.Certificates, apiCert{Name: c.Name, Expires: c.Expires, Days: int(c.Expires.Sub(now).Hours() / 24)})
		}
	}
	slices.SortStableFunc(out.Certificates, func(a, b apiCert) int { return a.Expires.Compare(b.Expires) })
	if b := st.AppBackup; b != nil {
		out.Backup = &apiBackup{OK: !b.Failed, LastRun: b.LastRun, LastSuccess: b.LastSuccess}
	}
	for _, u := range st.Updates {
		out.Updates = append(out.Updates, apiUpdate(u))
	}
	if st.PVE != nil {
		for _, h := range st.PVE.Hosts {
			host := apiHost{Name: h.Name, Online: h.Online}
			if h.Online {
				host.CPU, host.Memory = percent(h.CPU, 1), percent(float64(h.Mem), float64(h.MaxMem))
			}
			out.Hosts = append(out.Hosts, host)
		}
	}
	return out
}

// statusAPI adds the addresses to the server. Without a key they do not exist.
func (s *Server) statusAPI(mux *http.ServeMux) {
	if s.cfg.APIKeyHash == "" {
		return
	}
	get := func(path string, h func(http.ResponseWriter, apiStatus) error) {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			if !s.keyValid(r) {
				w.Header().Set("WWW-Authenticate", "Bearer")
				writeError(w, http.StatusUnauthorized, "send the key as: Authorization: Bearer <key>")
				return
			}
			st := s.state()
			if st == nil {
				writeError(w, http.StatusServiceUnavailable, errStarting.Error())
				return
			}
			if err := h(w, s.status(st, r.URL.Query().Get("lang"), time.Now())); err != nil {
				return // the other side has gone
			}
		})
	}
	get("/api/v1/status", func(w http.ResponseWriter, st apiStatus) error { return writeJSON(w, st) })
	// for programs that only look at the number of the answer, such as Uptime Kuma
	get("/api/v1/health", func(w http.ResponseWriter, st apiStatus) error {
		w.Header().Set("Content-Type", "application/json")
		if !st.OK {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		return writeJSON(w, map[string]any{"ok": st.OK, "problems": len(st.Problems)})
	})
}
