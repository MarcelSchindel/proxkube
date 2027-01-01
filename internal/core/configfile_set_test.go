package core

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSetConfigValues(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.env")
	if err := os.WriteFile(p, []byte("# head\nA=1  # note\n# B=\"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"A": "two words", "B": "x#y$z", "C": ""}
	if err := SetConfigValues(p, want); err != nil {
		t.Fatal(err)
	}
	got, err := ParseEnvFile(p)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	before, _ := os.ReadFile(p)
	for _, bad := range []string{"a #b", "a\nB=1", `"a"`, "a "} {
		if SetConfigValues(p, map[string]string{"A": bad}) == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if after, _ := os.ReadFile(p); string(after) != string(before) {
		t.Error("the file was changed")
	}
}
