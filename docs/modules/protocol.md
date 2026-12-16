# Protocol

The wire between the Console and Comm Head: what the Console sends to start a
session, the events Comm Head sends back, and a person's approval. One
package, `internal/protocol`, that both sides import. It holds the types,
their encoding and their checks; no HTTP.

## Interface

**Session**: the body of `POST /v1/sessions`.

| Field | Means |
|---|---|
| `version` | The protocol version, `3`. Version 2 added fields an older Comm Head refuses (`agent.harness`, `answers`, `from`, `pause_at`), and version 3 `permission_mode`, so each side says the other needs updating rather than failing on a field |
| `id` | The session's id, chosen by the Console. A second request with the same id does not start the session twice |
| `agent` | The agent: its `model`, as `connector:name` (`openai:gpt-5.5`), its name and version, its definition's files (path → content), and `harness`, what runs it (`gitagent`, the default and `""` too, `own` for Comm Head's own loop, ADR 0015, or `live` for that loop over one open connection to a real-time model, ADR 0019); empty for a workflow played as recorded |
| `workflow` | The workflow to play: its `id`, its saved `version`, and its `file`: the text of its YAML file, exactly as saved |
| `instruction` | For a session with no workflow, a chat: its first task in words; left out, the agent waits for the person's first message. Never with `workflow` |
| `inputs` | The workflow's input values, by name: a text or a sealed value |
| `rows` | The rows to play the workflow for, each a map of column to value |
| `answers` | A person's answers to the questions these rows stopped at in an earlier session, one for each row by its place, `""` for none; the agent reads a row's answer with each of that row's steps it is given |
| `permissions` | Narrows the agent's permissions for this session; never widens them |
| `from` | For trying a workflow out: the id of the step the session starts at, the steps before it left out; left out, its first |
| `pause_at` | For trying a workflow out: the ids of the steps the session pauses before, the first time it comes to each (a step of the rows, before the first row's only), as if a person had paused it there |
| `permission_mode` | A chat's alone: how its agent's actions that may send, submit, save or close go: `ask` (the default, and left out too), each waits for a person's approval; `auto`, each goes without asking. Never with `workflow` |
| `watch` | A chat's, in the live harness or Comm Head's own loop: `true` has Comm Head give the agent's model a picture of the screen before each of its answers, when the screen has changed. Left out, the model sees the screen only through its tools. Refused for a workflow's session and for gitagent, which runs its own loop |

No secret travels with a session, not even its name: the workflow names
the secrets it needs (`⟪ebs-password⟫`), and Comm Head reads them from its
vault (`docs/modules/vault.md`).

**Target check**: the body of `POST /v1/targets` is a `version`, a
`workflow`, and the `inputs` and `rows` a session of it would be given;
its answer is `{"steps": [...]}`, one entry for each step that names a
target: the `step`'s id, a `state` (`one`, `several`, `none`, `no_window`
or `unknown`), and, unless it is `one`, why in `text`.

**Event**: one entry of `GET /v1/sessions/{id}/events` (Server-Sent Events).
Each has an `id`, a time `at`, a `kind`, and the fields of its kind:

