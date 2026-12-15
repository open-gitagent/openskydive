-- A trigger's other computers, after its first: its records go to
-- whichever of them all is free.
ALTER TABLE triggers ADD COLUMN more_computers text[] NOT NULL DEFAULT '{}';
