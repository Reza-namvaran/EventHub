// Package migrations embeds this service's SQL scripts, applied in file-name order.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
