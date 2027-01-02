package main

// docs_site_test.go – makes the documentation on proxkube.dev/docs out of
// docs/site, and the lists in it out of the code, so that they never go stale.
// The pages are committed, because the website is published without a build:
//
//	go test ./cmd/proxkube -run TestDocsSite -update

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"html"
	"html/template"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	gmhtml "github.com/yuin/goldmark/renderer/html"

	"github.com/MarcelSchindel/proxkube/internal/apps"
	"github.com/MarcelSchindel/proxkube/internal/ui"
)

var updateDocs = flag.Bool("update", false, "write the pages of the documentation")

// docsNav is the order of the pages. The first of a group has its name.
var docsNav = []struct {
	en, de string
	pages  []string
}{
	{"Start", "Start", []string{"index", "install", "first-steps"}},
	{"Use", "Benutzen", []string{"apps", "domain", "backup", "gitops", "upkeep"}},
	{"Grow", "Ausbauen", []string{"high-availability", "production", "security", "hetzner", "claude", "status-api"}},
	{"Look up", "Nachschlagen", []string{"troubleshooting", "addons", "commands", "settings"}},
}

type docsPage struct {
	Name, Title, Desc string
	Body              template.HTML
	Heads             []docsHead
	words             string
}

type docsHead struct{ ID, Text string }

type docsGroup struct {
	Title string
	Pages []*docsPage
}

func docsURL(lang, name string) string {
	u := "/docs/"
	if lang == "de" {
		u += "de/"
	}
	if name != "index" {
		u += name
	}
	return u
}

var (
	docsH2   = regexp.MustCompile(`<h2 id="([^"]+)">(.*?)</h2>`)
	docsTags = regexp.MustCompile(`<[^>]+>`)
	docsLink = regexp.MustCompile(`href="([a-z-]+)(#[^"]*)?"`)
	docsNote = regexp.MustCompile(`<blockquote>\s*<p>\[!(NOTE|WARNING)\]\s*`)
)

// docsIDs makes the name of a heading as GitHub does, with umlauts.
type docsIDs map[string]int

func (ids docsIDs) Generate(value []byte, _ ast.NodeKind) []byte {
	id := strings.Map(func(r rune) rune {
		switch {
		case r == ' ' || r == '-':
			return '-'
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			return unicode.ToLower(r)
		}
		return -1
	}, strings.TrimSpace(string(value)))
	ids[id]++
	if n := ids[id]; n > 1 {
		id += fmt.Sprint("-", n-1)
	}
	return []byte(id)
}

func (ids docsIDs) Put(value []byte) { ids[string(value)]++ }

func renderDocs(t *testing.T, lang string) []docsGroup {
	t.Helper()
	ui.SetLanguage(lang)
	t.Cleanup(func() { ui.SetLanguage("en") })
	md := goldmark.New(goldmark.WithExtensions(extension.Table), goldmark.WithParserOptions(parser.WithAutoHeadingID()), goldmark.WithRendererOptions(gmhtml.WithUnsafe()))
	var out []docsGroup
	for _, g := range docsNav {
		group := docsGroup{Title: map[string]string{"en": g.en, "de": g.de}[lang]}
		for _, name := range g.pages {
			raw, err := os.ReadFile(filepath.Join("../../docs/site", lang, name+".md"))
			if err != nil {
				t.Fatal(err)
			}
			title, rest, _ := strings.Cut(strings.TrimPrefix(string(raw), "# "), "\n")
			desc, rest, _ := strings.Cut(strings.TrimSpace(rest), "\n")
			for key, list := range map[string]func(string) string{"addons": docsAddons, "catalog": docsCatalog, "commands": docsCommands, "settings": docsSettings} {
				if mark := "{{" + key + "}}"; strings.Contains(rest, mark) {
					rest = strings.ReplaceAll(rest, mark, list(lang))
				}
			}
			var b bytes.Buffer
			if err := md.Convert([]byte(rest), &b, parser.WithContext(parser.NewContext(parser.WithIDs(docsIDs{})))); err != nil {
				t.Fatal(err)
			}
			p := &docsPage{Name: name, Title: title, Desc: desc}
			body := docsNote.ReplaceAllStringFunc(b.String(), func(s string) string {
				return `<blockquote class="` + strings.ToLower(docsNote.FindStringSubmatch(s)[1]) + `"><p>`
			})
			body = docsLink.ReplaceAllStringFunc(body, func(s string) string {
				m := docsLink.FindStringSubmatch(s)
				return `href="` + docsURL(lang, m[1]) + m[2] + `"`
			})
			body = strings.ReplaceAll(strings.ReplaceAll(body, "<table>", `<div class="scroll"><table>`), "</table>", "</table></div>")
			for _, m := range docsH2.FindAllStringSubmatch(body, -1) {
				p.Heads = append(p.Heads, docsHead{m[1], html.UnescapeString(docsTags.ReplaceAllString(m[2], ""))})
			}
			p.Body = template.HTML(body) //nolint:gosec // our own text
			p.words = strings.Join(strings.Fields(html.UnescapeString(docsTags.ReplaceAllString(body, " "))), " ")
			group.Pages = append(group.Pages, p)
		}
		out = append(out, group)
	}
	return out
}

