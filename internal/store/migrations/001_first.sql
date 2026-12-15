-- The Console's first tables: computers, saved versions of workflows and
-- agents, and sessions with their events.

CREATE TABLE computers (
    id             text PRIMARY KEY,
    name           text NOT NULL,
    address        text NOT NULL,
    -- the Comm Head access token, sealed with the Console's key; NULL for none
    access_token   bytea,
    health_at      timestamptz,
    health         jsonb,
    health_problem text NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX computers_name ON computers (lower(name));

CREATE TABLE workflow_versions (
    workflow_id text NOT NULL,
    version     integer NOT NULL CHECK (version >= 1),
    name        text NOT NULL,
    description text NOT NULL,
    file        text NOT NULL,
    saved_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workflow_id, version)
);

CREATE TABLE agent_versions (
    agent_id        text NOT NULL,
    version         integer NOT NULL CHECK (version >= 1),
    name            text NOT NULL,
    label           text NOT NULL,
    description     text NOT NULL,
    model           text NOT NULL,
    files           jsonb NOT NULL,
    saved_at        timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (agent_id, version)
);

CREATE TABLE sessions (
    id               text PRIMARY KEY,
    computer_id      text NOT NULL,
    workflow_id      text NOT NULL,
    workflow_version integer NOT NULL,
    agent_id         text NOT NULL,
    agent_version    integer NOT NULL,
    -- the rows' plain cells: a sealed column's never
    rows             jsonb NOT NULL,
    started_at       timestamptz NOT NULL DEFAULT now(),
    ended_at         timestamptz,
    outcome          text NOT NULL DEFAULT '',
    reason           text NOT NULL DEFAULT '',
    forgotten        boolean NOT NULL DEFAULT false
);

CREATE TABLE session_events (
    session_id text NOT NULL REFERENCES sessions (id),
    id         bigint NOT NULL,
    kind       text NOT NULL,
    -- the event's exact bytes, as Comm Head sent them
    raw        text NOT NULL,
    PRIMARY KEY (session_id, id)
);
