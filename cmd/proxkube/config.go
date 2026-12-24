package main

// config.go — package-local helpers atop core.Config.  The Config struct,
// Load(), AutoDetect(), ParseEnvFile(), and the primitive helpers
// (IntDefault/ExpandHome/IncrementIPv4) all live in internal/core.  This file
// is intentionally thin; see core_compat.go for the unexported aliases.
