package main

// vault_unseal.go — thin shim; all logic lives in internal/lifecycle/vault.

import (
	vaultpkg "github.com/MarcelSchindel/proxkube/internal/lifecycle/vault"
)

// ─── type alias ───────────────────────────────────────────────────────────────

type vaultArgs = vaultpkg.Args

// ─── constant aliases ─────────────────────────────────────────────────────────
//
// vaultAutoUnsealDefaultCr is referenced by vault_unseal_test.go (package main).

const vaultAutoUnsealDefaultCr = vaultpkg.AutoUnsealDefaultCr

// ─── func wrappers ────────────────────────────────────────────────────────────

func parseVaultArgs(args []string) vaultArgs { return vaultpkg.ParseArgs(args) }

func runVault(cfg runtimeConfig, va vaultArgs) error {
	return vaultpkg.Run(cfg, va, version)
}
