package main

import (
	"errors"
	"slices"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/apps"
)

func TestNextcloudSkipsNoMajorVersion(t *testing.T) {
	nc, _ := apps.Find("nextcloud")
	c := nc.Components[0]
	newest := c.Majors[len(c.Majors)-1]
	if tagOf(c.Image) != newest {
		t.Errorf("the catalog has %s, the newest step is %s", c.Image, newest)
	}
	var tags []string
	for _, s := range stepsOf(nc, "33") {
		tags = append(tags, tagOf(s["nextcloud"]))
	}
	if !slices.Equal(tags[:2], []string{"34-apache", "35-apache"}) {
		t.Error(tags)
	}
	for major, want := range map[string]string{"33": "33-apache", "": newest, "12": newest} {
		if got := tagOf(apps.Pinned(c, major)); got != want {
			t.Errorf("installed again with %q: %s", major, got)
		}
	}
	if s := stepsOf(nc, "35"); len(s) != 1 || tagOf(s[0]["nextcloud"]) != newest {
		t.Error("newest already:", s)
	}
}

func TestCompareApp(t *testing.T) {
	old := imageDigest
	t.Cleanup(func() { imageDigest = old })
	a := apps.App{Name: "a", Web: "web", Components: []apps.Component{{Name: "web", Image: "x/web:2"}, {Name: "db", Image: "x/db:9"}}}
	imageDigest = func(string) (string, error) { return "sha256:b", nil }
	same := map[string]string{"web": "sha256:b", "db": "sha256:b"}
	for name, c := range map[string]struct {
		live  liveApp
		isNew bool
		to    string
	}{
		"newer tag":       {liveApp{images: map[string]string{"web": "x/web:1", "db": "x/db:9"}, digests: same}, true, "2"},
		"newer build":     {liveApp{images: map[string]string{"web": "x/web:2", "db": "x/db:9"}, digests: map[string]string{"web": "sha256:b", "db": "sha256:a"}}, true, "9 (newer build)"},
		"same":            {liveApp{images: map[string]string{"web": "x/web:2", "db": "x/db:9"}, digests: same}, false, ""},
		"went back once":  {liveApp{images: map[string]string{"web": "x/web:2@sha256:a", "db": "x/db:9"}, digests: map[string]string{"web": "sha256:a", "db": "sha256:b"}}, true, "2 (newer build)"},
		"not running now": {liveApp{images: map[string]string{"web": "x/web:2", "db": "x/db:9"}, digests: map[string]string{}}, false, ""},
	} {
		if u := compareApp(a, c.live); u.New != c.isNew || u.To != c.to {
			t.Errorf("%s: %+v", name, u)
		}
	}
	imageDigest = func(string) (string, error) { return "", errors.New("offline") }
	if u := compareApp(a, liveApp{images: map[string]string{"web": "x/web:2"}}); u.New || u.Error == "" {
		t.Errorf("no answer of the registry: %+v", u)
	}
}
