// Package migrations exposes SQL migrations embedded into the binary so the
// service can apply them at startup without shipping SQL files separately.
package migrations

import "embed"

// FS holds every *.sql file in this directory.
//
//go:embed *.sql
var FS embed.FS
