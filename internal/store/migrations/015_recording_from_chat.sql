-- A recording made from what a chat's agent did keeps the chat's session,
-- beside its state, for the list to mark it; '' for one a person recorded.
ALTER TABLE recordings ADD COLUMN from_session text NOT NULL DEFAULT '';
