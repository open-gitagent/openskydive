-- A trigger's schedule, the days and times it plays, and when it last
-- played on it.
ALTER TABLE triggers ADD COLUMN schedule jsonb, ADD COLUMN fired_at timestamptz;
