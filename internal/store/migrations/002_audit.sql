-- The audit log: each change made through the Console, newest last.
CREATE TABLE audit (
    id      bigserial PRIMARY KEY,
    at      timestamptz NOT NULL DEFAULT now(),
    -- who made it: the Console's token, this computer, later a person
    actor   text NOT NULL,
    -- what was done, such as computer.add or run.start
    action  text NOT NULL,
    -- the id it was done to
    subject text NOT NULL,
    -- what changed, in words: never a secret
    detail  text NOT NULL
);
