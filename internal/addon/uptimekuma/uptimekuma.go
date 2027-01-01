// Package uptimekuma performs the post-install setup for Uptime Kuma 2.
// Mirrors the proxkube-shell approach:
//  1. SQLite (@louislam/sqlite3 + bcryptjs) — create admin user + tags
//  2. Socket.IO (socket.io-client) — login + add monitors
//  3. SQLite — assign tags to monitors by name pattern
package uptimekuma

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/observability/health"
)

// ── deps ──────────────────────────────────────────────────────────────────────

// Deps holds every injected function this package needs.
type Deps struct {
	// KubectlRun runs kubectl with the given args and returns stdout.
	KubectlRun func(cfg core.Config, args ...string) (string, error)

	// ExecInFirstPod runs a command in the first pod matching label selector.
	ExecInFirstPod func(cfg core.Config, ns, selector string, argv []string, stdin io.Reader) (string, string, error)

	// NewK8sClient builds a Kubernetes clientset from the kubeconfig in cfg.
	NewK8sClient func(cfg core.Config) (*kubernetes.Clientset, error)

	// AddonAcceptedCodes returns accepted HTTP status codes for a given addon URL type.
	AddonAcceptedCodes func(addon, urlType string) string
}

// ── monitor definitions ───────────────────────────────────────────────────────

// Monitor holds the external and internal URLs for one service that Uptime Kuma
// should watch.
type Monitor struct {
	Name   string
	Addon  string
	Extern string
	Intern string
}

// ── setup entry point ─────────────────────────────────────────────────────────

// Setup creates the admin user, tags, monitors, and CoreDNS hairpin rewrite for
// Uptime Kuma.
func Setup(deps Deps, cfg core.Config, username, password string, monitors []Monitor) error {
	// Step 1: create admin user + tags via SQLite.
	fmt.Printf("  uptime-kuma: creating admin user '%s' and tags…\n", username)
	tagIDs, err := setupUserAndTags(deps, cfg, username, password)
	if err != nil {
		return fmt.Errorf("uptime-kuma sqlite setup: %w", err)
	}
	extTagID, intTagID := tagIDs[0], tagIDs[1]

	// Restart so Uptime Kuma picks up the new user from SQLite.
	fmt.Println("  uptime-kuma: restarting pod to load new user…")
	if _, err := deps.KubectlRun(cfg, "rollout", "restart", "deployment/uptime-kuma", "-n", "uptime-kuma"); err != nil {
		fmt.Printf("  uptime-kuma: warn: rollout restart: %v\n", err)
	}
	if _, err := deps.KubectlRun(cfg, "rollout", "status", "deployment/uptime-kuma", "-n", "uptime-kuma", "--timeout=3m"); err != nil {
		fmt.Printf("  uptime-kuma: warn: rollout status: %v\n", err)
	}
	// Grace period for the app to fully initialize auth after the pod is ready.
	time.Sleep(20 * time.Second)

	// Step 2: add monitors via Socket.IO.
	fmt.Println("  uptime-kuma: adding monitors via Socket.IO…")
	if err := addMonitors(deps, cfg, username, password, monitors, extTagID, intTagID); err != nil {
		fmt.Printf("  uptime-kuma: warn: socket.io monitors: %v\n", err)
	}

	// Step 3: assign tags by monitor name pattern via SQLite.
	fmt.Println("  uptime-kuma: assigning tags…")
	if err := assignTags(deps, cfg, extTagID, intTagID); err != nil {
		fmt.Printf("  uptime-kuma: warn: tag assignment: %v\n", err)
	}

	// Step 4: patch CoreDNS so ext monitors resolve FQDNs via Traefik internally.
	domain := clusterDomain(cfg)
	if domain != "" {
		fmt.Printf("  uptime-kuma: patching CoreDNS for hairpin DNS (%s)…\n", domain)
		if err := PatchCoreDNS(deps, cfg, domain); err != nil {
			fmt.Printf("  uptime-kuma: warn: coredns patch: %v\n", err)
		}
	}

	return nil
}

