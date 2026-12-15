-- The harness an agent version runs in: '' for the default, gitagent,
-- 'own' for Comm Head's own loop, or 'live' for that loop over one open
-- connection to a real-time model.
ALTER TABLE agent_versions ADD COLUMN harness text NOT NULL DEFAULT '';
