-- +goose Up
-- +goose StatementBegin

-- Subtasks of the same task that should finish before this one starts. No
-- foreign key: refinement replaces planned rows, and an id that no longer
-- exists counts as satisfied.
ALTER TABLE subtasks ADD COLUMN depends_on BIGINT[] NOT NULL DEFAULT '{}';

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

ALTER TABLE subtasks DROP COLUMN depends_on;

-- +goose StatementEnd
