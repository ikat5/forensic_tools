// Package frontend holds the user interface: plain HTML, CSS and ES modules,
// embedded in the desktop app and in the developer web server.
package frontend

import "embed"

// FS has index.html at its root.
//
//go:embed index.html css js icons img
var FS embed.FS
