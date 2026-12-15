-- The recordings, kept so a person finds them again and a Console that
-- restarts has them: each one's state is the Console's, as JSON, made
-- again into the recording; it holds no sealed value. Steps, the draft's
-- version and the workflow it was saved as are kept beside it for a list,
-- which reads no state.
CREATE TABLE recordings (
    id            text PRIMARY KEY,
    computer_id   text NOT NULL,
    name          text NOT NULL,
    started_at    timestamptz NOT NULL,
    stopped_at    timestamptz,
    steps         integer NOT NULL DEFAULT 0,
    draft_version integer NOT NULL DEFAULT 0,
    saved_as      text NOT NULL DEFAULT '',
    state         jsonb NOT NULL
);
CREATE INDEX recordings_newest ON recordings (started_at DESC, id DESC);
