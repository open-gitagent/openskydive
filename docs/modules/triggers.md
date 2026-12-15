# Triggers

A trigger lets another system start a workflow with no person in the
Console. That system keeps its own records (a request to open a bank
account) in its own database and pushes them to us: each record is a row
of the workflow, played on the trigger's computer when it is free, and
each record's end is called back to that system. We never read its
database. A trigger may also have a schedule: its records then wait for
its next time, and a workflow that takes no rows is played at each of its
times, with no call at all. One core package, `internal/triggers` (no
HTTP or SQL), holds every decision: how a call is signed and checked, a
record's life from queued to called back, and the dispatcher. The Console
serves the calls, keeps the records in the store, and gives the
dispatcher what it alone knows (`triggers.Console`).

```
 their system ──POST /hooks/triggers/{id}──▶ Console: signature, columns, audit ─▶ store: queued
   (signed with the trigger's secret)                                                  │
                                              triggers.Dispatcher, every 5 s:          ▼
                                              1. computer free ─▶ a session, records as rows ─▶ Comm Head
                                              2. session ended ─▶ each record as its row ended
                                              3. callback due  ─▶ POST callback_url, signed ──▶ their system
                                                                  (again after 15 s … 25 min, 8 tries)
```

## Interface

**`internal/triggers`**:

- `Sign(secret, ts, body)`: `sha256=` and the hex of HMAC-SHA256 over the
  unix time, a dot, and the body. `Verify(secret, timestamp, signature,
  body, now)`: the time within five minutes (`Skew`), the signature
  compared in constant time. `Replays`: the signatures of the calls whose
  records were kept (`Keep`), each remembered while its time could still
  be taken (`Kept`), so the same signed call sent again queues nothing
  again.
- `Trigger` and `Record`, as they are kept, and `Store`, what keeps them
  (the store implements it).
- `Schedule{Days, Times, Zone}`: when a trigger plays, at each time
  (`"09:00"`) on each day (`"mon"` to `"sun"`, none for every day) in an
  IANA time zone (`""` for UTC). `Check()` refuses a day or a time it
  does not know, a time twice, no time, or a zone not known; `Last(now)`
  is the last of its times at or before now, `Next(now)` the first after.
  Standard library only: no cron expressions, whose power no trigger
  needs.
- `NewSecrets()`: the call secret (`trs_`) and the callback secret
  (`tcs_`), each 64 hex characters after its prefix; the whole text is the
  HMAC key.
- `Ended(outcome, why)`: a record's status from how its row ended.
  `Mask(message, fields)`: each field's value as its column's reference,
  found as it is, with its spaces run together, escaped as a quote
  escapes it, and cut short with "…" at the driver's widths.
- `Read(body)`: `{"records": [...]}` or one record bare, at most 100, each
  `{id, fields, context}`: an id (theirs, unique per trigger, at most 128
  bytes), its fields by column, and a context of at most 1 KB, theirs,
  echoed in callbacks and never given to a run. `Check(records, columns)`:
  each gives every column of the workflow's rows input and no other,
  naming the columns, never a value.
- `Retry(n)`: the wait after a callback's attempt `n` failed: 15 s, 1, 2,
  5, 10, 15, 25 minutes; given up after the eighth.
- `CallbackAddress(raw, allowPrivate)` and `Private(ip)`: callbacks go to
  public https; http and private addresses (loopback, private, link-local,
  carrier-grade NAT, NAT64, a cloud's host service) only on a development
  box.
- `Playable(id, workflow)`: why a workflow cannot be a trigger's (an input
  with no default but its rows); `Unplayable(workflow, record)`: why it
  cannot play a record as a row, the record's values masked.
- `Dispatcher` (`NewDispatcher(store, console, log, now)`): `Run(ctx)`
  plays and calls back every 5 s (`Every`) until `ctx` ends, in two loops;
  `Play(ctx)` and `CallBack(ctx)` are one turn of each. It asks the
  Console that runs it only what that alone knows, `Console`: `Running`
  (the computers a session plays on), `Recording(computer)`,
  `Workflow(id)`, `Start(Start)` (a session with its rows), `Played(id)`
  (how a session went: ended, its outcome and reason, each row's end, and
  whether it is unsure how the rest went), `Post` (a callback's body,
  time and signature to its address) and `Audit`. `Start` answers
  `ErrNotNow` for a computer busy or not reached, `ErrGone` for one
  removed; any other error is a refusal for good.

