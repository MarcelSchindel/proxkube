package core

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConfigHistory(t *testing.T) {
	p := filepath.Join(t.TempDir(), "k.env")
	if err := WriteConfigFile(p, []byte("A=1\nAPI_TOKEN=x\n")); err != nil {
		t.Fatal(err)
	}
	if v, _ := ConfigVersions(p); len(v) != 0 {
		t.Error("a new file has versions:", v)
	}
	for _, text := range []string{"A=2\nAPI_TOKEN=x\n", "A=3\nAPI_TOKEN=y\n"} { // within one second
		if err := WriteConfigFile(p, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	v, err := ConfigVersions(p)
	if err != nil || len(v) != 2 {
		t.Fatal(v, err)
	}
	d, err := DiffConfigs(v[1].File, p)
	if err != nil || len(d) != 2 || d[0] != (ConfigChange{"A", "1", "3"}) || d[1].Old != "••••" {
		t.Errorf("%+v %v", d, err)
	}
	if err := RestoreConfig(p, v[1]); err != nil {
		t.Fatal(err)
	}
	if got, _ := ParseEnvFile(p); got["A"] != "1" {
		t.Error(got)
	}
	if v, _ := ConfigVersions(p); len(v) != 3 { // the state before is not lost
		t.Error("versions:", v)
	}
	if st, _ := os.Stat(v[0].File); st.Mode().Perm() != 0o600 {
		t.Error("others can read a version")
	}
}
