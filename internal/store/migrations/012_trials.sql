-- A session that tries a recording's draft before it is saved says which
-- recording: '' for a run. Trials are kept apart from the runs: read by
-- their recording, the newest first.
ALTER TABLE sessions ADD COLUMN trial_of text NOT NULL DEFAULT '';
CREATE INDEX sessions_trials ON sessions (trial_of, started_at DESC, id DESC) WHERE trial_of <> '';
