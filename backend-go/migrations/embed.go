package migrations

import "embed"

// FS embeds the SQL migration files for Horizon Pathway A.
//
//go:embed *.sql
var FS embed.FS