// Sync adds monitors for addons that do not have one yet and tags them. It
// does not touch the admin user and does not restart Uptime Kuma.
func Sync(deps Deps, cfg core.Config, username, password string, monitors []Monitor) error {
	fmt.Println("  uptime-kuma: syncing monitors (existing ones are kept)…")
	if err := addMonitors(deps, cfg, username, password, monitors, 0, 0); err != nil {
		return fmt.Errorf("uptime-kuma monitors: %w", err)
	}
	tagIDs, err := ensureTags(deps, cfg)
	if err != nil {
		return err
	}
	return assignTags(deps, cfg, tagIDs[0], tagIDs[1])
}

// Remove deletes the monitors of something that was uninstalled, else they would
// report it as down forever. Only monitors with the same name and address go,
// not ones the user made or changed.
func Remove(deps Deps, cfg core.Config, username, password string, monitors []Monitor) error {
	type target struct {
		Name string `json:"name"`
		URL  string `json:"url"`
	}
	var list []target
	for _, m := range monitors {
		if m.Extern != "" {
			list = append(list, target{m.Name + " [ext]", m.Extern})
		}
		if m.Intern != "" {
			list = append(list, target{m.Name + " [int]", m.Intern})
		}
	}
	if len(list) == 0 {
		return nil
	}
	raw, _ := json.Marshal(map[string]any{"username": username, "password": password, "monitors": list})
	script := strings.Replace(removeScript, "@DATA@", base64.StdEncoding.EncodeToString(raw), 1)
	out, stderr, err := deps.ExecInFirstPod(cfg, "uptime-kuma", "app=uptime-kuma", []string{"node", "-e", script}, nil)
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			fmt.Printf("  uptime-kuma:   %s\n", line)
		}
	}
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr))
	}
	return nil
}

const removeScript = `
const io = require('/app/node_modules/socket.io-client').io;
const d = JSON.parse(Buffer.from('@DATA@', 'base64').toString('utf8'));
const s = io('http://localhost:3001', {transports: ['polling', 'websocket'], timeout: 10000, reconnection: false});
const fail = m => { process.stderr.write(m + '\n'); s.disconnect(); process.exit(1); };
setTimeout(() => fail('deadline_exceeded'), 60000);
s.on('connect_error', e => fail('connect_error:' + e.message));
let list = null;
s.on('monitorList', l => { list = list || Object.values(l || {}); });
s.on('connect', () => s.emit('login', {username: d.username, password: d.password}, r => {
  if (!r || !r.ok) fail('login_failed:' + (r ? r.msg : 'no_response'));
  let waited = 0;
  const start = () => {
    if (!list) { if (waited >= 15000) fail('no_monitor_list'); waited += 250; setTimeout(start, 250); return; }
    const same = (a, b) => String(a || '').replace(/\/+$/, '') === String(b || '').replace(/\/+$/, '');
    const gone = list.filter(m => d.monitors.some(x => x.name === m.name && same(x.url, m.url)));
    const next = () => {
      const m = gone.shift();
      if (!m) { s.disconnect(); process.exit(0); }
      s.emit('deleteMonitor', m.id, resp => { console.log((resp && resp.ok ? 'REMOVED:' : 'ERR:') + m.name); next(); });
    };
    next();
  };
  start();
}));
`

// ensureTags creates the ext/int tags if needed and returns their IDs.
func ensureTags(deps Deps, cfg core.Config) ([2]int, error) {
	script := `
const sqlite3 = require('@louislam/sqlite3').verbose();
const db = new sqlite3.Database('/app/data/kuma.db');
db.serialize(() => {
  db.run("INSERT INTO tag (name, color) SELECT 'ext','#3b82f6' WHERE NOT EXISTS (SELECT 1 FROM tag WHERE name='ext')");
  db.run("INSERT INTO tag (name, color) SELECT 'int','#10b981' WHERE NOT EXISTS (SELECT 1 FROM tag WHERE name='int')");
  db.get("SELECT id FROM tag WHERE name='ext' ORDER BY id LIMIT 1", [], (e1, ext) => {
    db.get("SELECT id FROM tag WHERE name='int' ORDER BY id LIMIT 1", [], (e2, int_) => {
      console.log(ext.id + ':' + int_.id);
      db.close();
    });
  });
});
`
	out, _, err := deps.ExecInFirstPod(cfg, "uptime-kuma", "app=uptime-kuma", []string{"node", "-e", script}, nil)
	if err != nil {
		return [2]int{}, fmt.Errorf("uptime-kuma tags: %w (out: %s)", err, out)
	}
	var ids [2]int
	for _, line := range strings.Split(out, "\n") {
		if _, e := fmt.Sscanf(strings.TrimSpace(line), "%d:%d", &ids[0], &ids[1]); e == nil {
			break
		}
	}
	return ids, nil
}

