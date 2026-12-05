package auditclient

import _ "embed"

// Schema is the DDL of audit_outbox (schema.sql), for the migrations of a service that uses UseOutbox.
//
//go:embed schema.sql
var Schema string
