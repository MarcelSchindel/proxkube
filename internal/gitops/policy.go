// Package gitops keeps what runs in the cluster in a Git repository. Gitea holds
// the files, Argo CD or Flux compares them with the cluster.
//
// Three rules shape it:
//   - No password ever gets into Git. An add-on whose chart wants one in its
//     values stays outside.
//   - Only apps follow Git by themselves. What the cluster stands on is compared,
//     and neither tool can change it, not even by hand.
//   - Nothing is ever deleted: no volume, no namespace, nothing that is missing
//     in Git.
package gitops

import "slices"

// Group is how an add-on is treated.
type Group string

const (
	Apps    Group = "apps"    // follows Git by itself
	Base    Group = "base"    // is compared only
	Outside Group = "outside" // is not in Git
)

// followers are the add-ons that follow Git from the start.
var followers = []string{"homepage", "uptime-kuma", "vaultwarden", "headlamp", "monitoring", "renovate"}

// foundation can never follow Git: a mistake there takes the cluster down, or the
// tools to repair it.
var foundation = []string{"longhorn", "local-path", "traefik", "cert-manager", "metallb", "external-dns", "gitea", "argocd", "authentik", "kyverno", "vault", "external-secrets", "tailscale", "loki"}

// notInGit are add-ons without something to compare, with the reason.
var notInGit = map[string]string{
	"alertmanager": "comes with monitoring",
	"flux":         "is a tool for Git itself",
	"mobile":       "is set up by proxkube with its own accounts",
	"velero":       "needs the access to the backup storage",
}

// MayFollow reports whether an add-on may be told to follow Git.
func MayFollow(addon string) bool {
	return !slices.Contains(foundation, addon) && notInGit[addon] == ""
}

func startGroup(addon string) Group {
	if slices.Contains(followers, addon) {
		return Apps
	}
	return Base
}
