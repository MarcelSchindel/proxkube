package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/addon"
)

// addon_outdated.go — `proxkube addon-outdated`: installed chart version of
// every Helm-based addon vs. the newest version in its repo, as JSON for
// proxkube Desktop's update badges. Repo output is captured so stdout stays
// valid JSON.

type outdatedEntry struct {
	Addon        string `json:"addon"`
	Chart        string `json:"chart"`
	Installed    string `json:"installed"`
	Latest       string `json:"latest,omitempty"`
	AppInstalled string `json:"appInstalled,omitempty"`
	AppLatest    string `json:"appLatest,omitempty"`
	Outdated     bool   `json:"outdated"`
	Error        string `json:"error,omitempty"`
	// Note says why there is no version: the entry is not left out silently.
	Note string `json:"note,omitempty"`
}

type helmListEntry struct {
	Name       string `json:"name"`
	Namespace  string `json:"namespace"`
	Chart      string `json:"chart"`
	AppVersion string `json:"app_version"`
}

type helmSearchEntry struct {
	Name       string `json:"name"`
	Version    string `json:"version"`
	AppVersion string `json:"app_version"`
}

func runAddonOutdated(cfg runtimeConfig) error {
	out, err := gatherOutdated(cfg)
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(map[string]any{"addons": out}, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}

func gatherOutdated(cfg runtimeConfig) ([]outdatedEntry, error) {
	exportKubeconfig(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	raw, err := runHelmCapture(ctx, []string{"list", "-A", "-o", "json"}, false)
	if err != nil {
		return nil, fmt.Errorf("helm list: %w: %s", err, strings.TrimSpace(raw))
	}
	var releases []helmListEntry
	if err := json.Unmarshal([]byte(raw), &releases); err != nil {
		return nil, fmt.Errorf("parse helm list: %w", err)
	}
	byRelease := map[string]helmListEntry{}
	for _, r := range releases {
		byRelease[r.Namespace+"/"+r.Name] = r
	}

	out := []outdatedEntry{}
	reposAdded := map[string]bool{}
	for _, d := range addon.Registry {
		if d.HelmRelease == "" || d.HelmChart == "" || strings.HasPrefix(d.HelmChart, "oci://") {
			continue
		}
		rel, ok := byRelease[d.HelmNamespace+"/"+d.HelmRelease]
		if !ok {
			continue
		}
		out = append(out, checkChartVersion(ctx, d.Name, d.HelmChart, rel, reposAdded))
	}
	if rows, err := fetchAddonStatus(cfg); err == nil {
		out = append(out, withoutChart(rows, out)...)
	}
	return out, nil
}

// withoutChart lists the installed add-ons that no chart version is known for.
func withoutChart(rows []addon.Row, known []outdatedEntry) []outdatedEntry {
	have := map[string]bool{}
	for _, e := range known {
		have[e.Addon] = true
	}
	var out []outdatedEntry
	for _, r := range rows {
		if r.Status == "installed" && !have[r.Name] {
			out = append(out, outdatedEntry{Addon: r.Name, Note: "not installed with a Helm chart, updates are not checked. Installing it again pulls the current image"})
		}
	}
	return out
}

// checkChartVersion looks up the newest version of chart in its repo (adding
// the repo once per run) and compares it with the installed release.
func checkChartVersion(ctx context.Context, name, chart string, rel helmListEntry, reposAdded map[string]bool) outdatedEntry {
	chartName := chart[strings.LastIndex(chart, "/")+1:]
	e := outdatedEntry{Addon: name, Chart: chart, Installed: strings.TrimPrefix(rel.Chart, chartName+"-"), AppInstalled: rel.AppVersion}
	repo := strings.SplitN(chart, "/", 2)[0]
	if !reposAdded[repo] {
		if url := addon.HelmRepoURLs[repo]; url != "" {
			_, _ = runHelmCapture(ctx, []string{"repo", "add", repo, url, "--force-update"}, false)
		}
		reposAdded[repo] = true
	}
	res, err := runHelmCapture(ctx, []string{"search", "repo", chart, "-o", "json"}, false)
	var hits []helmSearchEntry
	if err != nil || json.Unmarshal([]byte(res), &hits) != nil {
		e.Error = strings.TrimSpace(res)
	}
	for _, h := range hits {
		if h.Name == chart {
			e.Latest, e.AppLatest = h.Version, h.AppVersion
			e.Outdated = compareVersions(h.Version, e.Installed) > 0
		}
	}
	return e
}

// compareVersions compares dotted versions numerically ("1.10.0" > "1.9.3"),
// ignoring a leading "v"; a pre-release suffix ("-rc.1") sorts before the release.
func compareVersions(a, b string) int {
	split := func(v string) ([]int, bool) {
		v = strings.TrimPrefix(v, "v")
		pre := false
		if i := strings.IndexAny(v, "-+"); i >= 0 {
			pre = v[i] == '-'
			v = v[:i]
		}
		nums := make([]int, 0, 4)
		for _, p := range strings.Split(v, ".") {
			n, _ := strconv.Atoi(p)
			nums = append(nums, n)
		}
		return nums, pre
	}
	na, preA := split(a)
	nb, preB := split(b)
	for i := 0; i < len(na) || i < len(nb); i++ {
		var x, y int
		if i < len(na) {
			x = na[i]
		}
		if i < len(nb) {
			y = nb[i]
		}
		if x != y {
			if x > y {
				return 1
			}
			return -1
		}
	}
	switch {
	case preA && !preB:
		return -1
	case !preA && preB:
		return 1
	}
	return 0
}
