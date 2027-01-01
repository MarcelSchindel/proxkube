package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/MarcelSchindel/proxkube/internal/cluster/ready"
	"github.com/MarcelSchindel/proxkube/internal/ui"
)

// pages_health.go – the section Health.

func longhornVolumes(cfg runtimeConfig) ([]ready.Volume, error) {
	return ready.Volumes(func(args ...string) (string, error) { return kubectlRunTimeout(cfg, 15*time.Second, args...) })
}

// everything runs the checks for health and security together.
func everything(cfg runtimeConfig) ([]hSection, error) {
	var h healthData
	var s securityData
	var herr error
	var wg sync.WaitGroup
	wg.Go(func() { h, herr = gatherHealthData(cfg) })
	wg.Go(func() { s, _ = gatherSecurityData(cfg) })
	wg.Wait()
	if herr != nil {
		return nil, herr
	}
	out := h.sections
	for _, c := range h.addonCats {
		sec := hSection{title: "Add-ons: " + c.name}
		for _, a := range c.items {
			it := hItem{label: a.label, value: strings.TrimSpace(a.pods + " pods  " + a.url), status: hOK, bar: -1}
			if !a.ok {
				it.status = hFail
				if a.http != "" {
					it.value += "  HTTP " + a.http
				}
			}
			sec.items = append(sec.items, it)
		}
		out = append(out, sec)
	}
	return append(out, s.sections...), nil
}

var openHealth = report("Check everything", "Nodes, pods, add-ons, certificates, security and backups …", func(cfg runtimeConfig, _ string) (reportData, error) {
	secs, err := everything(cfg)
	_, _, n := countChecks(secs)
	return reportData{sub: plural(n, "check") + ", nothing is changed", right: verdict(secs), draw: func(w int) []string { return checkCards(secs, w) }}, err
})

var openSecurity = report("Security", "Looking at the settings …", func(cfg runtimeConfig, _ string) (reportData, error) {
	d, err := gatherSecurityData(cfg)
	return reportData{sub: "What protects the cluster, and what does not", right: verdict(d.sections), draw: func(w int) []string { return checkCards(d.sections, w) }}, err
})

var openPods = browse("Programs with problems", "Looking at all pods …", func(cfg runtimeConfig, _ string) (browserData, error) {
	list, err := gatherPodHealth(cfg)
	d := browserData{sub: fmt.Sprintf("%d of %d pods", len(list.Rows), list.Total), empty: "✓ All programs run, and none restarts again and again.",
		columns: []ui.Column{{Title: "Pod"}, {Title: "App", Drop: 2}, {Title: "Problem"}, {Title: "Restarts", Right: true}, {Title: "Node", Drop: 1}, {Title: "Age", Right: true, Drop: 3}}}
	for _, r := range list.Rows {
		ns, name := r.Namespace, r.Name
		d.rows = append(d.rows, browserRow{cells: []string{ui.Raw(ui.White, name), ns, ui.Dot(ui.Bad) + " " + ui.C(ui.Red, firstNonEmpty(r.Reason, r.Phase)), fmt.Sprint(r.Restarts), r.Node, ago(r.Age)}, detail: ui.Raw(ui.Dim, r.Message), actions: []rowAction{
			{label: "Show what it says", note: "log", do: func() tea.Cmd { return open("log", followLog(ns, name)) }},
			{label: "Show all details", note: "describe", do: func() tea.Cmd { return open("describe", describePage(ns, name)) }},
			{label: "Start it again", do: func() tea.Cmd {
				return open("job", func(cfg runtimeConfig, path string) (screen, tea.Cmd) {
					return job(jobSpec{title: "Start " + name + " again", ask: "The pod ends normally, and Kubernetes starts a new one.", fn: func(say func(string)) error {
						say("→ ending " + ns + "/" + name)
						return restartPod(cfg, ns, name)
					}})(cfg, path)
				})
			}}}})
	}
	return d, err
})

func describePage(ns, name string) openFunc {
	return report(name, "Asking Kubernetes …", func(cfg runtimeConfig, _ string) (reportData, error) {
		lines, err := describePod(cfg, ns, name)
		return reportData{sub: ns, plain: true, draw: func(w int) []string {
			var out []string
			for _, l := range lines {
				out = append(out, ui.Raw(ui.Text, ui.Cut(strings.ReplaceAll(l, "\t", "    "), w)))
			}
			return out
		}}, err
	})
}

