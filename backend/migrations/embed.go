// Package migrations embeds the SQL migration files into the backend binary,
// so internal/migrate can apply them itself instead of relying on the manual
// `just migrate` step.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
