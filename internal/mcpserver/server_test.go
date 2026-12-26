package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type fake struct {
	t      *testing.T
	dir    string
	client *mcp.ClientSession
	ran    [][]string
	out    string
	err    error
}

// start connects a client to a server whose commands are only recorded.
func start(t *testing.T, level Level) *fake {
	t.Helper()
	f := &fake{t: t, dir: t.TempDir()}
	s := newServer(Options{Control: f.dir, Load: func(string) (Cluster, error) {
		return Cluster{Env: map[string]string{"GITEA_ADMIN_PASSWORD": "hunter2hunter2", "PROXMOX_SSH_KEY": "/home/me/key"}}, nil
	}})
	s.ctl.pickup, s.ctl.wait = 500*time.Millisecond, time.Second
	s.run = func(_ context.Context, _ State, _ Cluster, args []string) (string, error) {
		f.ran = append(f.ran, args)
		return f.out, f.err
	}
	f.write("state.json", State{Level: level, Engine: "proxkube"})
	ct, st := mcp.NewInMemoryTransports()
	if _, err := s.build().Connect(context.Background(), st, nil); err != nil {
		t.Fatal(err)
	}
	var err error
	if f.client, err = mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(context.Background(), ct, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.client.Close() })
	return f
}

func (f *fake) write(name string, v any) {
	b, err := json.Marshal(v)
	if err == nil {
		err = os.WriteFile(filepath.Join(f.dir, name), b, 0o600)
	}
	if err != nil {
		f.t.Error(err)
	}
}

func (f *fake) call(name string, args map[string]any) (string, bool) {
	f.t.Helper()
	r, err := f.client.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return err.Error(), false
	}
	var b strings.Builder
	for _, c := range r.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String(), !r.IsError
}

// app answers the first request the way proxkube Desktop does.
func (f *fake) app(answer status, log string) <-chan request {
	got := make(chan request, 1)
	go func() {
		for range 100 {
			files, _ := filepath.Glob(filepath.Join(f.dir, "*.request.json"))
			if len(files) == 1 {
				var r request
				b, _ := os.ReadFile(files[0])
				_ = json.Unmarshal(b, &r)
				_ = os.WriteFile(filepath.Join(f.dir, r.ID+".log"), []byte(log), 0o600)
				f.write(r.ID+".status.json", answer)
				_ = os.Remove(files[0])
				got <- r
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		close(got)
	}()
	return got
}

func TestReadsWithoutSecrets(t *testing.T) {
	f := start(t, Read)
	f.out = "user admin hunter2hunter2 key /home/me/key\nDB_PASSWORD=topsecret1 token: abcd1234efgh\nAuthorization: Bearer abcdefgh12345678"
	out, ok := f.call("cluster_status", nil)
	if !ok || !strings.Contains(out, "/home/me/key") {
		t.Errorf("out = %s", out)
	}
	for _, secret := range []string{"hunter2", "topsecret1", "abcd1234efgh", "abcdefgh12345678"} {
		if strings.Contains(out, secret) {
			t.Errorf("%s got out: %s", secret, out)
		}
	}
	f.err = errors.New("exit status 1")
	if out, ok := f.call("cluster_health", nil); ok || strings.Contains(out, "hunter2") {
		t.Errorf("a failed command: %v %s", ok, out)
	}
}

func TestNothingSecretCanBeAskedFor(t *testing.T) {
	f := start(t, Confirm)
	for _, kind := range []string{"secrets", "configmaps", "pods,secrets", "secret/x"} {
		if _, ok := f.call("kubernetes_get", map[string]any{"kind": kind}); ok {
			t.Errorf("%s was allowed", kind)
		}
	}
	if _, ok := f.call("pod_logs", map[string]any{"namespace": "a", "pod": "--kubeconfig=/etc/passwd"}); ok {
		t.Error("an option as a name was allowed")
	}
	if len(f.ran) != 0 {
		t.Errorf("ran %v", f.ran)
	}
	tools, err := f.client.ListTools(context.Background(), nil)
	if err != nil || len(tools.Tools) < 20 {
		t.Fatalf("tools: %v", err)
	}
	for _, tool := range tools.Tools {
		if strings.Contains(tool.Name, "secret") || strings.Contains(tool.Name, "login") || strings.Contains(tool.Name, "hetzner") {
			t.Errorf("tool %s must not exist", tool.Name)
		}
	}
}

func TestLevels(t *testing.T) {
	for _, c := range []struct {
		level Level
		tool  string
		args  map[string]any
	}{
		{Off, "cluster_status", nil},
		{Read, "backup_create", nil},
		{Change, "backup_restore", map[string]any{"name": "etcd-snap-1.db"}},
		{Change, "app_remove", map[string]any{"name": "mealie"}},
	} {
		f := start(t, c.level)
		out, ok := f.call(c.tool, c.args)
		if ok || !strings.Contains(out, "not enabled") {
			t.Errorf("%s at level %d: %s", c.tool, c.level, out)
		}
		if left, _ := filepath.Glob(filepath.Join(f.dir, "*.request.json")); len(left)+len(f.ran) != 0 {
			t.Errorf("%s reached the app", c.tool)
		}
	}
}

func TestActionsGoThroughTheApp(t *testing.T) {
	f := start(t, Confirm)
	got := f.app(status{State: "done"}, "restored with hunter2hunter2\n")
	out, ok := f.call("backup_restore", map[string]any{"name": "etcd-snap-1.db"})
	if r := <-got; !ok || strings.Join(r.Args, " ") != "etcd-snap restore etcd-snap-1.db --yes" {
		t.Errorf("request = %+v, out = %s", r, out)
	}
	if !strings.Contains(out, "Done") || !strings.Contains(out, "restored") || strings.Contains(out, "hunter2") {
		t.Errorf("out = %s", out)
	}
	if len(f.ran) != 0 {
		t.Errorf("the server ran it itself: %v", f.ran)
	}

	// not confirmed yet: the job can be followed
	got = f.app(status{State: "waiting"}, "")
	out, _ = f.call("certificates_renew", nil)
	r := <-got
	if !strings.Contains(out, "confirm") || !strings.Contains(out, r.ID) {
		t.Errorf("out = %s", out)
	}
	f.write(r.ID+".status.json", status{State: "denied"})
	if out, _ := f.call("job_status", map[string]any{"job_id": r.ID}); !strings.Contains(out, "Not done") {
		t.Errorf("status = %s", out)
	}
	if _, ok := f.call("job_status", map[string]any{"job_id": "../state"}); ok {
		t.Error("a path as a job id was allowed")
	}
}

func TestWithoutTheAppNothingHappens(t *testing.T) {
	f := start(t, Change)
	out, ok := f.call("app_install", map[string]any{"name": "mealie"})
	if ok || !strings.Contains(out, "Nothing was changed") {
		t.Errorf("out = %s", out)
	}
	// the request must not wait for a later start of the app
	if left, _ := filepath.Glob(filepath.Join(f.dir, "*.request.json*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}
