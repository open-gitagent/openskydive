# Store

What the Console keeps: its computers, the workflows and the agent
definitions people save, each saved version kept, and every session it
started with every event its Comm Head sent. One package,
`internal/store`, the only one with SQL. It has two adapters behind the
same methods: Postgres for the Console, and memory for tests and for a
Console run without a database. The core packages say what they need as
interfaces of their own (`computers.Store`, `triggers.Store`); the Console
says what it needs of the rest. Nothing here decides a rule: the store
keeps what it is given and refuses only what would break what it keeps (a
name twice, a version saved over another, a record changed since it was
read).

```
 console ──▶ computers.Registry ──▶ computers.Store ─┐
         ├─▶ triggers.Dispatcher ─▶ triggers.Store ──┤
         └─▶ workflows, agents, sessions ────────────┴─▶ store.Postgres (pgx)  or  store.Memory
```

## Interface

- `Open(ctx, url, key)`: a `Postgres` on the database at `url`, its tables
  brought up to date first; `key` seals the secrets it keeps: the Comm
  Head access tokens, the triggers' secrets and their records' fields,
  each bound to its row. A secret kept in an older form is sealed anew
  only as the migration that binds it applies (below). `Close()` ends
  it.
- `NewMemory()`: a `Memory`, holding the same in maps.
- Both have:
  - **Computers** (`computers.Store`): `ListComputers`, `GetComputer`,
    `PutComputer` (added or replaced, its last health check with it),
    `DeleteComputer`. A name another computer has, in any capitals, is
    `computers.ErrNameTaken`; an id none has, `computers.ErrNotFound`.
  - **Workflows**: `SaveWorkflow(ctx, WorkflowVersion)`: the workflow's next
    version, which must be one above the newest (`ErrConflict` when another
    was saved first, `ErrNotFound` for a version 1 above none; versions
    start at 1); `Workflows` (each workflow's newest version, by name in
    any capitals, then by id); `WorkflowVersion(ctx, id, n)` (`n` 0 for
    the newest).
  - **Agents**: `SaveAgent`, `Agents`, `AgentVersion`, the same way.
  - **Sessions**: `AddSession`, `Sessions` (newest first), `Session`,
    `NewestSessions(ctx, workflow, trials, limit)` (the newest `limit`, of
    one workflow when it is not `""`, without their rows, the trials of
    recordings' drafts among them only when `trials`), `Trials(ctx,
    recording, limit)` (one recording's trials, the same way), `TrialHeads(ctx,
    recordings)` (how many trials each of many recordings has, with the
    newest, in one read), each read with its
    rows counted (`RowCount`); `AddEvent` (an event's exact bytes; one it
    has already is skipped; one of a session it does not have is
    `ErrNotFound`), `Events(ctx, id, after)`, `EventsOfKind(ctx, id,
    kinds...)` (the few a count needs, as `row_done`), `EventsOfKindIn(ctx,
    ids, kinds...)` (the same of many sessions in one read, for a list),
    `LastEventID` (where a stream resumes), `EndSession` (its outcome and
    reason, once
    `session_ended` is kept), `ForgetSession` (Comm Head confirmed it
    deleted its file), `Following` (the sessions whose events are still to
    come), `AddAudit` and `Audit` (the audit log, the newest first).
  - **Recordings** (`Recording`, with `FromSession`, the chat it was made
    from, `""` for one a person recorded): `PutRecording` (kept or
    replaced, its state the Console's JSON, which the store does not read),
    `Recording` (with its state), `Recordings(ctx, limit)` (the newest,
    without their states, for a list), `StillRecording` (those kept as
    recording, with their states, for a Console that starts) and
    `DeleteRecording` (its trials stay, as runs do).
  - **Triggers** (`triggers.Store`, its types `triggers.Trigger` and
    `triggers.Record`): `SaveTrigger` (added or changed; a revoke stays),
    `FireTrigger(ctx, id, was, at)` (when it last fired moved from `was`
    to `at` only while it is still `was`, saying whether: a time is so
    claimed by one play alone, and given back the same way);
    `RotateTrigger`, `MoveTrigger`, `RevokeTrigger` (each its own
    columns alone, so none undoes another made from the trigger as read
    before);
    `Trigger`, `Triggers` (the newest first); and their records:
    `AddRecords` (none for a revoked trigger, `triggers.ErrRevoked`, the
    trigger's row held while they are kept so a revoke comes before or
    after them whole; each received when its call says, on the Console's
    clock, and after its last play; each new one kept, and one whose
    record ended not done
    queued again; any other repeated id said to be one),
    `TriggerRecord`, `Records` (a trigger's newest, without their
    fields), `QueuedRecords` (a trigger's oldest queued, with their
    fields), `RunningRecords` (every trigger's, in the order they came),
    `DueCallbacks(ctx, now, limit)` (up to `limit` of each trigger, the
    longest due first, so one trigger's backlog hides no other's),
    `PutRecord` (a record as it now is; nil fields drop them; its
    caller's context stays), `PutRecordIf` (the same while the record's
    status is still the one read, saying whether it was kept: a session
    taking a record and a revoke failing it never undo each other),
    `PutCallback` (a callback's attempts, when it is due again and why it
    was not heard, kept only while the record is still the play called
    back, by its status and when it was received).

The Console, its routes and its follower of Comm Head's events are in the
Console's note.

## Tables

| Table | Holds |
|---|---|
| `computers` | `id`, `name` (unique in any capitals), `address`, `access_token` (sealed, bound to its id, address, `cert_sha256` and `triggers_paused`; 011), the last health check: `health_at`, `health` (`jsonb`), `health_problem`, `vault` (`jsonb`: its vault settings, nothing secret), `cert_sha256` (its Comm Head's pinned certificate fingerprint; 010), `triggers_paused` (its address or certificate changed, not yet confirmed; 010) |
| `workflow_versions` | `(workflow_id, version)`, `name`, `description`, `file` (the YAML exactly as saved), `saved_at` |
| `agent_versions` | `(agent_id, version)`, `name`, `label` (agent.yaml's version), `description`, `model` (what runs it, `connector:name`), `files` (`jsonb`, path to text), `saved_at`, `harness` (`''` or `gitagent` for gitagent, `own` for Comm Head's own loop, `live` for the live harness; 008) |
| `sessions` | `id`, `computer_id`, `workflow_id`, `workflow_version`, `agent_id`, `agent_version`, `rows` (`jsonb`: plain cells only), `started_at`, `ended_at`, `outcome`, `reason`, `forgotten`, `trigger_id` (`''` for a session a person started), `trial_of` (the recording whose draft it tries, `''` for a run; 012: a trial has no `workflow_id`, and the draft's version as its `workflow_version`), `permission_mode` (a chat's, `ask` or `auto`; `''` for a workflow's session; 014) |
| `recordings` | `id`, `computer_id`, `name`, `started_at`, `stopped_at` (null while it records), `steps`, `draft_version`, `saved_as` (the workflow it was saved as, `''` for none), `from_session` (the chat it was made from, `''` for one a person recorded; 015), `state` (`jsonb`: the Console's, made again into the recording; it holds no sealed value; 013) |
| `session_events` | `(session_id, id)`, `kind`, `raw` (the event's exact bytes, as `text`); a run's suggested fixes are read from its `agent_did` events here, so they need no table of their own |
| `triggers` | `id`, `workflow_id`, `name`, `computer_id`, `agent_id` (`''` as recorded), `callback_url`, `secret` and `callback_secret` (sealed, each bound to the trigger's id and its own column), `revoked`, `created_at`, `schedule` (`jsonb`, `NULL` for none) and `fired_at` (the last of its times played; never goes back), `more_computers` (`text[]`, its computers after the first; 007): a workflow's triggers (the triggers note) |
| `trigger_records` | `trigger_id` and `id` (their record's, once each), `seq` (in order), `fields` (sealed JSON, bound to the trigger's and the record's ids, until the record ends), `context`, `status`, `message`, `session_id`, `row_number`, `received_at`, `attempts`, `callback_due` (`NULL` when none is), `callback_error` |
| `audit` | `id` (in order), `at`, `actor`, `action` (such as `computer.add`, `run.start`), `subject` (the id it was done to), `detail` (in words, never a secret): each change made through the Console |
| `schema_version` | The number of the last migration applied |
| `sealing` | `version`: how the secrets kept are sealed: 1, bound to nothing; 2, each bound to its row (009); 3, the tokens bound to their computer's certificate and pause too (011). It records what was done; nothing reads it to decide what opens |

Indexes beyond the keys (009 but for the first three): `computers_name`
(a name once, in any capitals); `trigger_records_queued` and
`trigger_records_due` (a trigger's queue, the callbacks due);
`sessions_newest` and `sessions_newest_of_workflow` (the newest sessions,
of all and of one workflow); `sessions_trials` (a recording's trials, the
newest first); `recordings_newest` (the recordings, the newest
first); `sessions_followed` (those not forgotten);
`session_events_kind` (a session's events of a kind); and
`trigger_records_running` and `trigger_records_newest` (the records
sessions play, a trigger's newest).

## Decided in the design check

- **Postgres through `pgx`**: the standard library has `database/sql` but
  no driver for Postgres; pgx is the one most used, with its own pool. It
  is the one dependency the store adds.
- **Migrations are numbered files**, `migrations/001_first.sql` and on,
  embedded in the program and applied in order at `Open`, each in a
  transaction with the `schema_version` it brings; about 30 lines, no
  library. There is no way down: a change is a new file.
- **Two adapters, one test suite.** `Memory` lets the Console's route tests
  and a Console without a database run anywhere; the same tests run
  against both, Postgres only when `CONSOLE_TEST_POSTGRES` names one, as
  the real-desktop tests run only on a real desktop. CI's Linux job gives
  them one. `make db` starts a throwaway one on this machine:
  `CONSOLE_TEST_POSTGRES=postgres://postgres@localhost:55433/postgres?sslmode=disable make test`.
