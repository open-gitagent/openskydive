# Sessions on Comm Head

A session is one run of an agent on a computer: a workflow played for its
rows, or an instruction. This module is how Comm Head takes a session from
the Console, keeps its events, streams them, stops it, passes a person's
answers to it, and forgets it once the Console has saved its events. What
a session plays, the runner, is its own module.

```
 Console ──POST /v1/sessions──▶ Comm Head ── sessions.Computer ── a Player plays it
         ◀─GET …/events (SSE)──            └ Log: one file per session, an event per line
```

## Interface

**To the Console** (Comm Head's routes, as the protocol defines them):

| Route | Does |
|---|---|
| `POST /v1/sessions` | Takes a session: `201` when it starts now, `200` for one this computer already has (never started twice), `409` while another runs, `400` for one that breaks the protocol's rules, saying which, `413` over the size limit |
| `GET /v1/sessions/{id}/events` | The session's events as Server-Sent Events: those after `Last-Event-ID` (or `?after=`), then each new one as it is written, until the session has ended and its last event is sent. A keepalive every 15 seconds while nothing happens |
| `POST /v1/sessions/{id}/stop` | Stops it; answers `204` once it has ended |
| `POST /v1/sessions/{id}/answer` | A person's answer to an approval it waits on; `404` when none with that id waits |
| `POST /v1/sessions/{id}/steer` | A person steers the running session (`protocol.Steer`, as `Steer` below takes it): `204`; `400` for a way the session does not take; `409` once it has ended, for a message or a stop no agent listens to, or for a clip said to an agent that reads typed words alone (`ErrNoClips`); `404` for a session this computer does not have |
| `DELETE /v1/sessions/{id}` | The Console has saved every event: the session is forgotten and its file deleted. `409` while it runs |

Errors are `{"error": "..."}`. Comm Head keeps the files in
`COMMHEAD_SESSIONS`, by default `commhead/sessions` in the user's cache
folder.

**Inside: `internal/sessions`** (core, no HTTP):

- `Open(dir, play, log)`: the sessions of this computer, their files in
  `dir`; what goes wrong with one file is written to `log`.
- `Computer`: `Start(session)`, `Log(id)`, `Stop(id)`, `Answer(id, approval)`,
  `Steer(id, steer)` (`pause`, `resume`, `step`, which resumes and
  pauses again before the step after, `skip_row` with its row, a
  `message` for the agent, written as `person_message`, or, in a chat
  alone, `stop_task`; a chat takes a message and `stop_task` only;
  `ErrEnded` once the session has ended, `ErrNoAgent` for a message or a
  stop no agent listens to),
  `WhileIdle(change)` (runs `change` while no session runs, holding off a
  new one until it returns; `ErrBusy` while one runs: the computer's
  settings change so),
  `Remove(id)`, `Close()`.
- `Player`, what plays a session: `func(ctx, s) (outcome, why)`. `s` is a
  `Session`: `s.Sent`, the session as the Console sent it; it writes
  through `s.Emit(event)`, and asks a person through
  `s.Ask(ctx, id, question)`, which writes `approval_asked` and
  `approval_answered` itself; `s.Waited()` is how long it has waited for
  those answers in all, a wait going on among it, two at once counted
  once, which a chat's agent leaves out of its task's time. Before each step it asks
  `s.Before(ctx, step)`, which waits while the session is paused, as a
  person paused it, as the step is one of the session's `pause_at` (the
  first time it comes to it only, not again for each row), or
  as the person asked for the step before it alone, writing
  `session_paused` with the step and `session_resumed`, and gives once
  the row the person asked to leave. `s.Listen(scrub)` says an agent takes its steps: only then
  does it take a message, its sealed values hidden by `scrub` before it is
  written; `s.Told()` gives, once each, what a person told the agent since
  it last asked; `s.Next(ctx)` waits until a person tells it something and
  gives that, as a chat's agent asks between its turns; `s.StopAsked()`
  says, once, that a person stopped the chat's task, a stop asked while
  the agent waited being dropped as `Next` gives the next task.
- `Log`: `Append`, `After(id)`, `Wait(ctx, id)`, `Ended()`.

- **The talk key**: `Computer.TalkKey(start)` writes a `talk_key` event
  into the running session an agent listens in, for the page that holds
  the microphone, and does nothing when there is none.
- **Speech as sound**: `TakeClips()` says the session's agent takes a
  person's speech as sound, and `Clips()` gives it the clips said since
  it last asked, once each. A clip's place among the person's words
  (`Told`) is held by a note, and its event says only that the person
  spoke: the session never reads a clip.

## Invariants