// ── lists out of the code ─────────────────────────────────────────────────────

func cell(s string) string { return strings.ReplaceAll(s, "|", "\\|") }

func docsAddons(lang string) string {
	about := map[string]string{}
	for _, g := range configGroups {
		for _, f := range g.Fields {
			about[f.Key] = f.Desc
		}
	}
	var b strings.Builder
	var groups []string
	for _, d := range addonRegistry {
		if c := d.HealthCategory; !slices.Contains(groups, c) {
			groups = append(groups, c)
		}
	}
	extra := map[string][2]string{
		"homepage": {"Start page with all your apps", "Startseite mit allen deinen Apps"}, "hubble-ui": {"Shows who talks to whom, needs Cilium", "Zeigt, wer mit wem spricht, braucht Cilium"},
		"loki": {"Keeps the logs, comes with monitoring", "Bewahrt die Logs auf, kommt mit Monitoring"}, "alertmanager": {"Sends the warnings, comes with monitoring", "Verschickt die Warnungen, kommt mit Monitoring"},
	}
	i, head := 0, "| Add-on | What it does |\n|---|---|\n"
	if lang == "de" {
		i, head = 1, "| Add-on | Was es macht |\n|---|---|\n"
	}
	for _, g := range groups {
		b.WriteString("\n## " + ui.T(g) + "\n\n" + head)
		for _, d := range addonRegistry {
			if d.HealthCategory != g {
				continue
			}
			text := ui.T(about[d.EnvKey])
			if e, ok := extra[d.Name]; ok {
				text = e[i]
			}
			b.WriteString("| `" + d.Name + "` | " + cell(text) + " |\n")
		}
	}
	return b.String()
}

func docsCatalog(lang string) string {
	head := "| App | What it is | Memory |\n|---|---|---|\n"
	if lang == "de" {
		head = "| App | Was es ist | Speicher |\n|---|---|---|\n"
	}
	var b strings.Builder
	b.WriteString(head)
	for _, a := range apps.Catalog() {
		fmt.Fprintf(&b, "| **%s** (`%s`) | %s | %d MB |\n", a.Label, a.Name, cell(ui.T(a.Description)), a.MemMiB)
	}
	return b.String()
}

var docsCommand = regexp.MustCompile(`^  ([a-z][a-z-]+) {2,}(.+)$`)

func docsCommands(lang string) string {
	var b strings.Builder
	head := "| Command | What it does |\n|---|---|\n"
	if lang == "de" {
		head = "| Befehl | Was er macht |\n|---|---|\n"
	}
	open := ""
	for _, line := range strings.Split(helpText, "\n") {
		if s, ok := strings.CutSuffix(line, ":"); ok && !strings.HasPrefix(s, " ") {
			open = s
			continue
		}
		m := docsCommand.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if open != "" {
			b.WriteString("\n## " + ui.T(open) + "\n\n" + head)
			open = ""
		}
		what, options, _ := strings.Cut(m[2], "  ")
		if options = strings.TrimSpace(options); options != "" {
			if inner := strings.TrimPrefix(strings.TrimSuffix(options, ")"), "("); !strings.ContainsAny(inner, "()") {
				options = inner
			}
			what += "<br>`" + options + "`"
		}
		b.WriteString("| `" + m[1] + "` | " + cell(what) + " |\n")
	}
	b.WriteString("\n## " + map[string]string{"en": "In detail", "de": "Im Einzelnen"}[lang] + "\n")
	for _, u := range []struct{ name, text string }{{"app", appUsage}, {"app-backup", appBackupUsage}, {"gitops", gitopsUsage}, {"ha", haUsage}, {"production", productionUsage}, {"hetzner", hetznerUsage}} {
		b.WriteString("\n### " + u.name + "\n\n```\n" + strings.TrimSpace(strings.TrimPrefix(u.text, "usage:")) + "\n```\n")
	}
	return b.String()
}

