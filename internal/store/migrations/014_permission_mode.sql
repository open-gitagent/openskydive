-- A chat keeps its permission mode, how its agent's actions that may send
-- or submit go: 'ask' or 'auto'; '' for a workflow's session.
ALTER TABLE sessions ADD COLUMN permission_mode text NOT NULL DEFAULT '';
