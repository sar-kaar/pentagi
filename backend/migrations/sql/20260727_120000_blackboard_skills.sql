-- +goose Up
-- +goose StatementBegin
-- H2 skill library: verified PoCs become reusable, cross-flow techniques. When
-- the D1 verifier confirms a candidate that carries a PoC, the engine stores the
-- technique here (deduped by capability + a signature = sha256 of the normalized
-- PoC command). On later flows the planner is fed the known-working techniques as
-- hints, so proven methods are reused instead of rediscovered. Additive and inert
-- unless the engine runs; cross-flow (no flow_id), like bb_experience.
CREATE TABLE bb_skills (
  id          BIGINT       PRIMARY KEY GENERATED ALWAYS AS IDENTITY,
  capability  TEXT         NOT NULL DEFAULT '',
  signature   TEXT         NOT NULL,              -- sha256 of the normalized PoC command
  poc         TEXT         NOT NULL,              -- the reproducible command
  success_is  TEXT         NOT NULL DEFAULT '',   -- success marker substring
  uses        BIGINT       NOT NULL DEFAULT 1,    -- how many times this technique verified
  created_at  TIMESTAMPTZ  NOT NULL DEFAULT CURRENT_TIMESTAMP,
  last_used   TIMESTAMPTZ  NOT NULL DEFAULT CURRENT_TIMESTAMP,
  UNIQUE (capability, signature)
);
CREATE INDEX bb_skills_cap_idx ON bb_skills(capability);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS bb_skills;
-- +goose StatementEnd
