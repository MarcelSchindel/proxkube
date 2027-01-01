package postinstall

import "testing"

func TestWithoutAuthentikLog(t *testing.T) {
	out := "### authentik shell (2026.11.1)\n\n  created: Longhorn Storage -> https://longhorn.example.com\n{\"event\": \"Loaded config\"}\nTraceback (most recent call last):\n  File \"<string>\", line 6\nImportError: x\r\n"
	want := "  created: Longhorn Storage -> https://longhorn.example.com\nTraceback (most recent call last):\n  File \"<string>\", line 6\nImportError: x"
	if got := withoutAuthentikLog(out); got != want {
		t.Errorf("got %q", got)
	}
}