func docsSettings(lang string) string {
	head := "| Setting | Meaning |\n|---|---|\n"
	if lang == "de" {
		head = "| Einstellung | Bedeutung |\n|---|---|\n"
	}
	var b strings.Builder
	for _, g := range configGroups {
		b.WriteString("\n## " + ui.T(groupTitle(g.Title)) + "\n\n" + head)
		for _, f := range g.Fields {
			text := "**" + ui.T(f.Label) + "**"
			if f.Desc != "" {
				text += "<br>" + ui.T(f.Desc)
			}
			if len(f.Options) > 0 {
				text += "<br>`" + strings.Join(f.Options, "` `") + "`"
			}
			b.WriteString("| `" + f.Key + "` | " + cell(text) + " |\n")
		}
	}
	return b.String()
}

// ── the pages ─────────────────────────────────────────────────────────────────

var docsTemplate = template.Must(template.New("").Parse(`<!doctype html>
<html lang="{{.Lang}}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Page.Title}} – proxkube</title>
<meta name="description" content="{{.Page.Desc}}">
<meta name="theme-color" content="#4a3fd0">
<link rel="canonical" href="https://proxkube.dev{{.URL}}">
<link rel="alternate" hreflang="en" href="https://proxkube.dev{{.EN}}">
<link rel="alternate" hreflang="de" href="https://proxkube.dev{{.DE}}">
<meta property="og:title" content="{{.Page.Title}} – proxkube">
<meta property="og:description" content="{{.Page.Desc}}">
<meta property="og:image" content="https://proxkube.dev/img/og.png">
<link rel="icon" type="image/svg+xml" href="/favicon.svg">
<link rel="preload" href="/fonts/archivo.woff2" as="font" type="font/woff2" crossorigin>
<link rel="stylesheet" href="/docs/docs.css?v={{.CSS}}">
<script src="/docs/docs.js?v={{.JS}}" defer></script>
</head>
<body>
<a class="skip" href="#text">{{.T.skip}}</a>
<header><a class="logo" href="/"><svg width="28" height="30" viewBox="0 0 30 32" aria-hidden="true"><path d="M15 2 27.5 9v14L15 30 2.5 23V9zM2.5 9 15 16l12.5-7M15 16v14"/></svg>proxkube</a>
<form role="search"><input type="search" id="q" placeholder="{{.T.search}}" aria-label="{{.T.search}}" autocomplete="off" data-none="{{.T.none}}" data-index="{{.Index}}"><div id="hits" hidden></div></form>
<a href="{{.Other}}" hreflang="{{.T.otherLang}}" lang="{{.T.otherLang}}">{{.T.other}}</a><a href="https://github.com/MarcelSchindel/proxkube">GitHub</a></header>
<div class="cols">
<details class="nav" open><summary>{{.T.contents}}</summary><nav aria-label="{{.T.contents}}">{{range .Groups}}<h2>{{.Title}}</h2><ul>{{range .Pages}}<li>{{if eq .Name $.Page.Name}}<a href="{{index $.Links .Name}}" aria-current="page">{{.Title}}</a>{{else}}<a href="{{index $.Links .Name}}">{{.Title}}</a>{{end}}</li>{{end}}</ul>{{end}}</nav></details>
<main id="text"><h1>{{.Page.Title}}</h1><p class="lead">{{.Page.Desc}}</p>
{{if gt (len .Page.Heads) 2}}<details class="toc"><summary>{{.T.onPage}}</summary><ul>{{range .Page.Heads}}<li><a href="#{{.ID}}">{{.Text}}</a></li>{{end}}</ul></details>
{{end}}{{.Page.Body}}
<div class="next">{{with .Prev}}<a href="{{index $.Links .Name}}" rel="prev"><span>{{$.T.prev}}</span>{{.Title}}</a>{{end}}{{with .Next}}<a href="{{index $.Links .Name}}" rel="next"><span>{{$.T.next}}</span>{{.Title}}</a>{{end}}</div>
<footer><a href="https://github.com/MarcelSchindel/proxkube/edit/main/docs/site/{{.Lang}}/{{.Page.Name}}.md">{{.T.edit}}</a><a href="/impressum">{{.T.about}}</a></footer></main>
</div>
</body>
</html>
`))

var docsWords = map[string]map[string]string{
	"en": {"skip": "To the text", "search": "Search the docs", "none": "Nothing found", "contents": "Contents", "onPage": "On this page", "prev": "Back", "next": "Next", "edit": "Improve this page", "about": "About", "other": "Deutsch", "otherLang": "de"},
	"de": {"skip": "Zum Text", "search": "Doku durchsuchen", "none": "Nichts gefunden", "contents": "Inhalt", "onPage": "Auf dieser Seite", "prev": "Zurück", "next": "Weiter", "edit": "Diese Seite verbessern", "about": "Impressum", "other": "English", "otherLang": "en"},
}