- **A version is a row, never changed.** A save names the version it
  started from and becomes the next; when someone saved since, the
  database refuses it (the key `(workflow_id, version)` is taken) and the
  Console answers `409`. There is no table of workflows apart from their
  versions: a workflow is its versions.
- **An event's exact bytes**: kept as `text`, not `jsonb`, which would
  reorder its fields; the Console decodes them only to show them, so a
  kind it does not know loses nothing (the protocol note). Its id and kind
  sit beside them to find them by.
- **No sealed value, and secrets by name only.** A session keeps its rows'
  plain cells, never a sealed column's; a workflow holds only the names
  of the vault's secrets. The Comm Head access token is the Console's own
  credential, so it is kept, sealed with AES-GCM under `CONSOLE_KEY`, and
  opened only to call that Comm Head.
- **A sealed value opens only in its own row.** Each is sealed with what
  it belongs to as AES-GCM's additional data: its column and its row's
  ids, and for a computer's token its address, its pinned certificate and
  whether its triggers are paused too. One copied to another row or
  column, a trigger's two secrets swapped, or a computer's address,
  certificate or pause changed in the database rather than through the
  Console, no longer opens: the Console then holds no token for the
  computer, plays no trigger's records on it, and the token is given
  again.
- **An older form opens only inside its migration.** The secrets kept
  bound to nothing are bound to their rows as migration 009 applies, and
  the tokens bound to id and address alone are bound to their
  certificate and pause as 011 applies, each in that migration's
  transaction (`rebinds`). Nowhere else is a secret opened bound to less
  than its row now is, so a value in an older form written to the
  database later, the `sealing` mark set back or not, never opens. One
  the key could not open as its migration applied (sealed with another
  key) is lost, and given again.