- **Every event is on disk before anything it records happens**: a line of
  JSON each, written after the last whole one and synced. A session's
  events are numbered from 1. An event the disk takes only part of, or
  cannot sync, is refused and taken back, so the file holds whole events
  alone and the next event gets its id.
- **A session's first event is `session_started`**, naming its agent's
  version and its workflow's id and version, **and its last
  `session_ended`**, with how it ended and why. Nothing is added after it.
- **One session at a time on a computer**, which has one desktop. The same
  session sent again is never started twice.
- **A stopped session ends `stopped`**, whatever its player says. One
  running when Comm Head closes ends `failed`, saying Comm Head stopped
  while it ran, as one cut short by a crash does.
- **A session always ends, and its readers are told**: when its
  `session_ended` cannot be written (the disk is full, or its reason is
  over the size of an event), the failure is logged and the session ends
  with a `session_ended` that says so in place of its reason, with its
  outcome: written if the disk takes that one, or else kept in memory and
  given to readers as the last event, so the Console, which waits for
  that event, ends the session too. A restart finds a session whose end
  was only in memory cut short, and writes its end then.
- **An ended session keeps only its events**: what the Console sent, its
  rows' sealed values among them, is let go as the session ends, and its
  file is closed; a reader opens the file for as long as it reads.
- **A reader reads only whole lines**: `After` reads the events after an
  id alone, up to the last line written whole, as where each line ends is
  kept as it is written.
- **A session id is lower-case letters, digits, `-` and `_`, at most 64**:
  the protocol refuses any other, since it names the session's file, and
  `S1` and `s1` would name one file on Windows and macOS.
- **Across a restart of Comm Head**, an ended session is served until the
  Console confirms it; one cut short ends `failed`, saying Comm Head
  stopped while it ran, its half-written last line dropped; a file over a
  week old is deleted; a file that cannot be read is logged and left out,
  rather than stop Comm Head, and deleted once a week old.
- **The week holds while Comm Head runs too**: each new session sweeps
  the files over a week old as a start does, and forgets their sessions,
  so a Comm Head that runs for months keeps no more than one restarted.

## Decided in the design check

- **Events in a file per session, numbered from 1**, as the protocol
  decided; `internal/sessions` holds them, not Comm Head's handlers, which
  only translate HTTP.
- **What a session plays is passed in** (`Player`), so the sessions are
  tested with a pretend player, and the runner plugs in without either
  knowing the other.
- **Approvals wait in memory**: a session's player asks, and the answer
  comes on `POST …/answer`. A Comm Head that restarts loses a question, and
  the session it belonged to ends failed.

## Where the code is

| File | Holds |
|---|---|
| `internal/sessions/log.go` | The package's doc; `Log`: the event file, appending, reading after an id, waiting, dropping a half-written line |
| `internal/sessions/sessions.go` | `Computer`, `Session`, `Player`: starting, playing out, stopping, answering, removing, reopening after a restart, closing |
| `internal/commhead/sessions.go` | The handlers of `/v1/sessions`, the event stream |
| `internal/commhead/play.go` | What a session plays: the runner, with the guard in front of the driver; or a chat with the session's agent, which writes what the agent did after each task as an `agent_did` event of no step, for a person to save the chat as a workflow (the gitagent and recording notes) |

## Tests

- **`internal/sessions`**: events in order from 1, first and last, and
  those after an id; one at a time and never twice; a stop ends stopped,
  and closing ends the session running failed; a session whose last event
  cannot be written ends all the same, with a `session_ended` saying so;
  on a full disk (a file size limit stands in for one, on macOS and
  Linux) an event taken back, the next given its id, the end given from
  memory and the file read whole after a restart; an answer reaches its
  approval; removal only once ended; a restart serving ended sessions,
  closing one cut short, deleting an old one and leaving out a broken
  one; old files deleted as a new session starts; a person
  steering the running session, a message waiting for the agent, `Next`
  giving what was told while it waits or before it asked, and a chat
  taking messages and a stop of its task, read once and dropped when
  asked while the agent waited, and a workflow's session refusing that
  stop.
- **The routes**, through `net/http/httptest`, with a pretend player: a
  session taken and its stream, resumed after an event id; taken once and
  alone; refused for a bad id; stopped, answered, forgotten.

## Weak spots

- **An approval asked before Comm Head restarts is lost**; its session ends
  failed.
- **An end the disk refused is in memory only**: Comm Head restarted
  before the Console read it writes the session cut short, failed,
  whatever its player had said.
- **The full disk is tested with a file size limit**, which Windows has
  not: there the same code runs untested for that case.
- **One session at a time**: a multi-session AVD, where several people
  each have a desktop, needs a session per desktop, still to come.
