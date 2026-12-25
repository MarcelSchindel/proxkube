package core

import "strings"

// UnixLines gives a script the line ends that Linux needs. Built on Windows,
// embedded files can have CRLF, and bash does not even start those.
func UnixLines(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }
