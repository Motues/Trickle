// Package tracker embeds the vendored Umami tracking script.
//
// The script is a build artifact (see tracker/NOTICE.md) committed to the
// repository so that `go build` stays a single-command, Node-free operation.
package tracker

import _ "embed"

// Script is the minified tracker served at /script.js.
//
//go:embed dist/script.js
var Script []byte

// Version is the upstream Umami tag the script was built from.
const Version = "3.5.1"
