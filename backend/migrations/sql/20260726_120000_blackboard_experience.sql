-- +goose Up
-- +goose StatementBegin
-- H1 experience memory: cross-flow, cross-engagement utility for the blackboard
-- state-space engine. Unlike bb_intents.utility (scoped to one flow), this
-- compounds over ALL flows so the engine learns which hypothesis patterns pay
-- off and skips known dead ends (the persistent no-progress guard; also survives
-- resume, fixing the reset-on-resume gap). Additive and inert unless the engine
-- runs. Keyed by capability + an objective fingerprint (sha256 of the normalized
-- hypothesis), not by flow.
CREATE TABLE bb_experience (
  id            BIGINT       PRIMARY KEY GENERATED ALWAYS AS IDENTITY,
  capability    TEXT         NOT NULL DEFAULT '',
  objective_key TEXT         NOT NULL,              -- sha256 of the normalized hypothesis
  trials        BIGINT       NOT NULL DEFAULT 0,    -- how many times this objective was concluded
  wins          BIGINT       NOT NULL DEFAULT 0,    -- how many produced a verified fact
  utility       REAL         NOT NULL DEFAULT 0,    -- accumulated reward signal
  last_seen     TIMESTAMPTZ  NOT NULL DEFAULT CURRENT_TIMESTAMP,
  UNIQUE (capability, objective_key)
);
CREATE INDEX bb_experience_cap_idx ON bb_experience(capability);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS bb_experience;
-- +goose StatementEnd
