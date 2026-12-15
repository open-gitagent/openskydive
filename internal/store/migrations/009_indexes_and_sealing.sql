-- What the Console reads on every page and every tick, found by index
-- rather than by reading every row: the newest sessions, of all and of one
-- workflow; the sessions still followed; a session's events of a kind; the
-- records sessions play; and a trigger's newest records.
CREATE INDEX sessions_newest ON sessions (started_at DESC, id DESC);
CREATE INDEX sessions_newest_of_workflow ON sessions (workflow_id, started_at DESC, id DESC);
CREATE INDEX sessions_followed ON sessions (id) WHERE NOT forgotten;
CREATE INDEX session_events_kind ON session_events (session_id, kind, id);
CREATE INDEX trigger_records_running ON trigger_records (seq) WHERE status = 'running';
CREATE INDEX trigger_records_newest ON trigger_records (trigger_id, seq);

-- How the secrets kept are sealed: 1, bound to nothing; 2, each bound to
-- its row and column, which the program seals anew at its start.
CREATE TABLE sealing (version integer NOT NULL);
INSERT INTO sealing (version) VALUES (1);
