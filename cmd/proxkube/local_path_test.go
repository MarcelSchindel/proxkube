package main

import (
	"strings"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/manifest"

	storagev1 "k8s.io/api/storage/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func sc(name string, def bool) storagev1.StorageClass {
	c := storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: name}}
	if def {
		c.Annotations = map[string]string{defaultClassAnnotation: "true"}
	}
	return c
}

func TestStorageMissingFor(t *testing.T) {
	cases := []struct {
		name     string
		addon    string
		explicit string
		classes  []storagev1.StorageClass
		missing  bool
	}{
		{"no pvc addon", "headlamp", "", nil, false},
		{"no classes", "uptime-kuma", "", nil, true},
		{"non-default class only", "uptime-kuma", "", []storagev1.StorageClass{sc("local-path", false)}, true},
		{"default class", "uptime-kuma", "", []storagev1.StorageClass{sc("local-path", true)}, false},
		{"explicit class", "gitea", "longhorn", nil, false},
	}
	for _, c := range cases {
		got := storageMissingFor(c.addon, c.explicit, c.classes)
		if (got != "") != c.missing {
			t.Errorf("%s: storageMissingFor = %q, want missing=%v", c.name, got, c.missing)
		}
		if c.missing && !strings.Contains(got, "local-path") {
			t.Errorf("%s: reason should point to local-path: %q", c.name, got)
		}
	}
}

func TestLocalPathShouldBeDefault(t *testing.T) {
	var cfg runtimeConfig
	if !localPathShouldBeDefault(cfg, nil) {
		t.Error("no classes: want default")
	}
	if !localPathShouldBeDefault(cfg, []storagev1.StorageClass{sc("local-path", true)}) {
		t.Error("only local-path itself default: want default")
	}
	if localPathShouldBeDefault(cfg, []storagev1.StorageClass{sc("longhorn", true)}) {
		t.Error("another default exists: want non-default")
	}
	cfg.RawEnv = map[string]string{"LOCAL_PATH_DEFAULT_CLASS": "false"}
	if localPathShouldBeDefault(cfg, nil) {
		t.Error("LOCAL_PATH_DEFAULT_CLASS=false: want non-default")
	}
}

// The embedded manifest must render and carry the default annotation only on request.
func TestLocalPathManifestRenders(t *testing.T) {
	for _, ann := range []string{"", "  annotations:\n    " + defaultClassAnnotation + ": \"true\"\n"} {
		out, err := manifest.Render(manifest.LocalPathStorage, manifest.LocalPathVars{DefaultClassAnnotation: ann})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "kind: StorageClass") || !strings.Contains(out, "local-path-provisioner:v0.0.39") {
			t.Fatalf("unexpected manifest:\n%s", out)
		}
		if got := strings.Contains(out, defaultClassAnnotation); got != (ann != "") {
			t.Errorf("default annotation present = %v, want %v", got, ann != "")
		}
	}
}
