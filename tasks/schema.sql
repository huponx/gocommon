-- DDL of the table behind gocommon/tasks. gocommon owns it: a service that uses tasks.Store copies this file into its
-- own migrations (its own database, one row per (service, kind) of its own). Keep it in the baseline of the
-- databases that use it (TestSchemaMatchesBaseline).
CREATE TABLE async_tasks (
    service      text        NOT NULL,
    kind         text        NOT NULL,
    status       text        NOT NULL CHECK (status IN ('pending', 'running', 'done', 'failed')),
    requested_at timestamptz NOT NULL,
    started_at   timestamptz,
    finished_at  timestamptz,
    result       jsonb       NOT NULL DEFAULT '{}',
    error        text        NOT NULL DEFAULT '',
    PRIMARY KEY (service, kind)
);