// ── step 4: CoreDNS hairpin patch ────────────────────────────────────────────

// PatchCoreDNS rewrites *.domain → traefik.traefik.svc.cluster.local in
// CoreDNS so that Uptime Kuma ext monitors can reach external FQDNs from
// inside the cluster without hairpin NAT issues.
func PatchCoreDNS(deps Deps, cfg core.Config, domain string) error {
	client, err := deps.NewK8sClient(cfg)
	if err != nil {
		return fmt.Errorf("k8s client: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	cm, err := client.CoreV1().ConfigMaps("kube-system").Get(ctx, "coredns", metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("get coredns cm: %w", err)
	}
	corefile := cm.Data["Corefile"]
	if corefile == "" {
		return fmt.Errorf("corefile not found in coredns configmap")
	}

	escaped := strings.ReplaceAll(domain, ".", "\\.")
	rewrite := "    rewrite name regex (.*\\.)?" + escaped + " traefik.traefik.svc.cluster.local answer auto"

	if strings.Contains(corefile, rewrite) {
		fmt.Println("  uptime-kuma: CoreDNS rewrite already present, skipping")
		return nil
	}
	if !strings.Contains(corefile, "kubernetes cluster.local") {
		return fmt.Errorf("kubernetes plugin not found in Corefile")
	}

	cm.Data["Corefile"] = strings.Replace(corefile,
		"kubernetes cluster.local",
		rewrite+"\n    kubernetes cluster.local", 1)

	if _, err := client.CoreV1().ConfigMaps("kube-system").Update(ctx, cm, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("update coredns cm: %w", err)
	}

	// Restart CoreDNS to pick up the change — rollout semantics stay on kubectl.
	if _, err := deps.KubectlRun(cfg, "rollout", "restart", "deployment/coredns", "-n", "kube-system"); err != nil {
		return fmt.Errorf("restart coredns: %w", err)
	}
	if _, err := deps.KubectlRun(cfg, "rollout", "status", "deployment/coredns", "-n", "kube-system", "--timeout=60s"); err != nil {
		fmt.Printf("  uptime-kuma: warn: coredns rollout status: %v\n", err)
	}
	fmt.Printf("  uptime-kuma: CoreDNS patched — %s → traefik\n", domain)
	return nil
}

// ── step 1: SQLite user + tags ────────────────────────────────────────────────

func setupUserAndTags(deps Deps, cfg core.Config, username, password string) ([2]int, error) {
	raw, _ := json.Marshal(struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}{username, password})
	b64 := base64.StdEncoding.EncodeToString(raw)

	script := `
const sqlite3 = require('@louislam/sqlite3').verbose();
const bcrypt  = require('bcryptjs');
const db = new sqlite3.Database('/app/data/kuma.db');
const args = JSON.parse(Buffer.from('` + b64 + `', 'base64').toString('utf8'));

db.serialize(() => {
  const hash = bcrypt.hashSync(args.password, 10);
  db.run(
    "INSERT OR IGNORE INTO user (username, password, active) VALUES (?, ?, 1)",
    [args.username, hash],
    function(err) { if (!err && this.lastID) console.error('user_created:' + args.username); }
  );
  db.run("INSERT INTO tag (name, color) SELECT 'ext','#3b82f6' WHERE NOT EXISTS (SELECT 1 FROM tag WHERE name='ext')");
  db.run("INSERT INTO tag (name, color) SELECT 'int','#10b981' WHERE NOT EXISTS (SELECT 1 FROM tag WHERE name='int')");
  db.get("SELECT id FROM tag WHERE name='ext' ORDER BY id LIMIT 1", [], (e1, ext) => {
    db.get("SELECT id FROM tag WHERE name='int' ORDER BY id LIMIT 1", [], (e2, int_) => {
      console.log(ext.id + ':' + int_.id);
      db.close();
    });
  });
});
`
	out, _, err := deps.ExecInFirstPod(cfg, "uptime-kuma",
		"app=uptime-kuma",
		[]string{"node", "-e", script}, nil)
	if err != nil {
		return [2]int{}, fmt.Errorf("sqlite user+tags: %w (out: %s)", err, out)
	}

	// Parse "extID:intID" from output (last non-empty line).
	var extID, intID int
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.Contains(line, ":") && !strings.Contains(line, "user_created") {
			_, _ = fmt.Sscanf(line, "%d:%d", &extID, &intID)
		}
		if strings.HasPrefix(line, "user_created:") {
			fmt.Printf("  uptime-kuma: %s\n", strings.TrimPrefix(line, "user_created:"))
		}
	}
	fmt.Printf("  uptime-kuma: tags ready (ext=%d, int=%d)\n", extID, intID)
	return [2]int{extID, intID}, nil
}

