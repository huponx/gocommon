package tasks

import _ "embed"

// Schema is the DDL of async_tasks (schema.sql), for the migrations of a service that uses this package.
//
//go:embed schema.sql
var Schema string
