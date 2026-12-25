package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSelfUpdateDownload(t *testing.T) {
	const content = "new binary"
	sum := sha256.Sum256([]byte(content))
	sha := strings.Repeat("ab", 20)
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	mux.HandleFunc("/bin", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, content) })
	mux.HandleFunc("/release", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"body":"Build\nVersion: %s\n","assets":[{"name":"other"},{"name":%q,"size":10,"digest":"sha256:%s","browser_download_url":"%s/bin"}]}`,
			sha, updateAsset, hex.EncodeToString(sum[:]), srv.URL)
	})

	rel, err := fetchEngineRelease(context.Background(), srv.URL+"/release")
	if err != nil {
		t.Fatal(err)
	}
	if rel.Commit != sha {
		t.Errorf("commit = %q", rel.Commit)
	}

	dir := t.TempDir()
	src, exe := filepath.Join(dir, "dl"), filepath.Join(dir, "proxkube")
	if err := downloadVerified(context.Background(), rel.URL, strings.Repeat("0", 64), src); err == nil {
		t.Error("wrong checksum must be rejected")
	}
	if err := downloadVerified(context.Background(), rel.URL, rel.SHA256, src); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := replaceFile(src, exe); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(exe); string(got) != content {
		t.Errorf("installed %q", got)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".proxkube-update-*")); len(left) > 0 {
		t.Errorf("staging files left: %v", left)
	}
}
