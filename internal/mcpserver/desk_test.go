package mcpserver

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDesk(t *testing.T) {
	d := Desk{Dir: filepath.Join(t.TempDir(), "claude")}
	if s, err := d.State(); err != nil || s.Level != Off {
		t.Fatal(s, err)
	}
	if err := d.Allow(State{Level: Change, Config: "a.env"}); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(d.Dir); st.Mode().Perm() != 0o700 {
		t.Error("others can read the folder")
	}
	c := control{dir: d.Dir, pickup: 5 * time.Second, wait: 5 * time.Second}
	ask := func(level Level, now time.Time, args ...string) (string, []Request) {
		t.Helper()
		id := make(chan string, 1)
		go func() { s, _ := c.submit(context.Background(), "x", args); id <- s }()
		var got []Request
		for range 200 {
			if got = d.Take(level, now); got != nil {
				d.Answer(got[0].ID, "running", "")
				break
			}
			if files, _ := filepath.Glob(filepath.Join(d.Dir, "*.status.json")); len(files) > 0 {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		i := <-id
		s, err := c.status(i)
		if err != nil {
			t.Fatal(err)
		}
		_ = os.Remove(filepath.Join(d.Dir, i+".status.json"))
		return s.State, got
	}
	now := time.Now()
	if s, got := ask(Change, now, "app", "install", "jellyfin"); s != "running" || len(got) != 1 || got[0].Need != Change {
		t.Error(s, got)
	}
	for _, no := range [][]string{{"app", "remove", "jellyfin"}, {"destroy", "--yes"}, {"hetzner", "order"}, {"scale", "add", "1; reboot"}, {"scale", "remove", "w1", "--force"}} {
		if s, got := ask(Change, now, no...); s != "denied" || got != nil {
			t.Error(no, s, got)
		}
	}
	if s, _ := ask(Confirm, now.Add(time.Hour), "app", "remove", "jellyfin"); s != "denied" {
		t.Error("an old request was taken:", s)
	}

	id := "0123456789ab"
	d.Log(id, "one")
	d.Log(id, "two")
	d.Answer(id, "done", "")
	if out, err := c.follow(context.Background(), id); err != nil || !strings.Contains(out, "Done.") || !strings.Contains(out, "one\ntwo") {
		t.Error(out, err)
	}
	d.Clean(now.Add(8 * 24 * time.Hour))
	if _, err := c.status(id); err == nil {
		t.Error("old files stay")
	}
}
