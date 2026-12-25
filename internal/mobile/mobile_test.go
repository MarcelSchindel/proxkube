package mobile

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestAuth(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	a := newAuth("ABCD-EFGH-JKMN-PQRS")
	a.now = func() time.Time { return now }
	if a.login("abcd efgh jkmn pqrs") != loginOK {
		t.Error("case, spaces and dashes must not matter")
	}
	req := func(c *http.Cookie) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
		r.AddCookie(c)
		return r
	}
	c := a.cookie()
	if !a.valid(req(c)) {
		t.Error("fresh cookie rejected")
	}
	if newAuth("OTHER-CODE-OTHER").valid(req(c)) {
		t.Error("a new code must log out old sessions")
	}
	exp, mac, _ := strings.Cut(c.Value, ".")
	forged := *c
	forged.Value = exp + "0." + mac
	if a.valid(req(&forged)) {
		t.Error("forged expiry accepted")
	}
	now = now.Add(sessionTTL + time.Second)
	if a.valid(req(c)) {
		t.Error("expired cookie accepted")
	}
	for range loginAttempts {
		a.login("wrong")
	}
	if a.login("ABCDEFGHJKMNPQRS") != loginLocked {
		t.Error("must lock after too many attempts")
	}
	now = now.Add(loginWindow + time.Second)
	if a.login("ABCDEFGHJKMNPQRS") != loginOK {
		t.Error("lock must end")
	}
	if newAuth("").login("") == loginOK {
		t.Error("an empty code must never work")
	}
}

func TestHandlerRequiresLogin(t *testing.T) {
	s := &Server{auth: newAuth("ABCDEFGHJKMN"), push: &pusher{}, col: &collector{}}
	h := s.Handler()
	do := func(method, path string, header bool) int {
		r := httptest.NewRequest(method, path, strings.NewReader("{}"))
		if header {
			r.Header.Set("X-Proxkube", "1")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for _, p := range []string{"GET /api/state", "GET /api/logs", "GET /api/snapshots", "GET /api/push", "POST /api/push/subscribe", "POST /api/push/unsubscribe", "POST /api/push/test"} {
		m, path, _ := strings.Cut(p, " ")
		if c := do(m, path, true); c != http.StatusUnauthorized {
			t.Errorf("%s without login: %d", p, c)
		}
	}
	if c := do("POST", "/api/push/test", false); c != http.StatusForbidden {
		t.Errorf("POST without the custom header: %d", c)
	}
	if c := do("POST", "/api/restart", true); c != http.StatusNotFound && c != http.StatusMethodNotAllowed {
		t.Errorf("actions are off, restart answered %d", c)
	}
	if c := do("GET", "/", false); c != http.StatusOK {
		t.Errorf("index: %d", c)
	}
}

func TestValidEndpoint(t *testing.T) {
	for url, want := range map[string]bool{
		"https://web.push.apple.com/abc":              true,
		"https://fcm.googleapis.com/fcm/send/x":       true,
		"http://web.push.apple.com/abc":               false,
		"https://web.push.apple.com.evil.example/":    false,
		"https://evilpush.apple.com.example/":         false,
		"https://user@web.push.apple.com/":            false,
		"https://web.push.apple.com:8443/":            false,
		"https://10.0.0.1/":                           false,
		"https://kubernetes.default.svc/api?x=.apple": false,
	} {
		if validEndpoint(url) != want {
			t.Errorf("%s: want %v", url, want)
		}
	}
}

// pushRecorder counts deliveries instead of sending them.
type pushRecorder struct {
	hits   int
	status int
}

func (r *pushRecorder) Do(req *http.Request) (*http.Response, error) {
	if !strings.HasPrefix(req.Header.Get("Authorization"), "vapid ") || req.Header.Get("Content-Encoding") != "aes128gcm" {
		return nil, errors.New("not a web push request")
	}
	r.hits++
	return &http.Response{StatusCode: r.status, Status: http.StatusText(r.status), Body: io.NopCloser(strings.NewReader(""))}, nil
}

func TestPushLifecycle(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewClientset(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: StateSecret, Namespace: "ns"}})
	p, err := newPusher(ctx, k8s, "ns")
	if err != nil {
		t.Fatal(err)
	}
	rec := &pushRecorder{status: http.StatusCreated}
	now := time.Now()
	p.http, p.now = rec, func() time.Time { return now }

	key, _ := ecdh.P256().GenerateKey(rand.Reader)
	enc := base64.RawURLEncoding
	if err := p.subscribe(ctx, device{Lang: "de", Subscription: webpush.Subscription{
		Endpoint: "https://web.push.apple.com/device",
		Keys:     webpush.Keys{Auth: enc.EncodeToString(make([]byte, 16)), P256dh: enc.EncodeToString(key.PublicKey().Bytes())},
	}}); err != nil {
		t.Fatal(err)
	}

	old := Problem{ID: "k8s:app:old", DE: "alt"}
	down := Problem{ID: "pve:host:pve2", DE: "pve2 ist ausgefallen", hold: time.Minute}
	step := func(after time.Duration, errs map[string]string, want int, what string, ps ...Problem) {
		t.Helper()
		now = now.Add(after)
		p.update(ctx, &State{Cluster: "lab", Problems: ps, Errors: errs})
		if rec.hits != want {
			t.Fatalf("%s: %d notifications so far, want %d", what, rec.hits, want)
		}
	}
	step(0, nil, 0, "first start reports nothing", old)
	step(30*time.Second, nil, 0, "within hold time", old, down)
	step(time.Minute, nil, 1, "after hold time", old, down)
	step(time.Minute, nil, 1, "reported once", old, down)
	step(time.Minute, map[string]string{"pve": "timeout"}, 1, "source down is not solved", old)
	step(time.Minute, map[string]string{"pve": "timeout"}, 1, "source still down", old)
	step(time.Minute, nil, 1, "gone once", old)
	step(time.Minute, nil, 2, "gone twice = solved", old)

	// a restart keeps devices, keys and what was reported
	p2, err := newPusher(ctx, k8s, "ns")
	if err != nil {
		t.Fatal(err)
	}
	if p2.st.Public != p.st.Public || len(p2.st.Devices) != 1 || len(p2.st.Alerts) != 1 {
		t.Errorf("state lost after restart: %d devices, %d alerts", len(p2.st.Devices), len(p2.st.Alerts))
	}
	rec.status = http.StatusGone
	p2.http = rec
	_ = p2.test(ctx)
	if len(p2.st.Devices) != 0 {
		t.Error("a device that is gone must be forgotten")
	}
}

