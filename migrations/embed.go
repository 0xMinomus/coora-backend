package migrations

import "embed"

// FS embeds SQL migration files for CLI and startup migration execution.
//
//go:embed *.sql
var FS embed.FS