| Kind | When |
|---|---|
| `session_started` | Comm Head took the session; names the agent's version and the workflow's id and version, so the record says what the session played |
| `step_started`, `step_done`, `step_failed` | A step of a workflow, for one row; a `step_done` whose `text` starts "found by its " (`FoundBy`) and one of `id`, `label`, `placeholder`, `text`, `neighbours` (the Way words) says the runner found the step's element that other way, its name having found none or several; a step that failed itself, not through a step inside it, carries `seen`: what the front window showed then, an element a line, at most 80, each value the guard holds as its reference |
| `tool_call`, `tool_result` | A call to the driver; the call carries the guard's decision, `allow` or `refuse` |
| `approval_asked`, `approval_answered` | A person must approve an action; their `approve` or `refuse` |
| `step_handed` | A step the runner could not take, handed to the agent; `text` says why |
| `agent_did` | What the agent did for a step it took over, once the runner has checked the step, or, with no `step` or `row`, for a person's task in a chat, once the task has ended: `did`, its actions in order, each as a recording's `captured` (kind, target, value), sealed values as their references; for a person to make a workflow's |
| `message` | What the agent said |
| `session_paused`, `session_resumed` | A person paused the session, or it came to a step of its `pause_at`, and it stopped before its next step, named in `step`; and a person resumed it |
| `person_message` | What a person told the session's agent; `text`. In a chat, the instruction, when there is one, is the first, and each after is the agent's next task |
| `agent_waiting` | A chat's agent is done with its turn and waits for the person |
| `talk_key` | The person at the computer pressed its talk key: `text` is `start` when two taps ask the page that holds the microphone to listen, `stop` when the next press ends it |
| `task_stopped` | A person's stop of a chat's task took effect: the agent's next action, `tool`, was not made, and its turn ends |
| `usage` | What one turn of the agent used of its model: `usage` holds `input_tokens`, `output_tokens`, `requests` and, when the agent's harness knows the model's price, `cost_usd` |
| `row_done` | A row finished: `done`, `failed`, `stopped`, `skipped` (a person left it) or `needs_person` |
| `session_ended` | The session finished, with the same outcomes and the reason |
| `captured` | A recording's action: `captured` holds it in the runner's terms (`Captured`: its kind (`click`, `set`, `choose`, `press`, `copy`, or a mark made on an element: `check`, `wait`, `only_when`, `hover`, the pointer resting on an element, or the browser's own: `navigate`, a page reached through its bar, a bookmark, back or forward, its address in `value`; `new_tab`; `switch_tab`, the tab's title as the target's window and its address in `value`), target, how many elements the target matched and, in a row, how many rows showed each of its texts (`row_counts`), its value, `protected` for a password field (no value), a click's `button` and `count`, `typed` for a set the page took key by key, `appended` for a set whose value is what was typed at the end of a rich editor, to be typed there, the target's `nth` among elements alike when it matched several, `launcher` for a click in the system's launcher, `submits` for a click the driver judges may submit, and, in a browser, its page's address without query or fragment) |
| `recording_ended` | The recording stopped |

**Approval**: the body of `POST /v1/sessions/{id}/answer`: the approval's id
(from its `approval_asked` event), `approve` or `refuse`, and any text.

**Vault settings**: how a computer's Comm Head reaches its vault, as the
Console keeps them, nothing secret: `{"kind", "address", "region",
"tenant_id", "client_id", "sign_in"}`. `VaultSettings.Check` is the one rule
both sides use: `azure` needs an address `AzureVaultAddress` takes
(`https://<name>.vault.azure.net`) and, with `sign_in` `key`, the tenant and
client ids; `aws` a region `CheckAWSRegion` takes; `sign_in` is `identity`
or `key`. `DecodeVaultSettings` reads them strictly: a field for a key is
refused; `{"kind": ""}` alone is no vault. `PUT /v1/vault` takes them: Comm
Head opens that vault at once and answers it as its health shows it (`400`
for settings that cannot work there, as a key sign-in with no key set on
the computer; `500` when it cannot keep them).

**Settings**: how a computer works for its sessions, kept by its Comm Head
alone: `{"screenshots": "on" | "off"}`, whether a session's agent may take
a screenshot, which then reaches its model (off, none is taken for it: it
reads the screen as text; a person watching the screen live still sees
it). `Settings.Check` is the one rule both sides use; `DecodeSettings`
reads them strictly, every setting given; until the Console sends any, a
computer has `DefaultSettings` (screenshots on). `PUT /v1/settings` takes
them between sessions, and health shows `screenshots` (left out by a Comm
Head too old to have it), which is where the Console reads them.

**Steer**: the body of `POST /v1/sessions/{id}/steer`: `{"action", "row",
"text", "clip"}`. A `message` holds its words in `text`, or in their place
a `clip` of a person saying them: one channel of 16-bit samples, 24,000 a
second, the low byte first, in base64, at most thirty seconds
(`MaxSteerClip`); only a live agent takes a clip. The action is one of `pause` (the session stops before its next
step), `resume`, `step` (a resume that pauses again before the step
after, so one step plays), `skip_row` with the `row` it leaves (which, if still
playing, ends `skipped` before its next step; a skip that comes as that row
ends never leaves the next), or `message` with its words in `text` (at most
2,000 characters; written as a `person_message` event, its sealed values
hidden, and read by the agent before its next tool call is made), or, in a chat,
`stop_task`, which stops the task its agent works on at its next action,
the chat staying open; read strictly, as an approval: no other action
takes a row or words. A chat takes a message and `stop_task` alone; a
workflow's session refuses `stop_task`, as its Stop ends it. `204`;
`400` for another action or field, `404` for no such session, `409` once
it has ended, or for a message or a stop to a session no agent listens
to.

**Stop**: `POST /v1/sessions/{id}/stop`, no body.

**Saved**: `DELETE /v1/sessions/{id}`, once the Console has saved every event
of an ended session; Comm Head deletes its file.

**Health**: `GET /v1/health`: Comm Head's build version, the protocol versions
it speaks, the system (`windows`, `darwin`, `linux`), the state of the driver
and gitagent (`running`, `starting`, `stopped`; gitagent's `""` when it is not
installed), and, while the driver is not
running, why it last stopped (`driver_error`); and the computer's vault
(`vault`: its `kind`, `address` and `sign_in`, never a credential), left out
when it has none. Its kind is `azure`, `aws`, or `env` for the development
vault Comm Head takes from its own settings on a developer's computer
(sign-in `none`), which the Console's vault settings can never name.
`browsers` names each browser whose extension is connected to the driver
(`chrome`, `edge`, `firefox`), left out when none is: pages are then read
through accessibility.

**Vault test**: `POST /v1/vault/test`: whether Comm Head signs in to its
vault and may read from it (`connected`), and when not, why (`problem`).

**SameValue**: how a value read from the screen is judged against the value
wanted, shared by the driver (its sets and expect checks) and the runner
(its checks), so a check one passes the other passes too: each run of
spaces and line breaks counts as one space, and none at either end. A field
that reads a line break as `"\r"` or `"\r\n"` still holds lines given with
`"\n"`.

## Invariants

- Comm Head refuses a session whose `version` it does not speak, naming the
  version it speaks, before it looks at any other field.
- A session has an id, and a workflow or none. One with none is a chat,
  which needs an agent's model and may give its first task as its
  instruction; one with a workflow gives no instruction, and may come with
  no agent, to play as recorded. Rows and inputs need a workflow. A workflow has an id, a
  saved version of 1 or more, and a file that is not blank.
- A session's id is 1 to 64 lower-case letters, digits, `-` and `_`: Comm
  Head names the session's event file after it, so an id such as `../x` is
  refused, and so is `S1`, which names the same file as `s1` on Windows and
  macOS.
- An agent's model, when given, is a connector and a name, `connector:name`
  (`SplitModel`, `PlainModel`): the connector 1 to 32 lower-case letters
  and digits, the name 1 to 128 letters, digits, `-`, `_`, `.` and `/`.
  gitagent is given it as it is, and reads a model's `@...` as the address
  to send the request to with the model's key, so `openai:x@https://h/v1`
  would send the key to `h`. The Console refuses such a model when an
  agent is saved; Comm Head refuses it in a session too.
- An agent file's path stays inside the agent's folder, by one rule on every
  system: relative and slash-separated, no `.` or `..`, no backslash or colon,
  none of the characters or device names (`con`, `nul`, `com1`…) Windows
  refuses, no name ending in a dot or a space. Comm Head writes the files to
  disk, so a path that climbed out would write anywhere; and a Console on any
  system refuses exactly what a Comm Head on any other refuses.
- An approval names its id and decides `approve` or `refuse`, nothing else.
- What the Console sends is read strictly: a field Comm Head does not know, a
  field in other capitals, or a field given twice is refused, never ignored,
  matched or taken as its last value. So adding a field to what the Console
  sends is a new version: an older Comm Head would refuse the field, where
  it should say it needs updating.
- The Console sends a session only to a Comm Head whose health says it speaks
  the session's version (`Health.Speaks`); otherwise it reports that the
  computer needs updating.
- Event ids rise within a session. A reader that asks for the events after an
  id (`Last-Event-ID`, or `?after=`) gets each later event once, in order.
- An event's kind is lower-case letters and `_`, and its JSON is at most
  1 MiB; `WriteEvent` refuses any other, writing nothing of it.
- The Console keeps an event of a kind it does not know, with its exact JSON;
  even one it cannot decode in full comes back with its id and kind. So Comm
  Head can add kinds without breaking an older Console. Changing a field of a
  kind is a new version.
- `Hidden`, `⟪hidden⟫`, stands in a captured action and its evidence for a
  value that looked like a secret. It is no reference to a value: nothing
  is typed, found or checked by a text that holds it.
- An event never holds a sealed value or a secret's value (only `⟪name⟫`), nor
  a screenshot unless the session's permissions allow it, and text shaped like
  a credential is masked before an event is written. The guard does all three
  on Comm Head; this package only carries what it is given.

## Where events are kept

Comm Head appends each event to a file for its session on the computer
before it acts, so the record exists even when the Console cannot be
reached, and survives a Comm Head crash. The file is short-lived: Comm Head
deletes it once the session has ended and the Console has confirmed it saved
every event. The Console's Postgres is the store; the file only bridges gaps.
Kept in memory alone, events would be lost with a Comm Head crash, and the
record could not come before the action.

## Decided in the design check

- **Event ids are sequence numbers**, from 1 in each session. They read and
  test plainly and do not depend on the file's bytes; a session's file is
  small, so finding the events after an id by reading it is cheap. (The old
  harness used byte offsets.)
- **The Console confirms with `DELETE /v1/sessions/{id}`** once it has saved
  `session_ended`; Comm Head then deletes the file. A file nobody confirms is
  deleted seven days after its session ended.
- **The workflow's file travels as its text**, the YAML exactly as it was
  saved, beside the workflow's id and version, the way the agent's files do.
  What was reviewed is what plays, the Console converts nothing, and
  `protocol` needs no YAML: the runner parses the file.
- **One event type** with the fields of every kind, those a kind does not use
  left out. The Console stores each event's exact bytes and decodes them only
  to show them, so a kind it does not know loses nothing.
- **What the Console sends is strict, what Comm Head sends lenient.** Comm
  Head refuses a session or an approval with a field it does not know: a
  field it ignored could be a limit it fails to apply. The Console accepts
  events and health with kinds and fields it does not know, so a newer Comm
  Head never breaks an older Console.
- **The strict reading uses `encoding/json/v2`**, which refuses a field given
  twice or in other capitals; `encoding/json` would keep the last value and
  match any capitals, so `"decision":"refuse","decision":"approve"` read as
  an approval. It is standard library from Go 1.27, so `go.mod` asks for Go
  1.27. Everything else, the lenient reading and all writing, uses
  `encoding/json`, whose `omitempty` leaves out a zero row as the events
  need.

## Where the code is

`internal/protocol/`:

| File | Holds |
|---|---|
| `protocol.go` | The package's doc; `Version`; the size limits (`MaxSession`, `MaxApproval`, `MaxEvent`) and `ErrTooLarge`; `readBody` and `decodeStrict`, how Comm Head reads what the Console sends |
| `protocol_test.go` | `assertRoundTrip`, which every example's test uses |
| `session.go` | `Session`, `Agent`, `Workflow`; `DecodeSession` (the version first, then the strict reading) and `check`, the payload's rules; `insideFolder`, the agent-file path rule |
| `session_test.go`, `testdata/session.json` | The example's round trip; one case per rule broken; the path rule; a field given twice |
| `targets.go`, `targets_test.go` | The target check: `TargetCheck` (a workflow with a session's inputs and rows) and `DecodeTargetCheck`, read as a session is; `TargetFound`, `TargetsFound` and the states a target is found in (`one`, `several`, `none`, `no_window`, `unknown`) |
| `approval.go` | `Approval`; `DecodeApproval` and `check`, its rules |
| `approval_test.go`, `testdata/approval.json` | The example's round trip; one case per rule broken, a decision given twice or in other capitals among them; an oversized approval |
| `event.go` | `Event`; the kinds, decisions and outcomes; `WriteEvent`, `WriteKeepalive`; `EventReader`, which reads a stream back, keeping each event's exact JSON and what it does not know |
| `event_test.go`, `testdata/events.jsonl` | Every example event through a stream and back; an event of exactly 1 MiB; an oversized event and a broken kind refused; a newer event kept, even one that will not decode in full; an event cut off dropped |
| `health.go` | `Health` and the program states; `Speaks`, whether a Comm Head speaks a version |
| `health_test.go`, `testdata/health.json` | The example's round trip; a reply from a newer Comm Head read, and only shared versions spoken |
| `vault.go` | `Vault`, the vault as health shows it, and the ways of signing in; `VaultTest` |
| `settings.go` | `Settings`, a computer's settings, `DefaultSettings` and `DecodeSettings` |
| `settings_test.go` | Screenshots on and off taken; another word, an unknown field and a body that is no settings refused |
| `vault_test.go`, `testdata/vault-test.json` | The example's round trip |

## Tests

At one seam: encoding and decoding each message, from example files in
`testdata/`. Every example decodes and encodes back unchanged; a message that
breaks a rule is refused with the rule it breaks; an event stream is written
and read back.

## Weak spots, and how each is handled

- **Event kinds will grow** with the runner, the guard and recording. Handled
  by lenient events: adding a kind or a field is safe; changing one is a new
  version.
- **The agent's files travel inline**: today three, each at most 256 KiB
  (the agents note); a payload over 8 MiB is refused before it is read in
  full.
- **A big event cannot be sent.** An event's JSON is limited to 1 MiB, since
  a reader holds a whole event in memory; `WriteEvent` refuses a bigger one.
  A tool's result can be bigger (a long table read off a screen), so Comm
  Head shortens such a result's text, saying so in it, before it writes the
  event.
- **A Comm Head restart ends the session.** Its events survive; the session
  does not, since resuming one belongs to the runner. Handled so the Console
  learns the truth: on start, Comm Head ends each session it finds with a
  file but no `session_ended` by appending `session_ended`, failed, "Comm
  Head restarted".
