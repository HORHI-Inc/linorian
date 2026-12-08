// Package migrations holds the goose SQL migrations of LINORIAN and exposes
// them as an embedded filesystem, so the schema can be applied without the
// goose CLI (see apps/api/cmd/migrate) and shipped inside the API image.
package migrations

import "embed"

// FS contains every migration of the schema, rooted at this directory.
// goose should be pointed at "." after goose.SetBaseFS(FS).
//
//go:embed *.sql
var FS embed.FS
