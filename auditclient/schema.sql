-- DDL of the outbox behind auditclient.UseOutbox. gocommon owns it: a service that sends audit events through the
-- outbox (identity, workspace, finance, billing, dictionary; audit only when it uses UseOutbox itself) copies this
-- file into its own migrations. Keep it in the baseline of the
-- databases that use it (TestSchemaMatchesBaseline).
CREATE TABLE audit_outbox (
    id          bigserial   PRIMARY KEY,
    service     text        NOT NULL,
    payload     jsonb       NOT NULL,
    attempts    integer     NOT NULL DEFAULT 0,
    next_at     timestamptz NOT NULL DEFAULT now(),
    claimed_until timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now(),
    sent_at     timestamptz
);
CREATE INDEX audit_outbox_todo_idx ON audit_outbox (service, next_at) WHERE sent_at IS NULL;
CREATE INDEX audit_outbox_sent_idx ON audit_outbox (sent_at) WHERE sent_at IS NOT NULL;
