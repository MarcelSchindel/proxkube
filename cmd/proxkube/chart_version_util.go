package main

// chart_version_util.go — helpers to pick the latest Helm chart version from
// an unordered list and compare versions using semver rules.  Handles:
//   - leading "v" normalization (xsemver.Compare requires it)
//   - pre-release filtering (skip unless installed itself is pre-release)
//   - invalid entries silently ignored

import (
	"strings"

	xsemver "golang.org/x/mod/semver"
)

// canonicalSemver returns a xsemver.Compare-ready string for v, or ""
// when v is not a valid xsemver.  Adds a leading "v" if missing.
func canonicalSemver(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if !strings.HasPrefix(v, "v") {
		v = "v" + v
	}
	if !xsemver.IsValid(v) {
		return ""
	}
	return v
}

// isPrereleaseVersion reports whether v is a valid semver with a pre-release
// segment (e.g. "-alpha", "-rc.1").
func isPrereleaseVersion(v string) bool {
	cv := canonicalSemver(v)
	if cv == "" {
		return false
	}
	return xsemver.Prerelease(cv) != ""
}

// pickLatestChartVersion returns the newest version from entries according to
// semver ordering.  Pre-releases are skipped unless the installed version is
// itself a pre-release (so users on an -rc channel still see newer -rc).
// Returns "" when no valid version is found.
func pickLatestChartVersion(versions []string, installed string) string {
	allowPrerelease := isPrereleaseVersion(installed)

	var bestRaw, bestCanon string
	for _, v := range versions {
		cv := canonicalSemver(v)
		if cv == "" {
			continue
		}
		if !allowPrerelease && xsemver.Prerelease(cv) != "" {
			continue
		}
		if bestCanon == "" || xsemver.Compare(cv, bestCanon) > 0 {
			bestRaw = strings.TrimSpace(v)
			bestCanon = cv
		}
	}
	return bestRaw
}

// isNewerChartVersion reports whether latest is strictly newer than installed
// under semver rules.  Both sides tolerate a leading "v".  When either side is
// not valid semver, falls back to plain string inequality to keep the ✓/↑
// column informative instead of silently saying "up-to-date".
func isNewerChartVersion(installed, latest string) bool {
	installed = strings.TrimSpace(installed)
	latest = strings.TrimSpace(latest)
	if installed == "" || latest == "" {
		return false
	}
	ci := canonicalSemver(installed)
	cl := canonicalSemver(latest)
	if ci == "" || cl == "" {
		return installed != latest
	}
	return xsemver.Compare(cl, ci) > 0
}
