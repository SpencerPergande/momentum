// Package migrations embeds momentum's SQL migrations, which the service
// applies at startup with db.Migrate(ctx, pool, migrations.FS, ".", ...).
package migrations

import "embed"

// FS holds the *.sql files of this directory.
//
//go:embed *.sql
var FS embed.FS
