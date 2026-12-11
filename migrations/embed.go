// Package migrations embeds the SQL schema migrations for Trickle.
//
// The files are applied by internal/store using goose. Keep the numeric prefix
// monotonic; goose orders migrations by the number in the filename.
package migrations

import "embed"

// FS holds every *.sql migration file. The store applies them from this
// filesystem, so the binary is self-contained.
//
//go:embed *.sql
var FS embed.FS
