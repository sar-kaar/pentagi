-- +goose Up
-- +goose StatementBegin
-- Per-flow authorization scope: the allow/deny rules that bound what a flow's
-- engine may target and (for egress auditing) what its host commands may reach.
-- Configurable from the GUI per flow. An absent row means "no per-flow scope"
-- (the engine then falls back to the process-wide env default; egress auditing
-- is skipped). The scope gate itself is never disabled - only its content lives
-- here.
CREATE TABLE IF NOT EXISTS bb_flow_scope (
    flow_id     BIGINT PRIMARY KEY REFERENCES flows (id) ON DELETE CASCADE,
    allow_rules TEXT[]      NOT NULL DEFAULT '{}',
    deny_rules  TEXT[]      NOT NULL DEFAULT '{}',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS bb_flow_scope;
-- +goose StatementEnd