// ── step 2: Socket.IO monitor addition ───────────────────────────────────────

type socketMonitor struct {
	Type                string        `json:"type"`
	Name                string        `json:"name"`
	URL                 string        `json:"url"`
	Interval            int           `json:"interval"`
	Maxretries          int           `json:"maxretries"`
	AcceptedStatuscodes []string      `json:"accepted_statuscodes"`
	IgnoreTLS           bool          `json:"ignoreTls"`
	Active              int           `json:"active"`
	Conditions          []interface{} `json:"conditions"`
}

func addMonitors(deps Deps, cfg core.Config, username, password string, monitors []Monitor, extTagID, intTagID int) error {
	// Build the monitor list.
	var list []socketMonitor
	for _, m := range monitors {
		if m.Extern != "" {
			list = append(list, socketMonitor{
				Type:                "http",
				Name:                m.Name + " [ext]",
				URL:                 m.Extern,
				Interval:            60,
				Maxretries:          3,
				AcceptedStatuscodes: []string{deps.AddonAcceptedCodes(m.Addon, "ext")},
				IgnoreTLS:           false,
				Active:              1,
				Conditions:          []interface{}{},
			})
		}
		if m.Intern != "" {
			list = append(list, socketMonitor{
				Type:                "http",
				Name:                m.Name + " [int]",
				URL:                 m.Intern,
				Interval:            60,
				Maxretries:          3,
				AcceptedStatuscodes: []string{deps.AddonAcceptedCodes(m.Addon, "int")},
				IgnoreTLS:           true,
				Active:              1,
				Conditions:          []interface{}{},
			})
		}
	}
	if len(list) == 0 {
		return nil
	}

	raw, _ := json.Marshal(struct {
		Username string          `json:"username"`
		Password string          `json:"password"`
		Monitors []socketMonitor `json:"monitors"`
	}{username, password, list})
	b64 := base64.StdEncoding.EncodeToString(raw)

	script := `
let io;
try {
  io = require('/app/node_modules/socket.io-client').io;
} catch(e) {
  process.stderr.write('socket.io-client not found: ' + e.message + '\n');
  process.exit(1);
}
const d = JSON.parse(Buffer.from('` + b64 + `', 'base64').toString('utf8'));
const s = io('http://localhost:3001', {transports: ['polling', 'websocket'], timeout: 10000, reconnection: false});
const deadline = setTimeout(() => { process.stderr.write('deadline_exceeded\n'); s.disconnect(); process.exit(1); }, 120000);

s.on('connect_error', e => { process.stderr.write('connect_error:' + e.message + '\n'); clearTimeout(deadline); process.exit(1); });
s.on('disconnect', () => { clearTimeout(deadline); });

// addresses that earlier versions got wrong
const moved = {'http://authentik-server.authentik.svc.cluster.local:9000': 'http://authentik-server.authentik.svc.cluster.local:80/-/health/live/'};
// After login the server pushes the full monitor list; remember the names so a
// re-run (sync after an addon install) never creates duplicates.
const existing = new Map();
let gotList = false;
s.on('monitorList', list => { gotList = true; Object.values(list || {}).forEach(m => existing.set(m.name, m)); });

s.on('connect', () => {
  s.emit('login', {username: d.username, password: d.password}, (r) => {
    if (!r || !r.ok) { process.stderr.write('login_failed:' + (r ? r.msg : 'no_response') + '\n'); clearTimeout(deadline); s.disconnect(); process.exit(1); }

    let i = 0;
    const doAdd = () => {
      if (i >= d.monitors.length) { clearTimeout(deadline); s.disconnect(); process.exit(0); }
      const m = d.monitors[i++];
      const old = existing.get(m.name);
      if (old && moved[old.url]) {
        s.emit('editMonitor', {...old, url: moved[old.url], retryInterval: old.retryInterval || 60, timeout: old.timeout || 48}, (resp) => { console.log((resp && resp.ok ? 'FIXED:' : 'ERR:') + m.name + (resp && resp.ok ? '' : ':' + (resp && resp.msg))); doAdd(); });
        return;
      }
      if (old) { console.log('SKIP:' + m.name); doAdd(); return; }
      const t = setTimeout(() => { console.log('ERR:' + m.name + ':timeout'); doAdd(); }, 30000);
      s.emit('add', m, (resp) => {
        clearTimeout(t);
        if (resp && resp.ok) { console.log('ADD:' + m.name + ':' + m.url); }
        else if (resp && resp.msg && /exist/i.test(resp.msg)) { console.log('SKIP:' + m.name); }
        else { console.log('ERR:' + m.name + ':' + (resp && resp.msg || 'no_response')); }
        doAdd();
      });
    };
    // wait (max 5 s) for the monitor list before adding anything
    let waited = 0;
    const start = () => { if (gotList || waited >= 5000) { doAdd(); return; } waited += 250; setTimeout(start, 250); };
    start();
  });
});
`
	out, _, err := deps.ExecInFirstPod(cfg, "uptime-kuma",
		"app=uptime-kuma",
		[]string{"node", "-e", script}, nil)
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			fmt.Printf("  uptime-kuma:   %s\n", line)
		}
	}
	_ = extTagID
	_ = intTagID
	return err
}

