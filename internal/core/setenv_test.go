package core

import "testing"

func TestSetEnvValues(t *testing.T) {
	in := "A=\"1\"   # first\n# B=\"x\"\n# text about C=\nD=old\n"
	got := SetEnvValues(in, map[string]string{"A": "2", "B": "y", "D": "a#b", "E": "new"})
	want := "A=\"2\"  # first\nB=\"y\"\n# text about C=\nD=\"a#b\"\n\nE=\"new\""
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}
