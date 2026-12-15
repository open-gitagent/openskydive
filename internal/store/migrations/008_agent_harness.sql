-- The harness an agent version runs in: '' for the default, gitagent, or
-- 'own' for Comm Head's own loop.
ALTER TABLE agent_versions ADD COLUMN harness text NOT NULL DEFAULT '';
