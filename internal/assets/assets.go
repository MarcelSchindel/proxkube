package assets

import "embed"

// ManifestFS contains all Kubernetes manifest YAML files embedded into the binary.
// Access with ManifestFS.ReadFile("manifests/<addon>/<file>.yaml").
//
//go:embed manifests
var ManifestFS embed.FS