// ── step 3: SQLite tag assignment ─────────────────────────────────────────────

func assignTags(deps Deps, cfg core.Config, extTagID, intTagID int) error {
	raw, _ := json.Marshal(struct {
		ExtID int `json:"extId"`
		IntID int `json:"intId"`
	}{extTagID, intTagID})
	b64 := base64.StdEncoding.EncodeToString(raw)

	script := `
const sqlite3 = require('@louislam/sqlite3').verbose();
const db = new sqlite3.Database('/app/data/kuma.db');
const args = JSON.parse(Buffer.from('` + b64 + `', 'base64').toString('utf8'));

// syncs of earlier versions gave every monitor the same tag again
db.run("DELETE FROM monitor_tag WHERE tag_id IN (?,?) AND id NOT IN (SELECT MIN(id) FROM monitor_tag GROUP BY monitor_id, tag_id, value)", [args.extId, args.intId]);
db.all("SELECT id, name FROM monitor", [], (err, rows) => {
  if (err) { console.error(err.message); db.close(); return; }
  let n = 0;
  rows.forEach(r => {
    const tagId = r.name.includes('[ext]') ? args.extId : r.name.includes('[int]') ? args.intId : null;
    if (!tagId) return;
    db.run("INSERT INTO monitor_tag (monitor_id, tag_id, value) SELECT ?,?,'' WHERE NOT EXISTS (SELECT 1 FROM monitor_tag WHERE monitor_id=? AND tag_id=?)", [r.id, tagId, r.id, tagId],
      function (e) { if (!e) n += this.changes; });
  });
  setTimeout(() => { console.log('tags_assigned:' + n); db.close(); }, 500);
});
`
	out, _, err := deps.ExecInFirstPod(cfg, "uptime-kuma",
		"app=uptime-kuma",
		[]string{"node", "-e", script}, nil)
	if out != "" {
		fmt.Printf("  uptime-kuma: %s\n", strings.TrimSpace(out))
	}
	return err
}

// ── internal helpers ──────────────────────────────────────────────────────────

// clusterDomain returns the cluster's public domain from cfg, or "".
func clusterDomain(cfg core.Config) string {
	d := strings.TrimSpace(health.EnvString(cfg.RawEnv, "CLOUDFLARE_DOMAIN"))
	if d == "" {
		d = strings.TrimSpace(health.EnvString(cfg.RawEnv, "ADDON_TRAEFIK_ACME_DOMAIN"))
	}
	return d
}