func TestFindProblems(t *testing.T) {
	now := time.Now()
	s := &State{
		Time:  now,
		Nodes: []Node{{Name: "cp-1", Ready: true}, {Name: "worker-1"}},
		Apps: []App{
			{NS: "a", Name: "ok", Ready: 1, Want: 1}, {NS: "a", Name: "off"},
			{NS: "a", Name: "dead", Want: 1, Reason: "CrashLoopBackOff"}, {NS: "a", Name: "half", Ready: 1, Want: 2},
		},
		Certs:   []Cert{{Name: "soon", Expires: now.Add(5 * 24 * time.Hour)}, {Name: "fine", Expires: now.Add(60 * 24 * time.Hour)}, {Name: "pending"}},
		Backups: []Backup{{Name: "b2", Phase: "PartiallyFailed"}, {Name: "b1", Phase: "Completed"}},
		PVE: &PVE{
			Hosts:    []PVEHost{{Name: "pve1", Online: true}, {Name: "pve2"}},
			Guests:   []PVEGuest{{ID: 210, Name: "worker-1"}, {ID: 300, Name: "windows"}},
			Storages: []PVEStorage{{Name: "local", Host: "pve1", Used: 95, Max: 100}, {Name: "nas", Used: 10, Max: 100}},
		},
	}
	got := make([]string, 0, 8)
	for _, p := range findProblems(s) {
		got = append(got, p.ID)
	}
	want := []string{"k8s:node:worker-1", "k8s:app:a//dead", "k8s:app:a//half", "certs:soon", "backups:b2", "pve:host:pve2", "pve:guest:210", "pve:storage:pve1/local"}
	if !slices.Equal(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
}

func TestUpdates(t *testing.T) {
	index := `apiVersion: v1
entries:
  other:
  - apiVersion: v2
    version: 99.0.0
  traefik:
  - annotations:
      version: 98.0.0
    dependencies:
    - name: x
      version: 97.0.0
    version: 38.0.0-rc.1
  - apiVersion: v2
    version: 9.5.0
  - apiVersion: v2
    version: "37.2.0"
generated: "2026-01-01"
`
	got := newestVersions(strings.NewReader(index), []string{"traefik"})
	if len(got) != 1 || got["traefik"] != "37.2.0" {
		t.Fatalf("newest: %v", got)
	}
	u := newUpdateChecker()
	u.latest["traefik"] = "37.2.0"
	if ups := u.compare(map[string]string{"traefik/traefik-37.1.0": "traefik-37.1.0"}); len(ups) != 1 || ups[0].Installed != "37.1.0" {
		t.Errorf("outdated add-on not found: %v", ups)
	}
	if ups := u.compare(map[string]string{"traefik/traefik-37.2.0": "traefik-37.2.0", "elsewhere/traefik-1.0.0": "traefik-1.0.0"}); len(ups) != 0 {
		t.Errorf("unexpected updates: %v", ups)
	}
}

func TestHasPriv(t *testing.T) {
	perms := map[string]map[string]int{"/": {"VM.Audit": 1}, "/vms/200": {"VM.Snapshot": 1}}
	if !hasPriv(perms, "/vms/200", "VM.Snapshot") || hasPriv(perms, "/vms/300", "VM.Snapshot") {
		t.Error("only VM 200 may be snapshotted")
	}
}

func TestPodOwner(t *testing.T) {
	yes := true
	p := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{
		Labels:          map[string]string{"pod-template-hash": "abc12"},
		OwnerReferences: []metav1.OwnerReference{{Kind: "ReplicaSet", Name: "my-app-abc12", Controller: &yes}},
	}}
	if k, n := podOwner(p); k != "Deployment" || n != "my-app" {
		t.Errorf("got %s/%s", k, n)
	}
}