**Console** (`internal/console/triggers.go`: the routes, the client
callbacks go out on, and `dispatching`, its `triggers.Console`):

| Route | Does |
|---|---|
| `POST /api/workflows/{id}/triggers` | Makes one: `{"name", "computer", "more_computers", "agent", "callback_url", "schedule"}` (`agent` `""` plays as recorded; `more_computers` are its other computers, each known to the Console and named once, and none whose last health check says it runs another system than the workflow's: its records then play on whichever of them all is free); the workflow must have no input without a default but its rows, as a record gives only a row. A workflow with a rows input needs `callback_url`, and `schedule` is its choice; one with none needs `schedule` and no `callback_url`, as it has no records. A time before the trigger was made is not played. `201` with `secret` and `callback_secret`, shown this once, and its `schedule` and `next_at`. Audited `trigger.create` |
| `GET /api/workflows/{id}/triggers` | The workflow's triggers, never a secret, each with its `call_path` and its newest records counted by status |
| `POST /api/triggers/{id}/rotate` | Both secrets made anew, the old ones refused from then, with no time of grace: a call signed with the old secret is `401`, and every callback sent after it, a retry of one due before among them, is signed with the new callback secret. Only the secrets change, so a change of its computers made at the same time stays. Audited `trigger.rotate` |
| `PUT /api/triggers/{id}/computers` | The computers it plays on: `{"computer", "more_computers"}`, checked as when it is made; records still queued go to them, those playing end where they play. Only its computers change, so a rotate made at the same time stays. `200` with the trigger, no secret; `400` for a revoked trigger. Audited `trigger.change` |
| `POST /api/triggers/{id}/revoke` | For good (a change saved after it leaves it revoked): it takes no call, calls nothing back, and its queued records fail, never played; one a session took meanwhile plays, and ends as its row does. A call that raced it keeps no record (`403`), or its records fail at the dispatcher's next tick. Audited `trigger.revoke` |
| `GET /api/triggers/{id}/records` | Its newest 50 records, never a field |
| `POST /hooks/triggers/{id}` | Their call, with no Console token: `X-Trigger-Timestamp` and `X-Trigger-Signature`. `401` for a signature that does not match or a time too far off, `403` revoked, `400` for a body or fields the workflow cannot take: its columns, and each record bound as a row, as a cell that reads as a reference would not be (named by the record, its values masked). Audited `trigger.call` with the record ids and never a field, before the records are kept; a refused call is audited once a minute for its trigger, saying how many more were refused since, as anyone may send one; `202` with each record `queued` (a record that ended not done, sent again, among them) or `duplicate` |
| `GET /hooks/triggers/{id}/records/{record}` | One record, signed the same way over its path, as it has no body, so a signature overheard reads no other record; a read changes nothing, so it may be sent again signed alike |

**The dispatcher** (`triggers.Dispatcher`, started with the Console), every 5 s:

0. For each trigger not revoked with a schedule, whose workflow takes no
   rows, whose computer runs no session and records nothing, and whose
   last time is after the one it last played at: the time is claimed
   (when it last fired moved from the time read to this one, only while
   it is still that), then a session of the workflow with no rows
   starts. Of a trigger's several free computers only the first plays a
   time, and a claim that fails starts nothing, so a time plays once. A
   time missed while the Console was down plays once it is back, only
   the last of those missed; a computer busy or not reached gives the
   time back for another, or the next tick; a workflow that cannot
   start, or a computer that refuses it for good, is audited and its
   time counted as played.
1. For each trigger not revoked, and each of its computers that runs no
   session and records nothing (`startOn`): a session with its oldest
   queued records as rows, so a trigger with several computers plays on
   each that is free at once, the records one takes not waiting for
   another that is busy (at
   most 100; with a schedule, only those that came before its last
   time), as recorded or with its agent, the same start as New run's
   (`parts.start`). The records are marked `running` under the session's
   id before it starts, each only while it is still queued, so a Console
   stopped halfway never plays them twice (a record whose session the
   Console never kept is queued again) and one a revoke failed meanwhile
   stays failed. Audited `trigger.run`. A computer with no access token,
   or whose token does not open (its row changed in the database), is
   sent no record: its records wait, as for a busy one. A record the
   workflow can no longer take (its columns changed) fails on its own; a
   trigger whose workflow or agent was removed, or whose workflow no
   longer reads (the rules changed since it was saved), or whose only
   computer was removed, fails its records, and so does a computer that
   refuses the session for good (a
   `400`, `401`, `413` or `500` from its Comm Head: asked again, it would
   refuse again); a computer busy or not reached (a gateway's `503`
   among them), or one removed while another of the trigger's is not
   known to be, is left for a minute, its records queued again for
   whichever is free next, each only while it is still running, and
   failed instead when its trigger was revoked meanwhile. A computer
   removed is asked no more; once every computer of a trigger is, its
   records fail, called back. A gateway's `502` or `504` is an answer
   lost on the way, which may hide a session Comm Head took: the
   session is followed as started, never sent again. What goes wrong
   with one trigger holds up no other: it is logged once every trigger
   has had its turn. A revoked trigger's queued records, as a call that
   raced its revoke may leave, fail at each tick.
2. Each running record whose session has ended ends as its row did:
   `done`, `failed` with why, `skipped` by a person, or `needs_person`
   with the question only a person can answer (the calling system sends
   the record again, corrected, by its id; the Console does not answer a
   trigger's rows itself, so a record never plays twice from two places); a row the session never
   reached fails with the session's reason, unless the session ended
   needing a person, or the session began the row (a step started in it)
   and never ended it, as when Comm Head stopped in the middle, or the
   Console ended it itself after its computer
   started it and never said how it ended (the computer removed, not
   reached, or with no record of it): such a row may have been done, so
   it ends `needs_person`, never `failed`, which a caller would send
   again. Its fields are dropped,
   and each of their values in the message is put as its column's
   reference, as a callback never carries a field.
3. Each callback due is sent, in a loop of its own beside the one that
   plays 1 and 2, each trigger's in its own goroutine, which the loop
   does not wait for: a trigger whose send is still under way is skipped
   at the next turn, and every other's sent, so a caller slow to answer,
   or not answering, holds up only its own callbacks, and no session (the
   callbacks due are taken up to a hundred for each trigger, so its
   backlog hides no other's): `{trigger,
   workflow, record, status, message, session, at, context}`, signed with
   the callback secret the same way; a 2xx is heard, anything else tried
   again as `Retry` says, the trigger's other callbacks left for the next
   tick. Each attempt is audited `trigger.callback`. What a callback
   changes is kept only while its record still has the status it called
   back, so a record sent again meanwhile stays queued.

## Data

`triggers` and `trigger_records` in the store (the store note). Both
secrets, and a record's fields until it ends, are sealed with
`CONSOLE_KEY`, each bound to its trigger, and the fields to their record,
so one copied to another row does not open.

## Decisions

- **They push, signed; we call back, signed** (ADR 0013): their records
  stay in their database, they keep an outbox and send again, and a
  repeat of a record's id is a duplicate, never a second run, unless the
  record ended not done (`failed`, `needs_person`, `skipped`): its id sent
  again queues it again, at the end, with the fields sent, so a caller
  tries once more or sends it corrected. A record keeps one play: sent
  again before its last end was called back, that end is not called back,
  as the caller sending it again knows it ended.
- **A record's fields leave the store when it ends**, and never reach a
  log, the audit log or a callback.
- **No new run after a failed one**: a row the session never reached
  fails and is called back, rather than queued again, so a session that
  fails at its start does not start again forever.
- **Failed means not done, for sure.** A caller sends a failed record
  again, so a record ends `failed` only when its row did, or when the
  session never reached it and its computer said so. Where the Console
  cannot know (it ended the session itself) the record ends
  `needs_person`.
- **A call is kept once.** Its signature is remembered, once its records
  are kept, for as long as its time could be taken. The same signed call
  sent again, as one overheard would be, answers each record as a
  duplicate and queues none again, though one ended not done meanwhile:
  that takes the caller's own call, signed afresh. A call that failed
  before its records were kept may be sent again as it was signed.
- **The decisions are the core package's, the wiring the Console's.**
  `triggers.Dispatcher` decides what plays where, what a refusal means
  and when a callback is tried again; `internal/console/triggers.go`
  turns HTTP into calls on it and answers `triggers.Console` from the
  Console's sessions, recordings and store.

## Tests

- **`internal/triggers`**: a signature taken and refused (another secret,
  a changed body, a time too far off, no header), and taken once; records
  read and checked, a column missing and one unknown named without a
  value; the retry waits; callback addresses; a signature remembered only
  once its call is kept. The dispatcher, against the
  store in memory and a pretend Console: records a revoke failed
  meanwhile never played; a row a session left unsaid ending
  `needs_person`; one trigger's caller down holding up no other's
  callback; a revoked trigger's record that never played failing rather
  than queued again.
- **The store**: a trigger kept and changed; records added once each, the
  queued ones oldest first with their fields, the running ones, a
  callback due until it is sent, the due ones taken per trigger, a record
  kept only while its status is as read; in memory and on Postgres.
- **The Console**: a trigger made, listed without its secrets, rotated,
  its computers changed, revoked, and the addresses, computers (unknown,
  named twice, of another system) and workflows refused; a signed
  call queuing a record once, refused unsigned, too old, with an unknown
  field or to a revoked trigger, a record read back signed; the
  dispatcher starting a session with the record as its row, ending it as
  its row did once the session ended, and calling it back signed, again
  after a failed attempt; the same signed call sent again answered as
  duplicates, queuing none again; no record sent to a computer with no
  token; a trigger whose workflow no longer reads failing its records and
  holding up no other; a row in progress when Comm Head stopped not
  failed; a
  computer refusing a session for good failing its records, or its
  scheduled time, asked once; a row of a session the Console ended itself
  not failed; a callback connecting to no private address and following
  no redirect; the audit log keeping a trigger made as done to it; a
  gateway's 503 leaving the records queued, its 502 and 504 followed as a
  session started, sent once; a call that raced a revoke leaving no
  record queued; a change of computers during a rotate keeping the new
  secrets; a call retried as signed after a 500 taken. The dispatcher
  also: a scheduled time played once on a pool, its claim failed at
  first; a time a busy computer gave back played on another; a revoked
  trigger's queued records failed at the next tick; a pool all removed
  failing its records; a slow caller holding up no other's callback; a
  never-kept session's records queued again.

## Weak spots

- **A record is received on the Console's clock**, which its schedule is
  read on: a record that came just before a time plays at it, whatever
  the database's clock says.
- **Removed computers are remembered in the dispatcher's memory**: after
  a restart each is asked once more, and found removed again.
- **The signatures kept are remembered in the Console's memory**: a
  restart forgets them, and a call kept in the five minutes before it may
  be taken once more: a record that ended not done meanwhile is then
  queued again.
- **A row in progress is told by its steps**: a row the session began,
  a step started in it, and never ended ends `needs_person`; a row it
  ended, or never began, ends as it did or fails.
- **A schedule plays to the minute of its dispatcher's tick**, 5 s late at
  most, on the Console's clock; a time missed while the Console was down
  plays late, once.
- **A record ends when its session ends**, not as its row ends, so a long
  session calls back its first records only at its end.
- **Many computers, one queue** is a trigger's own computers: its
  records go to whichever is free, a hundred at most to each session.
  Not built: several sessions on one host, each Windows session a
  computer of its own; a priority, a deadline or an expiry on a record;
  setting a record aside after it failed a number of times; and a lock
  per record across triggers.
- **A failed row's restart opens a new browser tab** each time (the
  runner note), so a long run with many failures leaves tabs behind.
- **Only the open steps before the rows restart a row**: an app that is
  running already is only brought to the front, so a Java form is not
  reset by it.
