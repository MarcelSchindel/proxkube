package hetzner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

//go:embed scripts/*.sh
var scriptFS embed.FS

// script returns an embedded script with its placeholders filled in.
func script(name string, repl map[string]string) string {
	read := func(n string) string {
		b, err := scriptFS.ReadFile("scripts/" + n + ".sh")
		if err != nil {
			panic(err) // embedded at build time
		}
		return strings.ReplaceAll(string(b), "\r\n", "\n")
	}
	s := strings.ReplaceAll(read(name), "@@FIX_BOOT@@", read("fix-boot"))
	s = strings.ReplaceAll(s, "@@CFS_READY@@", strings.TrimSuffix(read("cfs-ready"), "\n"))
	for k, v := range repl {
		s = strings.ReplaceAll(s, "@@"+k+"@@", strings.TrimRight(v, "\n"))
	}
	return s
}

// Remote runs commands on the server as root.
type Remote interface {
	// Run feeds stdin to command and returns its standard output.
	Run(ctx context.Context, command, stdin string) (string, error)
	// Forget drops the pinned host key (the next connection pins a new one).
	Forget() error
	// Pin accepts only this host key from now on ("ssh-ed25519 AAAA…").
	Pin(hostKey string) error
	// Fingerprints returns the MD5 fingerprints of the pinned host keys.
	Fingerprints(ctx context.Context) ([]string, error)
}

// SSH is the Remote that uses the system's ssh program.
type SSH struct {
	Host, Key string
	// KnownHosts is a file only for this server.
	KnownHosts string
}

// Run implements Remote.
func (s *SSH) Run(ctx context.Context, command, stdin string) (string, error) {
	check := "accept-new"
	if s.Known() {
		check = "yes" // a key is pinned: nothing else will do
	}
	cmd := exec.CommandContext(ctx, "ssh",
		"-i", s.Key, "-o", "IdentitiesOnly=yes", "-o", "BatchMode=yes",
		"-o", "StrictHostKeyChecking="+check, "-o", `UserKnownHostsFile="`+s.KnownHosts+`"`, "-o", "GlobalKnownHostsFile=none",
		"-o", "HostKeyAlgorithms=ssh-ed25519", "-o", "UpdateHostKeys=no",
		"-o", "LogLevel=ERROR", "-o", "ConnectTimeout=10", "-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=4",
		"root@"+s.Host, command)
	cmd.Stdin = strings.NewReader(stdin)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(errOut.String()); msg != "" {
			return out.String(), fmt.Errorf("%w: %s", err, msg)
		}
		return out.String(), err
	}
	return out.String(), nil
}

// Known reports whether the server's host key is pinned already.
func (s *SSH) Known() bool {
	st, err := os.Stat(s.KnownHosts)
	return err == nil && st.Size() > 0
}

