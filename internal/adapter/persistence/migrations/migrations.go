// Package migrations embeds mast's PostgreSQL schema migrations applied by cask.
package migrations

import "embed"

// FS holds SQL migration files applied in lexical order.
//
//go:embed *.sql
var FS embed.FS
