// Package assets gives the terminal the translations of the Windows app, for
// the texts both get from the same checks.
package assets

import _ "embed" // the file next to this one

// English maps the German texts of the Windows app to English.
//
//go:embed en.json
var English []byte
