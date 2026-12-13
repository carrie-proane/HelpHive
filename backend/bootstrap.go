// Package helphive exposes the database assets shipped with the backend.
package helphive

import "embed"

// DatabaseAssets contains the schema migrations and the opt-in demo fixtures.
//
//go:embed migrations/*.sql data/db.json
var DatabaseAssets embed.FS
