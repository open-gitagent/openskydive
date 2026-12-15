-- The trigger that started a session, '' for one a person started.
ALTER TABLE sessions ADD COLUMN trigger_id text NOT NULL DEFAULT '';
