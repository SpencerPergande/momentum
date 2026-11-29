// Package migrations embeds identity's SQL migrations, which the service
// applies at startup with db.Migrate.
package migrations

import "embed"

// FS holds the *.sql files in this directory. Pass it to db.Migrate with
// dir ".".
//
//go:embed *.sql
var FS embed.FS
