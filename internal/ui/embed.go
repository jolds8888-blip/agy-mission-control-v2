package ui

import _ "embed"

//go:embed dashboard.html
var embeddedHTML string

// HTML returns the self-contained MCP App HTML bundled at compile time.
func HTML() string {
	return embeddedHTML
}
