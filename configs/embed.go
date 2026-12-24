// Package configs embeds the commented example configuration, so a freshly
// installed binary can create a config (proxkube init / TUI Config Editor).
package configs

import _ "embed"

// Example is configs/proxkube.env.example.
//
//go:embed proxkube.env.example
var Example []byte
