package lifecycle

// helmout.go – what people see of helm. It reads the lists of all charts for
// every add-on, repeats warnings of the API server that look like errors, and
// is silent for minutes while it waits.

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/core"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var (
	reposRead = map[string]bool{}
	reposMu   sync.Mutex
)

// readRepo makes the current charts of one repository known, once in each run.
func readRepo(ctx context.Context, repo, url string) error {
	reposMu.Lock()
	defer reposMu.Unlock()
	if reposRead[repo] {
		return nil
	}
	if out, err := RunHelmCapture(ctx, []string{"repo", "add", repo, url, "--force-update"}, false); err != nil {
		return fmt.Errorf("helm repo %s: %w: %s", repo, err, strings.TrimSpace(out))
	}
	if out, err := RunHelmCapture(ctx, []string{"repo", "update", repo}, false); err != nil {
		return fmt.Errorf("helm repo %s: %w: %s", repo, err, strings.TrimSpace(out))
	}
	reposRead[repo] = true
	return nil
}

// apiWarning is a line in which helm passes on a hint of the API server, for
// example that a pod would not meet a stricter level than the one enforced.
var apiWarning = regexp.MustCompile(`^[IWE]\d{4} .*warnings\.go:\d+\] `)

// helmOutput passes on lines, without those hints and without the notes of the
// chart: they explain steps that proxkube does itself.
type helmOutput struct {
	mu    sync.Mutex
	to    io.Writer
	rest  []byte
	notes bool
}

func (h *helmOutput) Write(p []byte) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.rest = append(h.rest, p...)
	for {
		i := bytes.IndexByte(h.rest, '\n')
		if i < 0 {
			return len(p), nil
		}
		h.line(string(h.rest[:i]))
		h.rest = h.rest[i+1:]
	}
}

func (h *helmOutput) line(l string) {
	l = strings.TrimRight(l, "\r")
	switch {
	case strings.HasPrefix(l, "Error:"):
		h.notes = false
	case l == "NOTES:":
		h.notes = true
	}
	if !h.notes && !apiWarning.MatchString(l) {
		fmt.Fprintln(h.to, l)
	}
}

func (h *helmOutput) close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.rest) > 0 {
		h.line(string(h.rest))
		h.rest = nil
	}
}

func (h *helmOutput) say(s string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	fmt.Fprintln(h.to, s)
}

const helmBeat = 20 * time.Second

// runHelmWatched says every 20 seconds what helm is still waiting for.
func runHelmWatched(ctx context.Context, args []string, waiting func() string) error {
	out := &helmOutput{to: os.Stdout}
	defer out.close()
	cmd := exec.CommandContext(ctx, "helm", args...)
	cmd.Stdout, cmd.Stderr = out, out
	if waiting == nil {
		return cmd.Run()
	}
	done := make(chan struct{})
	defer close(done)
	go beat(out, done, helmBeat, waiting)
	return cmd.Run()
}

// RunHelmUpgrade runs helm like an installation and also returns its output.
func RunHelmUpgrade(ctx context.Context, cfg core.Config, ns string, args []string) (string, error) {
	out := &helmOutput{to: os.Stdout}
	defer out.close()
	var all bytes.Buffer
	both := io.MultiWriter(out, &all)
	cmd := exec.CommandContext(ctx, "helm", args...)
	cmd.Stdout, cmd.Stderr = both, both
	done := make(chan struct{})
	defer close(done)
	go beat(out, done, helmBeat, func() string { return waitingFor(cfg, ns) })
	err := cmd.Run()
	return all.String(), err
}

func beat(out *helmOutput, done <-chan struct{}, every time.Duration, waiting func() string) {
	start, t := time.Now(), time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case <-t.C:
			if w := waiting(); w != "" {
				out.say(fmt.Sprintf("  still starting after %s: %s", time.Since(start).Round(time.Second), w))
			}
		}
	}
}

// waitingFor names the pods of a namespace that are not ready yet.
func waitingFor(cfg core.Config, ns string) string {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pods, err := client.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return ""
	}
	return notReady(pods.Items)
}

func notReady(pods []corev1.Pod) string {
	var out []string
	more := 0
	for _, p := range pods {
		if p.Status.Phase == corev1.PodSucceeded || podReady(p) {
			continue
		}
		if len(out) == 4 {
			more++
			continue
		}
		out = append(out, p.Name+podProblem(p))
	}
	if more > 0 {
		out = append(out, fmt.Sprintf("+%d", more))
	}
	return strings.Join(out, ", ")
}

func podReady(p corev1.Pod) bool {
	for _, c := range p.Status.Conditions {
		if c.Type == corev1.PodReady {
			return c.Status == corev1.ConditionTrue
		}
	}
	return false
}

// podProblem is why a container does not run, and how often it was restarted.
func podProblem(p corev1.Pod) string {
	for _, c := range append(append([]corev1.ContainerStatus{}, p.Status.InitContainerStatuses...), p.Status.ContainerStatuses...) {
		if w := c.State.Waiting; w != nil && w.Reason != "" && w.Reason != "PodInitializing" && w.Reason != "ContainerCreating" {
			return fmt.Sprintf(" (%s, %d restarts)", w.Reason, c.RestartCount)
		}
	}
	return ""
}
