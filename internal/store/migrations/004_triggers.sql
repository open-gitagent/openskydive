-- A workflow's triggers, and the records their calls hand over.
CREATE TABLE triggers (
    id text PRIMARY KEY,
    workflow_id text NOT NULL,
    name text NOT NULL,
    computer_id text NOT NULL,
    agent_id text NOT NULL DEFAULT '',
    callback_url text NOT NULL DEFAULT '',
    secret bytea NOT NULL,
    callback_secret bytea NOT NULL,
    revoked boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE trigger_records (
    trigger_id text NOT NULL REFERENCES triggers (id),
    id text NOT NULL,
    seq bigserial,
    fields bytea,
    context text NOT NULL DEFAULT '',
    status text NOT NULL,
    message text NOT NULL DEFAULT '',
    session_id text NOT NULL DEFAULT '',
    row_number integer NOT NULL DEFAULT 0,
    received_at timestamptz NOT NULL DEFAULT now(),
    attempts integer NOT NULL DEFAULT 0,
    callback_due timestamptz,
    callback_error text NOT NULL DEFAULT '',
    PRIMARY KEY (trigger_id, id)
);

CREATE INDEX trigger_records_queued ON trigger_records (trigger_id, seq) WHERE status = 'queued';
CREATE INDEX trigger_records_due ON trigger_records (callback_due) WHERE callback_due IS NOT NULL;