var openCerts = browse("Certificates", "Reading the certificates …", func(cfg runtimeConfig, _ string) (browserData, error) {
	d := browserData{sub: "The ones of Kubernetes are valid for a year", empty: "No certificates found", columns: []ui.Column{{Title: "Certificate"}, {Title: "Valid"}, {Title: "For", Drop: 1}},
		actions: []rowAction{{key: "n", label: "renew the ones of Kubernetes", do: func() tea.Cmd {
			return openJob(jobSpec{title: "Renew the certificates", args: []string{"cert-rotate", "--yes"}, snap: "certificates",
				ask: "All control planes get new certificates, one after the other, and your access to the cluster is updated. Kubernetes may not answer for a moment. Apps go on."})
		}}}}
	for _, c := range gatherCertStatus(cfg) {
		st, text := ui.OK, fmt.Sprintf("%d days left", c.Days)
		switch {
		case c.Error != "" || c.Days == -1 && c.Kind == "kubeadm":
			st, text = ui.Warn, firstNonEmpty(c.Error, "unknown")
		case c.Days < 0:
			st, text = ui.Bad, "expired"
		case c.Days < 30:
			st = ui.Warn
		}
		d.rows = append(d.rows, browserRow{cells: []string{ui.C(ui.White, c.Name), ui.Dot(st) + " " + ui.C(ui.Text, text), c.Detail}})
	}
	return d, nil
})

var openUpdates = browse("Updates", "Comparing with the newest versions …", func(cfg runtimeConfig, _ string) (browserData, error) {
	var list []outdatedEntry
	var appList []appUpdate
	var err, aerr error
	var wg sync.WaitGroup
	wg.Go(func() { list, err = gatherOutdated(cfg) })
	wg.Go(func() { appList, aerr = gatherAppUpdates(cfg) })
	wg.Wait()
	if err = errors.Join(err, aerr); err != nil {
		return browserData{}, err
	}
	slices.SortStableFunc(list, func(a, b outdatedEntry) int {
		if a.Outdated != b.Outdated {
			return map[bool]int{true: -1, false: 1}[a.Outdated]
		}
		return strings.Compare(a.Addon, b.Addon)
	})
	d := browserData{empty: "Nothing is installed yet.", columns: []ui.Column{{Title: "Name"}, {Title: "State"}, {Title: "Installed"}, {Title: "Newest"}}}
	var all []string
	apps := 0
	for _, u := range appList {
		if u.New {
			apps++
		}
		d.rows = append(d.rows, appUpdateRow(u))
	}
	slices.SortStableFunc(d.rows, func(a, b browserRow) int { return len(b.actions) - len(a.actions) })
	for _, e := range list {
		state := ui.Dot(ui.OK) + " " + ui.C(ui.Text, "up to date")
		row := browserRow{}
		switch {
		case e.Note != "":
			state = ui.Dot(ui.Off) + " " + ui.C(ui.Dim, "not checked")
			row.detail = ui.C(ui.Dim, e.Note)
		case e.Error != "":
			state = ui.Dot(ui.Warn) + " " + ui.C(ui.Amber, "no answer")
			row.detail = ui.C(ui.Dim, e.Error)
		case e.Outdated:
			all = append(all, e.Addon)
			state = ui.Dot(ui.Warn) + " " + ui.C(ui.Amber, "update")
			row.actions = []rowAction{{label: "update it", do: func() tea.Cmd {
				return openJob(jobSpec{title: "Update " + e.Addon, args: []string{"addon", "upgrade", e.Addon}, snap: e.Addon, ask: e.Addon + " goes from " + e.Installed + " to " + e.Latest + ". It can restart."})
			}}}
		}
		row.cells = []string{ui.AppTile(e.Addon) + " " + ui.Raw(ui.White, e.Addon), state, e.Installed, e.Latest}
		d.rows = append(d.rows, row)
	}
	d.sub = "everything is up to date"
	if n := len(all) + apps; n > 0 {
		d.sub = plural(n, "update")
	}
	if len(all) > 0 {
		d.actions = []rowAction{{key: "a", label: "update all add-ons", do: func() tea.Cmd {
			spec := jobSpec{title: "Update all add-ons", snap: "updates", ask: "One after the other: " + strings.Join(all, ", ") + ". If one does not work, it stops there."}
			for i, n := range all {
				if args := []string{"addon", "upgrade", n}; i == 0 {
					spec.args = args
				} else {
					spec.more = append(spec.more, args)
				}
			}
			return openJob(spec)
		}}}
	}
	return d, nil
})

func appUpdateRow(u appUpdate) browserRow {
	state := ui.Dot(ui.OK) + " " + ui.C(ui.Text, "up to date")
	row := browserRow{}
	switch {
	case u.New:
		state = ui.Dot(ui.Warn) + " " + ui.C(ui.Amber, "update")
		row.actions = []rowAction{updateApp(u.App, u.Label)}
	case u.Error != "":
		state = ui.Dot(ui.Warn) + " " + ui.C(ui.Amber, "no answer")
		row.detail = ui.C(ui.Dim, u.Error)
	}
	row.cells = []string{ui.AppTile(u.App) + " " + ui.C(ui.White, u.Label), state, u.From, u.To}
	return row
}

