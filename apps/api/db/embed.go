// Package db expone las migraciones goose embebidas en el binario de migración.
package db

import "embed"

// Migraciones contiene db/migrations/*.sql.
//
//go:embed migrations/*.sql
var Migraciones embed.FS
