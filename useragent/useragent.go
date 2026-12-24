// Package useragent provides the default User-Agent used for target-facing
// HTTP requests. The default mimics a common desktop browser so traffic does
// not carry a product/agent-specific identifier; override with the
// WOODPECKER_USER_AGENT environment variable (legacy ARTEX_USER_AGENT accepted) if a custom value is needed.
package useragent

import (
	"os"
	"strings"
)

// Default is a common desktop Chrome User-Agent string.
const Default = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

// Get returns the configured User-Agent (env WOODPECKER_USER_AGENT, legacy ARTEX_USER_AGENT) or Default.
func Get() string {
	if v := strings.TrimSpace(os.Getenv("WOODPECKER_USER_AGENT")); v != "" {
		return v
	}
	if v := strings.TrimSpace(os.Getenv("ARTEX_USER_AGENT")); v != "" {
		return v
	}
	return Default
}
