package migrations

import "embed"

// FS embeds all declarative SQL migrations for zero-external-binary execution via goose.
//
//go:embed *.sql
var FS embed.FS
