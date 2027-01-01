package main

import "strings"

// text.go – helpers for text from other programs.

// skipOSCSequence advances i past an OSC escape sequence starting at s[i] (\x1b]).
// Returns the new index after the sequence terminator (BEL or ST).
func skipOSCSequence(s string, i int) int {
	for i < len(s) && s[i] != '\a' && !(i+1 < len(s) && s[i] == '\x1b' && s[i+1] == '\\') {
		i++
	}
	if i < len(s) {
		i++
	}
	return i
}

// stripANSI removes ANSI escape sequences from a string.
func stripANSI(s string) string {
	var b strings.Builder
	inSeq := false
	for i := 0; i < len(s); {
		if s[i] == '\x1b' && i+1 < len(s) && s[i+1] == '[' {
			inSeq = true
			i += 2
			continue
		}
		if inSeq {
			if (s[i] >= 'A' && s[i] <= 'Z') || (s[i] >= 'a' && s[i] <= 'z') {
				inSeq = false
			}
			i++
			continue
		}
		// also strip OSC sequences starting with \x1b]
		if s[i] == '\x1b' && i+1 < len(s) && s[i+1] == ']' {
			i = skipOSCSequence(s, i)
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}
