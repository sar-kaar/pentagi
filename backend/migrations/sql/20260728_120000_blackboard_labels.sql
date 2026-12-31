-- +goose Up
-- +goose StatementBegin
-- H3 reflector verified labels: the D1 verifier's verdict is the ground truth for
-- whether a worker's claim was justified. Every candidate fact yields one label -
-- what the worker CLAIMED (goal proof or not) versus what the verifier actually
-- CONFIRMED - so per-capability reliability (precision of claimed proofs) can be
-- measured and fed back to the planner. This turns verification into a learning
-- signal that calibrates trust in each agent role. Cross-flow; additive and inert
-- unless the engine runs.
CREATE TABLE bb_labels (
  id          BIGINT       PRIMARY KEY GENERATED ALWAYS AS IDENTITY,
  capability  TEXT         NOT NULL DEFAULT '',
  claimed     BOOLEAN      NOT NULL DEFAULT FALSE,   -- worker asserted this proves the goal
  verified    BOOLEAN      NOT NULL DEFAULT FALSE,   -- D1 verifier confirmed it
  confidence  REAL         NOT NULL DEFAULT 0,       -- verifier confidence
  created_at  TIMESTAMPTZ  NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX bb_labels_cap_idx ON bb_labels(capability);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS bb_labels;
-- +goose StatementEnd
