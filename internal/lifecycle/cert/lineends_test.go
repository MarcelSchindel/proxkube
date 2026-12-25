package cert

import (
	"strings"
	"testing"
)

// Runs in the Windows build too, where the files are checked out.
func TestLineEnds(t *testing.T) {
	for _, s := range []string{ReadyScript, restartScript} {
		if s == "" || strings.Contains(s, "\r") {
			t.Errorf("not a script for Linux: %.40q", s)
		}
	}
}