// Forget implements Remote.
func (s *SSH) Forget() error {
	if err := os.Remove(s.KnownHosts); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Pin implements Remote.
func (s *SSH) Pin(hostKey string) error {
	if err := os.MkdirAll(filepath.Dir(s.KnownHosts), 0o700); err != nil {
		return err
	}
	return os.WriteFile(s.KnownHosts, []byte(s.Host+" "+hostKey+"\n"), 0o600)
}

// Fingerprints implements Remote.
func (s *SSH) Fingerprints(ctx context.Context) ([]string, error) {
	out, err := exec.CommandContext(ctx, "ssh-keygen", "-l", "-E", "md5", "-f", s.KnownHosts).Output()
	if err != nil {
		return nil, fmt.Errorf("ssh-keygen: %w", err)
	}
	return md5Fingerprint.FindAllString(string(out), -1), nil
}

// TrustLocally replaces the server's entry in the user's own known_hosts, so
// that every other ssh call (engine, Desktop, terminal) accepts the new system.
func (s *SSH) TrustLocally(ctx context.Context) error {
	pinned, err := os.ReadFile(s.KnownHosts)
	if err != nil {
		return err
	}
	file := filepath.Join(os.Getenv("HOME"), ".ssh", "known_hosts")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	if _, err := os.Stat(file); err == nil {
		// the old key belongs to a system that no longer exists
		if out, err := exec.CommandContext(ctx, "ssh-keygen", "-R", s.Host, "-f", file).CombinedOutput(); err != nil {
			return fmt.Errorf("ssh-keygen -R: %w: %s", err, strings.TrimSpace(string(out)))
		}
	}
	f, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(pinned)
	return err
}

// Long scripts run detached on the server, so a dropped connection or a closed
// laptop does not stop an installation half way. Running the same script again
// attaches to it; one that has already succeeded is not repeated.
const (
	jobStart = `set -e; mkdir -p /root/.proxkube; cd /root/.proxkube; n=%[1]s
cat > "$n.new"
if [ -f "$n.pid" ] && kill -0 "$(cat "$n.pid")" 2>/dev/null; then echo running; exit 0; fi
if [ "$(cat "$n.rc" 2>/dev/null)" = 0 ]; then echo finished; exit 0; fi
mv "$n.new" "$n.sh"; rm -f "$n.rc" "$n.log"; touch "$n.log"
setsid nohup bash -c 'echo $$ > "$0.pid"; bash "$0.sh" > "$0.log" 2>&1; echo $? > "$0.rc"' "$n" </dev/null >/dev/null 2>&1 &
sleep 1; echo started`
	jobPoll = `cd /root/.proxkube && n=%[1]s; rc=$(cat "$n.rc" 2>/dev/null)
alive=0; kill -0 "$(cat "$n.pid" 2>/dev/null)" 2>/dev/null && alive=1
tail -c +%[2]d "$n.log"; printf '\n@@JOB rc=%%s alive=%%s\n' "$rc" "$alive"`
)

var jobStatus = regexp.MustCompile(`\n@@JOB rc=(\d*) alive=([01])\n$`)

// runJob starts the script (or attaches to it) and returns its complete log.
func (p *Provisioner) runJob(ctx context.Context, name, body string, timeout time.Duration) (string, error) {
	sum := sha256.Sum256([]byte(body))
	id := name + "-" + hex.EncodeToString(sum[:4])
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	state, err := p.Remote.Run(ctx, fmt.Sprintf(jobStart, id), body)
	if err != nil {
		return "", fmt.Errorf("%s: start: %w", name, err)
	}
	if strings.Contains(state, "running") {
		p.logf("  already running on the server – following it")
	}
	var log strings.Builder
	shown, gone := 0, 0
	for {
		out, err := p.Remote.Run(ctx, fmt.Sprintf(jobPoll, id, log.Len()+1), "")
		m := jobStatus.FindStringSubmatchIndex(out)
		if err == nil && m != nil {
			log.WriteString(out[:m[0]])
			shown = p.showLines(log.String(), shown)
			rc, alive := out[m[2]:m[3]], out[m[4]:m[5]] == "1"
			if rc == "0" {
				return log.String(), nil
			}
			if rc != "" {
				return log.String(), fmt.Errorf("%s failed on the server (exit code %s), full log there: /root/.proxkube/%s.log", name, rc, id)
			}
			if gone++; alive {
				gone = 0
			}
			if gone > 3 {
				return log.String(), fmt.Errorf("%s ended without a result (server restarted?) – run the setup again", name)
			}
		} // a dropped connection is not an error: the job goes on, ask again
		if err := p.sleep(ctx, 5*time.Second); err != nil {
			return log.String(), fmt.Errorf("%s: no end after %s – it keeps running on the server; run the setup again to follow it", name, timeout)
		}
	}
}

// showLines prints the complete lines of log after position from.
func (p *Provisioner) showLines(log string, from int) int {
	end := strings.LastIndexByte(log, '\n') + 1
	if end <= from {
		return from
	}
	for _, l := range strings.Split(log[from:end], "\n") {
		if i := strings.LastIndexByte(l, '\r'); i >= 0 {
			l = l[i+1:]
		}
		if l = strings.TrimSpace(ansi.ReplaceAllString(l, "")); l != "" && !strings.HasPrefix(l, "PK_") {
			p.logf("    %s", l)
		}
	}
	return end
}

var ansi = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)
