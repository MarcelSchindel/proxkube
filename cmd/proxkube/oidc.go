package main

// oidc.go — migration shim: delegates to internal/lifecycle/oidc so that
// existing callers in the main package compile unchanged.

import oidcpkg "github.com/MarcelSchindel/proxkube/internal/lifecycle/oidc"

type oidcPrereqResult = oidcpkg.PrereqResult

func checkOIDCPrereqs(cfg runtimeConfig) (oidcPrereqResult, error) {
	return oidcpkg.CheckPrereqs(cfg)
}

func createAuthentikOIDCProvider(cfg runtimeConfig, onLine func(string)) (clientID, clientSecret string, err error) {
	return oidcpkg.CreateAuthentikOIDCProvider(cfg, onLine)
}

func configureKubeAPIServerOIDC(cfg runtimeConfig, issuerURL, clientID, clientSecret string, onLine func(string)) error {
	return oidcpkg.ConfigureKubeAPIServerOIDC(cfg, issuerURL, clientID, clientSecret, onLine)
}
