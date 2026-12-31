-- +goose Up
-- +goose StatementBegin
-- The planner (reasoner) proposes an intent against a specific target, but
-- bb_intents only stored a hypothesis + capability, so the worker had to fall
-- back to the origin target - wrong whenever the planner picks a different
-- in-scope asset. Store the intent's target so the worker acts on the asset the
-- planner (and the scope gate) actually approved. Additive; default '' keeps old
-- rows valid (worker falls back to the origin fact when empty).
ALTER TABLE bb_intents ADD COLUMN target TEXT NOT NULL DEFAULT '';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE bb_intents DROP COLUMN IF EXISTS target;
-- +goose StatementEnd