func updateApp(name, label string) rowAction {
	return rowAction{label: "Update it", note: "saved first, goes back if it fails", do: func() tea.Cmd {
		return openJob(jobSpec{title: "Update " + label, args: []string{"app", "update", name},
			ask: label + " is saved, gets the new version and is then watched. If it does not work, the version and the data from before come back. It is not reachable for some minutes. This needs the backup of the apps (Backups)."})
	}}
}

func openKuma(cfg runtimeConfig, path string) (screen, tea.Cmd) {
	return job(jobSpec{title: "Monitors in Uptime Kuma", args: []string{"uptime-kuma-sync"}, ask: "Every add-on with an address gets a monitor in Uptime Kuma if it has none yet. Uptime Kuma must be installed."})(cfg, path)
}

// ── known security holes ──────────────────────────────────────────────────────

type imageScan struct {
	Results []struct {
		Vulnerabilities []struct {
			ID        string `json:"VulnerabilityID"`
			Pkg       string `json:"PkgName"`
			Installed string `json:"InstalledVersion"`
			Fixed     string `json:"FixedVersion"`
			Severity  string `json:"Severity"`
			Title     string `json:"Title"`
		} `json:"Vulnerabilities"`
	} `json:"Results"`
}

var openScan = browse("Known security holes", "Checking every image with Trivy. The first time takes some minutes …", func(cfg runtimeConfig, _ string) (browserData, error) {
	if _, err := exec.LookPath("trivy"); err != nil {
		return browserData{empty: "This needs the program Trivy on this computer: https://trivy.dev/latest/getting-started/installation/"}, nil
	}
	client, err := newKubernetesClient(cfg)
	if err != nil {
		return browserData{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	pods, err := client.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return browserData{}, err
	}
	users := map[string]map[string]bool{}
	for _, p := range pods.Items {
		for _, c := range p.Spec.Containers {
			if users[c.Image] == nil {
				users[c.Image] = map[string]bool{}
			}
			users[c.Image][p.Namespace] = true
		}
	}
	d := browserData{sub: plural(len(users), "image"), columns: []ui.Column{{Title: "Image"}, {Title: "Critical", Right: true}, {Title: "High", Right: true}, {Title: "Fixed already", Right: true}, {Title: "Used by", Drop: 1}},
		notice: "“Fixed already” counts the ones an update can close."}
	type result struct {
		row            browserRow
		critical, high int
	}
	var mu sync.Mutex
	var found []result
	var wg sync.WaitGroup
	slots := make(chan struct{}, 2) // Trivy needs much memory
	for img, by := range users {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			r := scanImage(ctx, img)
			r.row.cells = append(r.row.cells, strings.Join(slices.Sorted(mapKeys(by)), ", "))
			mu.Lock()
			found = append(found, r)
			mu.Unlock()
		})
	}
	wg.Wait()
	slices.SortFunc(found, func(a, b result) int {
		if a.critical != b.critical {
			return b.critical - a.critical
		}
		if a.high != b.high {
			return b.high - a.high
		}
		return strings.Compare(a.row.cells[0], b.row.cells[0])
	})
	for _, r := range found {
		d.rows = append(d.rows, r.row)
	}
	return d, nil
})

func scanImage(ctx context.Context, img string) (r struct {
	row            browserRow
	critical, high int
}) {
	out, err := exec.CommandContext(ctx, "trivy", "image", "--quiet", "--severity", "CRITICAL,HIGH", "--format", "json", img).Output() //nolint:gosec // image names from the cluster, no shell
	var s imageScan
	if err != nil || json.Unmarshal(out, &s) != nil {
		r.row.cells = []string{ui.Raw(ui.White, img), ui.C(ui.Amber, "?"), ui.C(ui.Amber, "?"), ""}
		r.row.detail = ui.C(ui.Amber, "Could not be checked")
		return r
	}
	fixed := 0
	var lines []string
	for _, res := range s.Results {
		for _, v := range res.Vulnerabilities {
			c := ui.Amber
			if v.Severity == "CRITICAL" {
				c = ui.Red
				r.critical++
			} else {
				r.high++
			}
			if v.Fixed != "" {
				fixed++
			}
			lines = append(lines, ui.C(c, ui.Pad(v.ID, 18))+ui.C(ui.Text, ui.Pad(v.Pkg, 22))+ui.C(ui.Dim, firstNonEmpty(v.Fixed, "no fix yet")+"  "+v.Title))
		}
	}
	num := func(n int, c ui.State) string {
		if n == 0 {
			return ui.C(ui.Dim, "0")
		}
		return ui.B(c.Color(), fmt.Sprint(n))
	}
	r.row.cells = []string{ui.Raw(ui.White, img), num(r.critical, ui.Bad), num(r.high, ui.Warn), fmt.Sprint(fixed)}
	if len(lines) > 0 {
		r.row.actions = []rowAction{{label: "show them", do: func() tea.Cmd {
			return open("holes", report(img, "", func(runtimeConfig, string) (reportData, error) {
				return reportData{draw: func(int) []string { return lines }}, nil
			}))
		}}}
	}
	return r
}
