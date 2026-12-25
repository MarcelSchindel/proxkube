package mobile

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"k8s.io/apimachinery/pkg/util/version"

	addonpkg "github.com/MarcelSchindel/proxkube/internal/addon"
)

// Update is an add-on with a newer chart version.
type Update struct {
	Addon     string `json:"addon"`
	Installed string `json:"installed"`
	Latest    string `json:"latest"`
}

const updateInterval = 12 * time.Hour

// updateChecker knows the newest chart version of every Helm add-on. Installed
// versions come from the helm.sh/chart label – Helm's own release data lives in
// Secrets, which this app cannot read.
type updateChecker struct {
	http *http.Client

	mu     sync.Mutex
	latest map[string]string // add-on → version
}

func newUpdateChecker() *updateChecker {
	return &updateChecker{http: &http.Client{Timeout: time.Minute}, latest: map[string]string{}}
}

func (u *updateChecker) run(ctx context.Context) {
	for {
		u.refresh(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(updateInterval):
		}
	}
}

func (u *updateChecker) refresh(ctx context.Context) {
	repos := map[string][]string{} // repo URL → charts
	addonOf := map[string][]string{}
	for _, d := range addonpkg.Registry {
		repo, chart, ok := strings.Cut(d.HelmChart, "/")
		repoURL := addonpkg.HelmRepoURLs[repo]
		if !ok || repoURL == "" {
			continue
		}
		repos[repoURL] = append(repos[repoURL], chart)
		addonOf[repoURL+" "+chart] = append(addonOf[repoURL+" "+chart], d.Name)
	}
	for repoURL, charts := range repos {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(repoURL, "/")+"/index.yaml", http.NoBody)
		if err != nil {
			continue
		}
		resp, err := u.http.Do(req)
		if err != nil {
			continue
		}
		if resp.StatusCode == http.StatusOK {
			found := newestVersions(resp.Body, charts)
			u.mu.Lock()
			for chart, v := range found {
				for _, a := range addonOf[repoURL+" "+chart] {
					u.latest[a] = v
				}
			}
			u.mu.Unlock()
		}
		resp.Body.Close()
	}
}

// newestVersions scans a Helm index.yaml line by line for the newest stable
// version of each chart. Some indexes are > 10 MB; parsing them as YAML would
// need more memory than the whole app.
func newestVersions(r io.Reader, charts []string) map[string]string {
	out := map[string]string{}
	best := map[string]*version.Version{}
	chart, inEntries := "", false
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "entries:":
			inEntries = true
		case line != "" && line[0] != ' ' && line[0] != '-':
			inEntries = false
		case !inEntries:
		case strings.HasPrefix(line, "  ") && len(line) > 2 && line[2] != ' ' && line[2] != '-':
			chart = strings.Trim(strings.TrimSuffix(strings.TrimSpace(line), ":"), `"'`)
			if !slices.Contains(charts, chart) {
				chart = ""
			}
		case chart != "" && (strings.HasPrefix(line, "    version: ") || strings.HasPrefix(line, "  - version: ")):
			raw := strings.Trim(strings.TrimSpace(line[len("    version: "):]), `"'`)
			v, err := version.ParseSemantic(raw)
			if err == nil && v.PreRelease() == "" && (best[chart] == nil || best[chart].LessThan(v)) {
				best[chart], out[chart] = v, raw
			}
		}
	}
	return out
}

// compare returns the add-ons whose chart label ("traefik-34.1.0", keyed by
// namespace/label) is older than the newest version.
func (u *updateChecker) compare(charts map[string]string) []Update {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := []Update{}
	for _, d := range addonpkg.Registry {
		_, chart, ok := strings.Cut(d.HelmChart, "/")
		latest, err := version.ParseSemantic(u.latest[d.Name])
		if !ok || err != nil {
			continue
		}
		for key, label := range charts {
			ns, _, _ := strings.Cut(key, "/")
			raw, isChart := strings.CutPrefix(label, chart+"-")
			raw = strings.ReplaceAll(raw, "_", "+") // labels cannot contain "+"
			if v, err := version.ParseSemantic(raw); isChart && err == nil && ns == d.HelmNamespace && v.LessThan(latest) {
				out = append(out, Update{Addon: d.Name, Installed: raw, Latest: u.latest[d.Name]})
				break
			}
		}
	}
	return out
}
