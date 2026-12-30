-- +goose Up
-- +goose StatementBegin
-- Blackboard state-space engine (clean-room port of the Cairn Fact/Intent/Hint
-- model; AGPL code NOT copied). Additive and inert until PENTAGI_ENGINE=blackboard
-- is set - the live linear subtask queue is untouched. A hunt searches from an
-- `origin` fact to a `goal` fact; workers claim open intents, run an OODA step and
-- write new facts/intents. The authorization gate is enforced in code before any
-- intent is claimable - this schema stores state only.

CREATE TYPE BB_INTENT_STATUS AS ENUM ('open', 'claimed', 'concluded', 'dead');

CREATE TABLE bb_facts (
  id              BIGINT         PRIMARY KEY GENERATED ALWAYS AS IDENTITY,
  flow_id         BIGINT         NOT NULL REFERENCES flows(id) ON DELETE CASCADE,
  kind            TEXT           NOT NULL DEFAULT 'fact',   -- 'origin' | 'goal' | 'fact' | 'skill'
  content         TEXT           NOT NULL,
  evidence_digest TEXT           NOT NULL DEFAULT '',       -- sha256 of verifying evidence
  verified        BOOLEAN        NOT NULL DEFAULT FALSE,    -- set only by the D1 verifier
  confidence      REAL           NOT NULL DEFAULT 0,
  created_by      TEXT           NOT NULL DEFAULT '',       -- worker/capability that wrote it
  created_at      TIMESTAMPTZ    NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX bb_facts_flow_idx     ON bb_facts(flow_id);
CREATE INDEX bb_facts_kind_idx     ON bb_facts(kind);
CREATE INDEX bb_facts_verified_idx ON bb_facts(verified);
CREATE INDEX bb_facts_digest_idx   ON bb_facts USING HASH (evidence_digest);

CREATE TABLE bb_intents (
  id               BIGINT             PRIMARY KEY GENERATED ALWAYS AS IDENTITY,
  flow_id          BIGINT             NOT NULL REFERENCES flows(id) ON DELETE CASCADE,
  status           BB_INTENT_STATUS   NOT NULL DEFAULT 'open',
  hypothesis       TEXT               NOT NULL,
  capability_tag   TEXT               NOT NULL DEFAULT '',  -- which worker capability can take it
  target_fact_id   BIGINT             NULL REFERENCES bb_facts(id) ON DELETE SET NULL,
  worker_id        TEXT               NOT NULL DEFAULT '',
  utility          REAL               NOT NULL DEFAULT 0,   -- self-evolving reward signal
  last_heartbeat_at TIMESTAMPTZ       NULL,
  concluded_at     TIMESTAMPTZ        NULL,
  created_at       TIMESTAMPTZ        NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX bb_intents_flow_idx      ON bb_intents(flow_id);
CREATE INDEX bb_intents_status_idx    ON bb_intents(status);
CREATE INDEX bb_intents_capability_idx ON bb_intents(capability_tag);
-- claim scan: open intents for a flow, oldest first (paired with FOR UPDATE SKIP LOCKED)
CREATE INDEX bb_intents_claim_idx     ON bb_intents(flow_id, status, created_at);

CREATE TABLE bb_intent_sources (
  intent_id  BIGINT  NOT NULL REFERENCES bb_intents(id) ON DELETE CASCADE,
  fact_id    BIGINT  NOT NULL REFERENCES bb_facts(id)   ON DELETE CASCADE,
  PRIMARY KEY (intent_id, fact_id)
);
CREATE INDEX bb_intent_sources_fact_idx ON bb_intent_sources(fact_id);

CREATE TABLE bb_hints (
  id          BIGINT       PRIMARY KEY GENERATED ALWAYS AS IDENTITY,
  flow_id     BIGINT       NOT NULL REFERENCES flows(id) ON DELETE CASCADE,
  content     TEXT         NOT NULL,
  created_at  TIMESTAMPTZ  NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX bb_hints_flow_idx ON bb_hints(flow_id);

-- per-project reason-lease mutex: one row per flow, held while a worker generates intents
CREATE TABLE bb_reason_lease (
  flow_id     BIGINT       PRIMARY KEY REFERENCES flows(id) ON DELETE CASCADE,
  holder      TEXT         NOT NULL DEFAULT '',
  acquired_at TIMESTAMPTZ  NULL,
  expires_at  TIMESTAMPTZ  NULL
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS bb_reason_lease;
DROP TABLE IF EXISTS bb_hints;
DROP TABLE IF EXISTS bb_intent_sources;
DROP TABLE IF EXISTS bb_intents;
DROP TABLE IF EXISTS bb_facts;
DROP TYPE IF EXISTS BB_INTENT_STATUS;
-- +goose StatementEnd
