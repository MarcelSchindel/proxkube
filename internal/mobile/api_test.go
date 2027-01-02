package mobile

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestStatusAPI(t *testing.T) {
	now := time.Now()
	run, success := now.Add(-10*time.Hour), now.Add(-34*time.Hour)
	st := &State{
		Cluster: "lab", Time: now, Nodes: []Node{{Name: "n1", Ready: true, CPU: 500, MaxCPU: 2000, Mem: -1, MaxMem: 100}},
		Apps:      []App{{NS: "a", Name: "web", Ready: 0, Want: 1}},
		Certs:     []Cert{{Name: "late", Expires: now.Add(90 * 24 * time.Hour)}, {Name: "soon", Expires: now.Add(49 * time.Hour)}, {Name: "none"}},
		AppBackup: &AppBackup{LastRun: &run, LastSuccess: &success},
	}
	st.AppBackup.check(false, now)
	st.Problems = findProblems(st)
	s := &Server{cfg: Config{APIKeyHash: HashKey("pk_right")}, auth: newAuth("ABCDEFGHJKMN"), push: &pusher{}, col: &collector{}}
	s.cur.Store(st)
	get := func(path, key string, out any) int {
		r := httptest.NewRequest(http.MethodGet, path, http.NoBody)
		if key != "" {
			r.Header.Set("Authorization", "Bearer "+key)
		}
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		if out != nil {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
		return w.Code
	}
	for _, key := range []string{"", "pk_wrong", HashKey("pk_right")} {
		if c := get("/api/v1/status", key, nil); c != http.StatusUnauthorized {
			t.Errorf("key %q: %d", key, c)
		}
	}
	if c := get("/api/state", "pk_right", nil); c != http.StatusUnauthorized {
		t.Error("the key opens more than the status API:", c)
	}

	// it has just begun: nobody has to know yet
	s.remember(st)
	var out apiStatus
	if c := get("/api/v1/status", "pk_right", &out); c != http.StatusOK || !out.OK || len(out.Problems) != 0 {
		t.Errorf("%d %+v", c, out)
	}
	if n := out.Nodes[0]; *n.CPU != 25 || n.Memory != nil {
		t.Errorf("%+v", n)
	}
	if out.Certificates[0].Name != "soon" || out.Certificates[0].Days != 2 || len(out.Certificates) != 2 || out.Apps[0].OK || out.Backup.OK {
		t.Errorf("%+v", out)
	}
	for id := range s.since { // now it lasts
		s.since[id] = now.Add(-time.Hour)
	}
	if get("/api/v1/status?lang=de", "pk_right", &out); out.OK || out.Problems[0].Text != "web läuft nicht" {
		t.Errorf("%+v", out.Problems)
	}
	if c := get("/api/v1/health", "pk_right", nil); c != http.StatusServiceUnavailable {
		t.Error("health:", c)
	}
	old := *st
	old.Time, old.Problems = now.Add(-time.Hour), nil
	s.cur.Store(&old)
	if get("/api/v1/status", "pk_right", &out); out.OK || !out.Stale {
		t.Error("an old state counts as fine")
	}
	s.cfg.APIKeyHash = ""
	if c := get("/api/v1/status", "pk_right", nil); c != http.StatusNotFound {
		t.Error("it answers although it is off:", c)
	}
}

func TestAppBackupFailure(t *testing.T) {
	now := time.Now()
	at := func(h int) *time.Time { x := now.Add(time.Duration(-h) * time.Hour); return &x }
	for _, c := range []struct {
		name         string
		run, success *time.Time
		before, want bool
	}{
		{"never ran", nil, nil, false, false},
		{"went well", at(10), at(9), true, false},
		{"still running", at(1), at(25), false, false},
		{"failed", at(10), at(33), false, true},
		{"failed yesterday, runs again", at(1), at(49), true, true},
		{"never went well", at(10), nil, false, true},
	} {
		b := AppBackup{LastRun: c.run, LastSuccess: c.success}
		if b.check(c.before, now); b.Failed != c.want {
			t.Errorf("%s: %v", c.name, b.Failed)
		}
	}
}