// A browser keeps styles and scripts for hours. With their content in the
// address it never mixes an old one with a new page.
var docsAsset = regexp.MustCompile(`(href|src)="([a-z]+\.(?:css|js))(?:\?v=[0-9a-f]*)?"`)

func fileVersion(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))[:8]
}

func TestDocsSite(t *testing.T) {
	const root = "../../landing/docs"
	want := map[string][]byte{}
	sitemap := []string{"https://proxkube.dev/"}
	for _, lang := range []string{"en", "de"} {
		groups := renderDocs(t, lang)
		var all []*docsPage
		links := map[string]string{}
		for _, g := range groups {
			for _, p := range g.Pages {
				all = append(all, p)
				links[p.Name] = docsURL(lang, p.Name)
			}
		}
		dir := map[string]string{"en": "", "de": "de/"}[lang]
		index := make([]map[string]any, len(all))
		for i, p := range all {
			data := map[string]any{"Lang": lang, "T": docsWords[lang], "Page": p, "Groups": groups, "Links": links, "URL": docsURL(lang, p.Name), "EN": docsURL("en", p.Name),
				"DE": docsURL("de", p.Name), "Other": docsURL(docsWords[lang]["otherLang"], p.Name), "Index": "/docs/" + dir + "search.json", "CSS": fileVersion(t, root+"/docs.css"), "JS": fileVersion(t, root+"/docs.js")}
			if i > 0 {
				data["Prev"] = all[i-1]
			}
			if i+1 < len(all) {
				data["Next"] = all[i+1]
			}
			var b bytes.Buffer
			if err := docsTemplate.Execute(&b, data); err != nil {
				t.Fatal(err)
			}
			want[dir+p.Name+".html"] = b.Bytes()
			index[i] = map[string]any{"u": links[p.Name], "t": p.Title, "h": p.Heads, "w": p.words}
			sitemap = append(sitemap, "https://proxkube.dev"+links[p.Name])
			checkDocsLinks(t, lang, p, all)
		}
		b, err := json.Marshal(index)
		if err != nil {
			t.Fatal(err)
		}
		want[dir+"search.json"] = b
	}
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<urlset xmlns=\"http://www.sitemaps.org/schemas/sitemap/0.9\">\n")
	for _, u := range append(sitemap, "https://proxkube.dev/impressum") {
		b.WriteString("  <url><loc>" + u + "</loc></url>\n")
	}
	want["../sitemap.xml"] = []byte(b.String() + "</urlset>\n")
	for _, name := range []string{"../index.html", "../impressum.html"} {
		text, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		want[name] = docsAsset.ReplaceAllFunc(text, func(b []byte) []byte {
			m := docsAsset.FindSubmatch(b)
			return fmt.Appendf(nil, `%s="%s?v=%s"`, m[1], m[2], fileVersion(t, filepath.Join(root, "..", string(m[2]))))
		})
	}
	for name, text := range want {
		path := filepath.Join(root, name)
		if *updateDocs {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, text, 0o644); err != nil { //nolint:gosec // a public page
				t.Fatal(err)
			}
			continue
		}
		have, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(have, text) {
			t.Errorf("%s is not up to date: go test ./cmd/proxkube -run TestDocsSite -update", name)
		}
	}
}

var docsInternal = regexp.MustCompile(`href="(/docs/[^"#]*)?(#[^"]+)?"`)

// checkDocsLinks finds links to pages and headings that do not exist.
func checkDocsLinks(t *testing.T, lang string, p *docsPage, all []*docsPage) {
	t.Helper()
	for _, m := range docsInternal.FindAllStringSubmatch(string(p.Body), -1) {
		to := p
		if m[1] != "" {
			i := slices.IndexFunc(all, func(x *docsPage) bool { return docsURL(lang, x.Name) == m[1] })
			if i < 0 {
				t.Errorf("%s/%s: no page %s", lang, p.Name, m[1])
				continue
			}
			to = all[i]
		}
		if id, err := url.PathUnescape(m[2]); err == nil {
			m[2] = id
		}
		if m[2] != "" && !strings.Contains(string(to.Body), `id="`+m[2][1:]+`"`) {
			t.Errorf("%s/%s: no heading %s%s", lang, p.Name, m[1], m[2])
		}
	}
}
