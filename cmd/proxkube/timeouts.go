package main

import "time"

// HTTP client timeouts used across the codebase.
// Change here to tune all external API calls at once.
const (
	// httpClientFastTimeout is for lightweight health checks and version lookups
	// where a slow response indicates a problem rather than slow work.
	httpClientFastTimeout = 8 * time.Second
)