- **A trigger and its record are `internal/triggers`' types**, and the
  store implements `triggers.Store`, as it does `computers.Store`: the
  dispatcher lives there and may not import the store.
- **What every page reads is found by index, and the list has a limit**:
  `NewestSessions` reads the newest sessions without their rows, which a
  list only counts, the trials of recordings' drafts among them only when
  asked; `Trials` reads one recording's.
- **One Console**: no leases, no notices between Consoles. The Console
  follows each session's events itself and wakes its readers in its own
  process.
- **Left out on purpose**, from the old store: a second database, a
  generic document table, leases by the database's clock, a hash-chained
  audit, budgets.

## Where the code is

| File | Holds |
|---|---|
| `internal/store/store.go` | The package's doc, the records (`WorkflowVersion`, `AgentVersion`, `Session`), the errors |
| `internal/store/postgres.go` | `Open`, the migrations, sealing a secret bound to its row, binding the older forms anew in their migrations |
| `internal/store/computers.go`, `versions.go`, `sessions.go`, `triggers.go`, `audit.go` | Each kind of record, in Postgres |
| `internal/store/memory.go` | `Memory`, every kind |
| `internal/store/migrations/` | The SQL, one numbered file each |
| `internal/store/store_test.go` | One suite, run on `Memory` and, when given, on Postgres |

## Seams to test

- **Each method, through the suite**, on both adapters: a computer added,
  renamed, its name taken in other capitals, removed; versions saved in
  turn, a save from an old version refused; a session's events kept once
  each, read after an id, the session ended and forgotten; the newest
  sessions read without their rows; a trigger's records queued, taken,
  ended and called back, the callbacks due taken per trigger, a record
  kept only while its status is as read; a recording kept, listed and
  removed, and one made from a chat naming its chat in the list; and where the adapters once
  differed (an event of no session, a version below 1, one name's order,
  a record's context).
- **What is sealed, on Postgres alone**: the table never holds an access
  token, a trigger's secret or a record's fields in plain; a store opened
  with another key cannot read them; one moved to another row or column,
  or left in a row whose address, certificate or pause was changed, does
  not open; the secrets of a database from before they were bound are
  bound as their migrations apply, and a value in an older form written
  afterwards, the mark set back, never opens.
- **The Console's routes**, against `Memory` (the Console's note).

## Weak spots

- **An older form of a secret opens again only if the schema is rolled
  back**: someone who drops what 009 to 011 added (a table, six indexes,
  two columns) and their rows in `schema_version` makes them apply again,
  and a value written in an older form then opens. Who can do that holds
  the database whole; the `sealing` mark alone opens nothing.
- **A Console without `CONSOLE_DATABASE_URL` keeps everything in memory**:
  nothing survives a restart. It is for trying the Console, never for a
  client.
- **`CONSOLE_KEY` lost, the tokens are lost**: each computer's access token
  must be given again. A key changed without moving the tokens over has
  the same effect.
- **Removing a computer, a workflow or an agent** that sessions name keeps
  the sessions: they hold its id and the version they played, which stays
  readable until a version is ever removed (none is today).
- **Nothing is ever deleted**: sessions, their events, ended records and
  the audit log grow for as long as the Console runs. The indexes keep
  the pages quick; the disk still fills, and there is no retention yet.
- **A computer's address changed in the database by hand** loses its
  token, as the token is bound to the address: change it through the
  Console, which seals the token again.
- **The Postgres half of the suite runs only where a database is given**
  (`CONSOLE_TEST_POSTGRES`): CI's Linux job, or `make db` on this machine.
