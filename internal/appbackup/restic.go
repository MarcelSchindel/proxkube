package appbackup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// Tags of the snapshots. Every volume of an app is a snapshot of its own, the
// ones with the same run belong together.
const (
	tagApp    = "app:"
	tagVolume = "volume:"
	tagRun    = "run:"
	tagBefore = "before:"
	tagLive   = "live" // copied while the app was running, only to save time
)

type snapshot struct {
	ID      string    `json:"id"`
	Time    time.Time `json:"time"`
	Tags    []string  `json:"tags"`
	Summary struct {
		Bytes int64 `json:"total_bytes_processed"`
	} `json:"summary"`
}

func (s snapshot) tag(prefix string) string {
	for _, t := range s.Tags {
		if v, ok := strings.CutPrefix(t, prefix); ok {
			return v
		}
	}
	return ""
}

// backups puts the snapshots of one run together, the newest first.
func backups(list []snapshot) []Backup {
	by := map[string]*Backup{}
	for _, s := range list {
		app, run, vol := s.tag(tagApp), s.tag(tagRun), s.tag(tagVolume)
		if app == "" || run == "" || vol == "" || slices.Contains(s.Tags, tagLive) {
			continue
		}
		b := by[app+"/"+run]
		if b == nil {
			b = &Backup{App: app, Run: run, Time: s.Time, Before: s.tag(tagBefore)}
			by[app+"/"+run] = b
		}
		b.Volumes = append(b.Volumes, vol)
		b.Bytes += s.Summary.Bytes
		if s.Time.Before(b.Time) {
			b.Time = s.Time
		}
	}
	out := make([]Backup, 0, len(by))
	for _, b := range by {
		slices.Sort(b.Volumes)
		out = append(out, *b)
	}
	slices.SortFunc(out, func(a, b Backup) int {
		if c := b.Time.Compare(a.Time); c != 0 {
			return c
		}
		return strings.Compare(a.App, b.App)
	})
	return out
}

// Restic runs the program of that name.
type Restic func(ctx context.Context, args ...string) ([]byte, error)

// resticExit is the error of restic with its number.
type resticExit struct {
	code int
	text string
}

func (e resticExit) Error() string { return e.text }

// exit codes of restic
const (
	exitIncomplete = 3  // some files could not be read
	exitNoRepo     = 10 // there is no repository yet
	exitLocked     = 11
	exitPassword   = 12
)

func exitCode(err error) int {
	var e resticExit
	if errors.As(err, &e) {
		return e.code
	}
	return 0
}

// RunRestic starts restic. Where the backup is, and its password, come from
// the environment.
func RunRestic(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "restic", args...) //nolint:gosec // arguments are ours
	if strings.HasPrefix(os.Getenv("RESTIC_REPOSITORY"), "sftp:") {
		cmd.Args = append([]string{"restic", "-o", sshOptions}, args...)
	}
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) } // it removes its lock
	cmd.WaitDelay = 20 * time.Second
	var out, bad bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &bad
	err := cmd.Run()
	if err == nil {
		return out.Bytes(), nil
	}
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	}
	return out.Bytes(), resticExit{code, explain(code, lastLines(bad.String(), 3), err)}
}

func explain(code int, text string, err error) string {
	switch {
	case code == exitPassword:
		return "the password does not belong to the backups that are already there"
	case code == exitNoRepo:
		return "there are no backups at this place: the disk may not be mounted, or the folder was moved"
	case code == exitLocked:
		return "another backup is running at the same place"
	case strings.Contains(text, "Permission denied (publickey"):
		return "the server does not accept the SSH key"
	case text == "":
		return err.Error()
	}
	return text
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(strings.Join(lines[max(len(lines)-n, 0):], " "))
}

const answerLimit = 45 * time.Second

// Prepare makes the place ready. Only the setup does this: if a disk is not
// mounted later, a nightly backup must fail and not begin anew on another disk.
func Prepare(ctx context.Context, restic Restic) (existing int, err error) {
	try, cancel := context.WithTimeout(ctx, answerLimit) // restic itself tries for a quarter of an hour
	defer cancel()
	_, err = restic(try, "cat", "config")
	if try.Err() != nil && ctx.Err() == nil {
		return 0, fmt.Errorf("no answer from there: %w", err)
	}
	if exitCode(err) == exitNoRepo {
		if _, err = restic(ctx, "init"); err != nil {
			return 0, fmt.Errorf("cannot write there: %w", err)
		}
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	list, err := List(ctx, restic, "")
	return len(list), err
}

// List returns what can be brought back, of one app or of all.
func List(ctx context.Context, restic Restic, app string) ([]Backup, error) {
	args := []string{"snapshots", "--json", "--no-lock"}
	if app != "" {
		args = append(args, "--tag", tagApp+app)
	}
	list, err := snapshots(ctx, restic, args...)
	return backups(list), err
}

func snapshots(ctx context.Context, restic Restic, args ...string) ([]snapshot, error) {
	out, err := restic(ctx, args...)
	if err != nil {
		return nil, err
	}
	var list []snapshot
	if err := json.Unmarshal(bytes.TrimSpace(out), &list); err != nil {
		return nil, fmt.Errorf("unexpected answer of restic: %w", err)
	}
	return list, nil
}

// clean forgets old backups and frees the space.
func clean(ctx context.Context, restic Restic, s Settings) error {
	if _, err := restic(ctx, "forget", "--tag", tagLive, "--unsafe-allow-remove-all"); err != nil {
		return err
	}
	_, err := restic(ctx, "forget", "--group-by", "host", "--keep-daily", fmt.Sprint(s.Daily), "--keep-weekly", fmt.Sprint(s.Weekly), "--keep-monthly", fmt.Sprint(s.Monthly),
		"--keep-within", "3d", "--prune") // what was made before going back stays for three days at least
	return err
}
