# Console

The program people use. It keeps the computers it knows and checks whether
each one can take a session, by asking its Comm Head for its health; it
keeps the workflows and agent definitions people save, each version kept;
and it starts sessions on the computers, follows each one's events as its
Comm Head sends them, and keeps them all. Its records are in Postgres, or
in memory when it is given no database (the store's note).

```
 browser ──HTTP──▶ Console ──POST /v1/sessions, GET …/events (SSE), DELETE──▶ Comm Head on each computer
                    │ /api/computers, /api/workflows, /api/agents, /api/sessions
                    └─ store: computers, versions of workflows and agents, sessions and their events
```

## Interface

**To people (through the page, or `curl`):**

| Route | Does |
|---|---|
| `POST /api/computers` | Adds a computer: `{"name", "address", "access_token", "cert_sha256"}`. The address is `https://`, as Comm Head serves only https, even on this computer, and never a link-local or cloud metadata address (`169.254.169.254`, `metadata.google.internal`); `cert_sha256` is the fingerprint `commhead fingerprint` prints on the computer (64 hex characters; capitals and colons taken). An address given none pins the certificate its Comm Head presents then, answered for the person to compare: the address is checked first, so the Console never connects where no Comm Head can be, and `502`, with no detail of the connection (it is logged), when the certificate cannot be read. Answers `201` with the computer (ADR 0003) |
| `GET /api/computers` | Lists the computers, by name, each with `cert_sha256`, `triggers_paused` and `in_use`, the session running there when one is (`id`, `chat`, `started_at`, and `trial_of`, the recording, when it is a trial of a draft, which is no chat): those the Console follows that have not ended |
| `GET /api/computers/{id}` | One computer, with `in_use` as in the list |
| `PUT /api/computers/{id}` | Changes its name and address, its access token when the body has one (`""` takes it away), and its `cert_sha256` when the body has one. Without a token it keeps the one it had, unless the address changed: a token belongs to its address's Comm Head. A new https address with no fingerprint pins the certificate presented then; a new fingerprint at the same address pins it anew, as for a Comm Head set up again. A new address or certificate sets `triggers_paused`: its triggers' records wait, and no trigger starts a session there, until a person confirms it |
| `POST /api/computers/{id}/confirm` | A person has checked the computer's new address or certificate: its triggers play there again. `200` with the computer. Audited `computer.confirm` |
| `DELETE /api/computers/{id}` | Removes it. Answers `200` with `{"id", "name"}`, the name kept as the audit entry's words; `409` while a session runs on it or a person records on it, as its Comm Head would play on with nobody able to see or stop it |
| `POST /api/computers/{id}/health-check` | A health check: asks its Comm Head for `GET /v1/health`, keeps the result as the computer's last health check, and answers it. The Console also checks every computer by itself once a minute, so a card says a Comm Head stopped answering without anyone asking |
| `POST /api/computers/{id}/vault-test` | Asks its Comm Head to test its vault (`POST /v1/vault/test`) and answers what it said: `{"connected": true}`, or `{"connected": false, "problem": "…"}`, a Comm Head not reached or refusing the token among the problems. Nothing is kept. Waits up to 45 seconds |
| `GET /api/computers/{id}/permissions`, `POST /api/computers/{id}/permissions/{name}` | What the computer's system lets the agent do, `{"accessibility", "screen"}`, and asking the person there for the one named: each passed to its Comm Head (`/v1/permissions`) and its answer passed back; `502` when it cannot be asked |
| `GET /api/setup` | `{"enter", "keys"}`: whether keys are entered on this Console (it has a key file), and for `openai` and `anthropic` whether it has a key |
| `PUT /api/setup/keys/{id}` | `{"key"}`: the key a person enters for the connector `{id}`, `openai` or `anthropic`. It is checked by listing the service's models with it, kept in the key file under the name Comm Head's vault reads (`openai-api-key`), and used from then on, OpenAI's for speech too. `200` with the state as `GET /api/setup`; `400` for a key the service refuses, with its reason and never the key; `409` on a Console with no key file. Kept in the audit log as `key.save`, the connector alone |
| `POST /api/computers/{id}/targets` | The target check of a saved workflow on the computer: the body names the `workflow` and its `version` (the newest when left out) and gives the `inputs` and `rows` or `rows_csv` a session of it would be given, which are sent to the computer and never kept. The values are fitted to the workflow first, `400` when they do not fit; then the computer's Comm Head is asked (`POST /v1/targets`) and its answer passed on: `{"steps": [{"step", "state", "text"}]}`, `state` one of `one`, `several`, `none`, `no_window`, `unknown`. `409` with the computer's reason while a session or a recording runs there; `502` for any other refusal, such as a Comm Head too old to have the route. New run shows it under **Check the targets**: the workflow's steps, each with how the screen shows its target now, and why when it is not found as one element |
| `GET /api/computers/{id}/screen` | A picture of the computer's screen from its Comm Head (`GET /v1/screen`), passed on whole as `image/png` with `Cache-Control: no-store`, up to 16 MiB; `409` saying so when the computer's screenshots are turned off, a setting, not a failure; `502` with the computer's reason when it gives none otherwise. It answers while a run or a trial plays there, waiting for the driver between two of its steps. A picture after a minute or more with none starts a watch, kept in the audit log as `computer.watch` before the picture is shown, the computer's other pictures waiting for it meanwhile; the page asks for one about every second |
| `GET /api/computers/{id}/screen/stream` | The computer's screen as it changes, from its Comm Head (`GET /v1/screen/stream`), passed on as it comes in the form the computer sends it, until the person stops watching. The page's screen follows it, and asks again five seconds after it ends. One watch is kept in the audit log, before anything is shown; `409` when the computer's screenshots are off |
| `POST /api/computers/{id}/screen/rtc` | The computer's screen as video: the browser's offer of a WebRTC connection, `{"sdp"}`, passed to its Comm Head (`POST /v1/screen/rtc`) and the answer passed back; the video then goes from the computer to the browser directly. The watch is kept in the audit log as `computer.watch` before the answer is given. 409 with screenshots turned off; 502 with the computer's reason where it has no video, and the page then shows the stream |
| `PUT /api/computers/{id}/settings` | Sets how the computer works for its sessions: `{"screenshots": "on" \| "off"}`, sent to its Comm Head (`PUT /v1/settings`), which keeps the only copy: off, no screenshot is taken for the agent, which reads the screen as text; a person watching the screen live still sees it. The Console keeps none, so what it shows, from the computer's health (`screenshots`), is what the computer does. `200` with the computer and a fresh health check showing them; `409` while a session runs there, as they change only between sessions; `502` from a Comm Head too old to have settings, saying to update it; an error when it cannot be reached; `400` for a word no setting has. Audited `computer.settings` |
| `PUT /api/computers/{id}/vault` | Sets the computer's vault settings, nothing secret: `{"kind", "address", "region", "tenant_id", "client_id", "sign_in"}` (`azure` needs an https `address`, and with `sign_in` `key` its tenant and client; `aws` a `region`; `sign_in` is `identity` or `key`), or `{"kind": ""}` for none, kept and sent to its Comm Head (`PUT /v1/vault`), which uses them from its next session; `200` with the computer, `vault_sent` and, when its Comm Head did not take them, `vault_problem` (the settings are kept either way), and a fresh health check once it did; `400` for settings that lack what their kind needs or a field it does not know, as a key: a key is set on the computer, never sent here |
| `POST /api/workflows` | Saves a new workflow from `{"file", "recording"}`, the YAML exactly as written, checked against every rule of the format first: `201` with version 1. `recording`, optional, is the recording it was made from, which then says it was saved as this workflow (`saved_as`); saved again, the recording's draft is that workflow's next version (`400` when nothing changed). `409` when another workflow has its name, in any capitals; `404` for a recording the Console does not have, nothing saved |
| `PUT /api/workflows/{id}` | Saves the next version from `{"from", "file"}`, `from` being the version the file was changed from: `409` when someone saved another since (`already saved: …`) or another workflow has its name, `400` when the file is the same as `from`'s (nothing changed) |
| `GET /api/workflows` | Each workflow's newest version, by name, without its file |
| `GET /api/workflows/{id}`, `GET /api/workflows/{id}/versions/{n}` | Its newest version, or version `n`, with its file and `workflow`, the file as the format reads it (its inputs and nested steps, in the format's own field names), for the page to show |
| `GET /api/workflows/{id}/fixes` | The fixes its 30 newest sessions suggest to its newest version, from what the agent did when it stepped in (`agent_did`, made by `recordings.Heal`): each its `step`, the newest `session` that suggested it and its `event`, how many `runs` did, the steps it `added` before the step in words, and `literal`, the values those put for every row, as the agent did for one row (none the row gave); the most needed first; `?session=` keeps one session's. A fix the newest version no longer takes is left out. Its 5 newest sessions also suggest, for a step the runner found another way than its role and name (a `step_done` whose text starts `found by its `, as `label`), a fix that names the step by that way and changes nothing else (`recordings.FoundBy`): no `added`, and `renamed`, how the step then finds its element, in words; `event` is that `step_done`'s, and a run counts once however many rows found it so. Only 5 sessions, as every `step_done` of each is read |
| `POST /api/workflows/{id}/fixes` | Accepts one as listed: `{"session", "event", "from"}`, that `agent_did` event's fix made to version `from` and saved as the next (`409` when someone saved one since; `400` for a session of another workflow, an event it does not have, or a fix the version no longer takes or that changes nothing). The event is an `agent_did` or, for a step found another way, a `step_done`. Audited `workflow.fix` |
| `POST /api/agents`, `PUT /api/agents/{id}` | Saves an agent definition from `{"model", "harness", "files"}` (and `from` for a change), its files checked against the agents' rules: version 1, then each change the next. `model` is what runs it, a connector and a plain name as `openai:gpt-5.5` (`protocol.PlainModel`); a name such as `x@https://h/v1` would have gitagent send the model's key to that address, and is refused, `400`. `harness` is `gitagent` (the default) or `own`, Comm Head's own loop (ADR 0015); a session sends it with the agent |
| `GET /api/agents`, `GET /api/agents/{id}` | Each agent's newest version, by name; one with its files |
| `POST /api/sessions` | Starts a workflow's version on a computer: `{"computer", "workflow", "version"` (0 for the newest)`, "inputs", "rows"` or `"rows_csv"` (CSV text, its first line naming the columns)`, "mode", "agent", "agent_version", "answers", "answering", "from", "pause_at"}`. `from` is the id of the step the session starts at, the steps before it left out, and `pause_at` the ids of the steps it pauses before, both for trying a workflow out; an id the version has not is refused, `400`. `mode` is `as_recorded`, with no agent (a step whose target is lost fails), or `agent_steps_in`, with `agent`; or `chat`, with `agent` and, if given, `"instruction"` (the first task in words; left out, the agent waits for the first message) and `"permissions"`, its permission mode: `ask` (the default) has the person approve each action of the agent's that may send, submit, save or close, `auto` lets those go without asking (a delete is refused in both; guard note); and no workflow, inputs or rows, answered as a session of workflow `""`, with `permissions`, kept with the session, and kept in the audit log's `run.start` as `permissions ask` or `permissions auto`. `permissions` for a workflow's session, or another mode, is refused, `400`. Rows that waited for a person in session `answering` (not a trigger's: its caller sends the record again) play again with `answers`, one for each row, `""` for none, which need an agent to read them; the audit log keeps `run.answer` on that session, with how many rows had an answer and never what was said, as an answer may hold a secret. The inputs and rows are checked against the workflow first. `201` with the session; `409` when the computer is busy with another; `502` when its Comm Head refuses it A chat whose agent runs in the live harness or Comm Head's own loop may give `"watch": true`: its model is given the screen as pictures (`protocol.Session.watch`), kept in the audit log as `chat.watch` before the chat starts; `400` for an agent gitagent runs. A chat may give `"think": true`: its model thinks before each answer (`protocol.Session.think`); `400` outside a chat |
| `GET /api/sessions?limit=N&workflow=W&trials=1` | The newest `N` sessions (200 when not asked, at most 1000; `400` for one that is not a number from 1), of workflow `W` alone when it is given, the newest first, the trials of recordings' drafts left out unless `trials=1` (a trial is no run: it has `trial_of`, the recording, no `workflow`, and the draft's version as its `workflow_version`), read without their rows, each with `rows_total`, `rows_done`, `rows_failed` and `rows_waiting` (for a person), counted from its `row_done` events, and `failed_before_rows` when it failed with rows to play and none ended (a step before them failed), and `usage`, its agent's model use added up from its `usage` events (their row_done and usage events alone are read, not their steps, in one read for the whole list) |
| `GET /api/sessions/{id}` | One session, for a person watching it: how it was played (`mode` `as_recorded` or `agent_steps_in`, with `agent_name` and `harness`; none for a chat, which has its `permissions`, `ask` or `auto`), its `rows` (each column→value, a sealed column's cell `••••`, as the session never kept it), and `row_results`, each `{row, outcome, step, reason, repaired}`: how the row ended (`done`, `failed`, `needs_person`, `skipped`), the step it ended at (a failed row's first step that failed, the innermost) and why, `""` for a row done, and the fields its submit put again, from the steps' words (`put again: Date of Birth`) |
| `GET /api/sessions/{id}/events` | Its events as Server-Sent Events, each as its Comm Head sent it: those after `Last-Event-ID` (or `?after=`), then each as it is kept, until the session has ended |
| `POST /api/sessions/{id}/stop` | Asks its computer to stop it: `204` once it has |
| `POST /api/sessions/{id}/answer` | A person's decision on an approval the session asked for with an `approval_asked` event: `{"id", "decision", "text"}` (`protocol.Approval`, `decision` `approve` or `refuse`), checked and sent to its computer (`POST /v1/sessions/{id}/answer`); `200` with `{"id", "action"}`, kept in the audit log as `run.approve` with the decision and the approval's id, never the words; `400` for a decision the protocol does not know, `404` when its computer has no such session or approval |
| `POST /api/sessions/{id}/steer` | A person steers the running session: `{"action", "row", "text"}`, `pause` (it stops before its next step), `resume`, `step` (it plays one step and pauses again before the next), `skip_row` with its row (which ends `skipped`, counted as neither done nor failed), `message` with its words for the agent (or, for a live agent, a `clip` of the person saying them, which its model hears itself), or, in a chat, `stop_task` (the agent's task stops at its next action, the chat staying open), checked by the protocol's rule and sent to its computer; `200` with `{"id", "action"}`, kept in the audit log as `run.steer` by its action, never a message's words; `400` for another action, `409` with the computer's reason when it cannot take it as the session stands (ended, or no agent listens), `404` when its computer no longer has the session |
| `POST /api/sessions/{id}/recording` | Saves a chat as a workflow's draft: what its agent did, each task's `agent_did` event of no step, its actions in order, made a stopped recording on the chat's computer as if a person had recorded them (`recordings.New`, `Add`, `Finish`), named `{"name"}` or `From chat <id>`, its system the computer's as for `POST /api/recordings`, kept as any recording, and noting `from_chat`, the chat. A value the guard sealed, which the actions hold as a reference (`⟪found_1⟫`), is the field's sealed input of the draft, named after the field, as a password field's is; a reference in an element's name is a hidden value, which the draft flags. `201` with the recording, reviewed, tried and saved as any; `409` for a workflow's run or a trial, a chat whose agent is at a task (neither ended nor `agent_waiting` last), or one whose agent did nothing a step can say; `404` for none. Audited `recording.from_chat`, its subject the chat, its words the name |
| `POST /api/recordings` | Starts a recording on a computer (`{"computer", "name", "columns", "sealed", "sample"}`), `201` with the recording; the Console checks the computer's health afresh: the workflow's system is the computer's, from that check or, unanswered, its last one, and the recording's `browsers` are those the check names with the extension connected (`null` when it was not answered); `400` when no check gives the system, as a guessed system would label the workflow for another computer; `409` when the computer is busy |
| `GET /api/recordings?limit=N` | The recordings kept (200 when not asked), the newest first, each `{"id", "name", "computer", "started_at", "stopped_at", "stopped", "steps", "trials", "tried", "workflow"}`: `stopped_at` left out while it records, `trials` how many sessions tried its draft, `tried` whether the newest played its draft as it now stands with every row done, `workflow` the workflow it was saved as, `""` for none, and `from_chat`, the chat it was made from, left out for one a person recorded. Their trials are counted in one read, their states never read |
| `DELETE /api/recordings/{id}` | Removes the recording and what is kept of it, `200` with `{"id", "name"}`; its trials stay, as runs do. `409` while it records, `404` for none. Audited `recording.remove` with its name |
| `GET /api/recordings/{id}` | The recording, with `started_at`, `stopped_at` (left out while it records), `saved_as`, the workflow it was saved as (`""` for none), and `from_chat`, the chat it was made from (left out for none): its steps so far, each with how many elements its target matched, and once stopped its draft (`text`, `problems`, `suggestions`) and `workflow`, the draft as the format reads it; `ended`, why it ended with no stop asked: Comm Head's own words (as when nobody followed it), or its Comm Head not answering for 5 minutes (a stream answered, even one that broke, counts as an answer). Once stopped, also `draft_version`, which counts the draft's files from 1 (a change that makes another file is the next); `trials`, the newest 20 sessions that tried the draft, the newest first, each `{session, started_at, ended_at, outcome, reason, rows_total, rows_done, rows_failed, rows_waiting, failed_step, tried_version, mode, agent, agent_name, harness, rows, row_results, agent_steps}`, the last seven as for a session (`agent` its agent's id, `agent_steps` how many steps the agent took over), `failed_step` the first step that failed (`""` for none), `tried_version` the `draft_version` it played, and, for a trial whose agent got past a step, `fixes`, each `{event, step, added, literal}`: what the agent did (its `agent_did` event) as the steps `recordings.Heal` would put before the step in the draft as it now stands, in words, left out when no sure fix can be made; `tried`, true when the newest trial played the draft as it now stands, ended done and every row done; and `written`, the agent's operations still in force, oldest first, each `{"op", "n"}`. Every answer that gives a recording gives these |
| `POST /api/recordings/{id}/trials/{session}/accept` | Puts a trial's fix into the recording's draft: `{"event"}`, that trial's `agent_did` event, its steps put just before the step under the rules a saved workflow's fix keeps (`recordings.Mend`: only added steps, and only when the draft is then the very file `Heal` made). `200` with the recording, its `draft_version` up, to be tried again; `400` for a session that is no trial of the recording, an event it has not, or a fix the draft cannot take; `404` for no such session. Audited `recording.fix` |
| `POST /api/recordings/{id}/write` | A model `{"model"}`, named as `connector:name`, improves the stopped recording's draft (ADR 0017). It is sent the steps (ids and words), the columns with the sample row's plain cells (a sealed one as its reference), and each step's evidence: the actions behind it, the screen around each (cut to 1,200 characters) and the lines that changed after, as the recording keeps them, hidden values as marks. It may answer only the six operations of `recordings.Rewrite` (`delete`, `merge`, `bind`, `check`, `restart`, `note`), a JSON list, the first that reads; one the format does not have is dropped and at most 30 are tried. Code checks each against the evidence and the sample row: `200` with `{"applied": [{"op", "n"}], "skipped": [{"op", "skipped"}], "action"}`, `n` the number to undo it by, `skipped` code's reason. The draft is made again, its `draft_version` up when its file changed. `400` while it records, with no draft or no model; `503` with no key for the model's service; `502` when the service fails or the model answers no list, saying what was wrong (read as the review's list is). Audited `recording.write`, its words how many were made and refused |
| `POST /api/recordings/{id}/write/{n}/undo` | Undoes the applied operation numbered `n`, the others left in force; `200` with the recording, `400` for a number none in force has. Audited `recording.undo` |
| `POST /api/recordings/{id}/try` | Tries the stopped recording's draft before it is saved (ADR 0017): the draft as the Console holds it now, after any change made in review, played on the recording's computer as a session, through the same start as New run's, the file sent to Comm Head under the recording's id with no saved workflow. `{"rows"` or `"rows_csv"` (not both; none for a recording with no rows file)`, "mode"` (`as_recorded` when left out, or `agent_steps_in` with `"agent"`)`, "pause_at"}`; the rows bind as a run's, their sealed cells never kept. `201` with the session, its `trial_of` the recording: the run page, its events, stop, steer and answer all work on it. `409` while it records or with no draft, saying which, and when its computer is busy; `400` for rows the draft does not take, a step to pause before that it does not have, or another mode. A trial really does the task on the computer. It is no run of a workflow: not in the runs list, not counted toward a saved workflow's fixes, and its end notifies no one. Audited `recording.try`, its words the session |
| `POST /api/recordings/{id}/controls` | One of the panel's controls: `pause`, `resume`, `delete`, `value`, `note`, `each_start`, `each_end`, `if_start` (with `if`), `if_end`, `remove_mark` (the `step`-th mark, with its block's other mark; each row's, the draft's own among them, turns each row off), `each_rows` (`on` or `off`: the steps played for each row, or once), `reset` (every step and mark so far dropped, while recording only), and `wrap_if` (with `if`) or `wrap_each`, from `step` to `last`; a recording is answered with its `marks` (kind, `at`: the steps before it, `text`), which the live panel shows between the steps and the review lists as blocks to remove. Once stopped, only `delete`, `value`, `remove_mark`, `restart`, `each_rows` and the wraps, each tried on a copy and kept only if the draft can still be made, the draft then made again; `400` for one it does not take, for `each_start` or `wrap_each` on a recording started with no rows file while no step reads a column (a row would have no values to give: "bind a value to a column first (Value)"; the page disables both and says so; once a value is bound to a column, as on a recording made from a chat, both are taken), and for a change that would leave no draft (the recording stays as it was); a recording with no draft already takes any of them, its `problem` made again, so the steps around a broken one may be deleted in any order. `pause`, `resume` and `reset` (Start again) are audited as `recording.pause`, `recording.resume` and `recording.reset` with the recording's name; the controls that edit steps are not |
| `POST /api/recordings/{id}/accept` | Takes one of the draft's suggestions (`{"kind": "find_first"}`) and makes the draft again; `400` for one it does not have |
| `POST /api/recordings/{id}/review` | The stopped recording's draft, with what its own checks found, read by the model `{"model"}` (the review agent): `200` with `suggestions`, each `{step, at, kind, why}`, `kind` a `delete` of a step the recording has (`at` its place) or a `note`; anything else it answers, a value above all, is left out, at most 10 kept. The agent is told the exact shape: the JSON array alone, each item's keys, each id a string. Its list is found as a model writes it: alone, in a code fence, among words with brackets of their own, under a key of an object, or escaped as a string inside one; the first list of objects with a suggestion in it is read, before an empty one its words mention, and an item that is none (an id written as a number) is left out. The same reading serves the write. A value in the draft that looks secret (`guard.LooksSecret`: a key, a token, a card number, an IBAN), as one typed into a field the screen did not mark as a password, is sent as a mark, not as itself. `400` while it records or with no draft, `503` with no key for the model's service, `502` when the service fails or the model answers no list that can be read, saying what was wrong: the first item that is no suggestion and why, or how an answer with no list begins. Nothing changes: a person deletes a step with the panel's control |
| `POST /api/recordings/{id}/stop` | Stops it on the computer, then answers with its draft, saved with `POST /api/workflows`. A Comm Head that cannot be reached ends it with the steps it has, saying why (`ended`); `503` when the Console shuts down meanwhile |
| `POST /api/workflows/draft` | A first draft of a workflow from a task in words: `{"description", "system", "model"}`, the system it plays on and the model that writes it. The model is given the format's own example (`workflows.Example`) and rules to keep to it, name no secret, and name elements by what the description says they show, by the roles a read gives (a document's editing area is `document`, as Notepad's "Text editor", not a `textbox`), and to make no rows of a value given once for a run (an input) or one the app puts itself (today's date by its key); a draft the format refuses is sent back to it once with the format's problems. `200` with `{"file", "problems", "check"}`: the file, out of any code fence, what the format still finds wrong with it, none for one ready to save, and `check`, words saying to check its targets with the target check (`POST /api/computers/{id}/targets`, Check the targets on New run) once saved. Nothing is saved, and only the description reaches the model. Its targets are guesses until checked on a computer. `400` for no description, one over 8,000 characters, another system, no model or one named badly; `503` with no key for the model's service; `502` with the service's reason |
| `GET /api/models` | What each model service the Console has a key for offers (`[{"connector", "models": [{"id", "name", "description", "model"}], "problem"}]`), for choosing what runs a definition: a service that cannot be listed says why in `problem`; `503` when the Console has no model service's key (the model note) |
| `POST /api/speech` | The words spoken in a clip from the page's microphone, `{"kind", "clip"}` to `{"text"}`, for a chat's message box: `502` with the service's reason when it refuses, `503` when the Console has no OpenAI key (the speech note) The page's microphone is also started and stopped with Ctrl+Shift+Space from anywhere on a chat's page, and by the computer's talk key from any program (a `talk_key` event of the chat's, acted on as it comes, with a short tone), and sends a live agent the recording itself, as a clip on the steer, with no call here |
| `POST /api/workflows/{id}/triggers`, `GET` the same, `POST /api/triggers/{id}/rotate`, `PUT .../computers`, `.../revoke`, `GET /api/triggers/{id}/records` | A workflow's triggers, and the signed calls another system makes to `/hooks/triggers/{id}` with no Console token: the triggers note |
| `GET /api/audit` | The audit log's newest 500 entries, the newest first: `{"at", "actor", "action", "subject", "detail"}`. Each route that changes something a person would ask about (a computer, its vault, a workflow, an agent, a run started or stopped, a recording started, paused, resumed, started again or stopped) keeps one when it answers 2xx, and so does a watch of a computer's screen as it starts, written even if the browser has gone, its subject the route's `{id}` or the id its answer gives, its words the answer's name and version; a refused change keeps none. The actor is "the Console's access token" or, with no token asked, "a person on this computer", until people sign in |

A computer, as the Console answers it:

```json
{"id": "c_5e1f0a9b2c3d4e7f", "name": "Finance AVD 1", "address": "https://10.0.0.59:8443",
 "has_access_token": true, "cert_sha256": "3f7a0c1e…", "triggers_paused": false,
 "last_health_check": {"at": "2026-11-14T17:02:11Z", "health": {...}, "problem": ""}}
```

`last_health_check` is left out before the first. `health` is what Comm
Head answered, left out when it gave none; its `vault` says which vault the
computer reads its secrets from and how Comm Head signs in, never a
credential, and the Console has no way to set either. `problem` says why the computer
cannot take a session, and is `""` when it can: Comm Head not reached,
refusing the token, or answering anything but its health (a redirect among
them, which is never followed); a Comm Head that does not speak the
Console's protocol version ("it needs updating"); or a driver not running,
with Comm Head's reason.

Errors are `{"error": "..."}` with `400` (a body that breaks a rule, an
unknown field among them), `401` (no access token), `403` (a call from
another site's page, or, with no token, a name that is not this
computer's own), `404` (no such computer, workflow, agent, version or
session, or no such route), `409` (a name another computer has, a version
saved over, a busy computer, one in use), `413` (a body over 64 KiB; a
workflow's over 1 MiB, an agent's files over 1 MiB, a session's over 8
MiB), `415` (a change not sent as JSON), `429` (a wrong token from an address
that sent ten in a minute, answered a second later; the right token is
always taken), `502` (a Comm Head not
reached, refusing what was asked, or answering what cannot be read; a
model service failing) or `503` (no key for a model service; the Console
shutting down). A failure of
the Console's own, such as its database, is `500` with no detail, which
could name its hosts to anyone, the open trigger hook's callers among
them; its log has the detail.

**Requests from browsers** (`internal/access`, Comm Head's rule too): a
change (any method but `GET`, `HEAD`, `OPTIONS`) must be sent with
`Content-Type: application/json`, even with no body, as a web page can
send a form or text to any address without asking; a request whose
`Origin` is not the Console's own is refused; with no token, which only an
address this computer alone reaches may have, the `Host` must be one of
its own names, so a page whose name was pointed at `127.0.0.1` (DNS
rebinding) is refused. Every answer carries a content security policy
(the page's own scripts, styles, pictures and calls only;
`frame-ancestors 'none'`) and `X-Content-Type-Options: nosniff`.

**To the computer: the program.** `console serve` runs it until Ctrl+C or a
stop signal; `console version` prints its build.

| Variable | Means |
|---|---|
| `CONSOLE_ADDR` | The address to listen on; `127.0.0.1:8000` when not set |
| `CONSOLE_TOKEN` | The access token every request to `/api` must carry (`Authorization: Bearer <token>`), at least 32 characters (`openssl rand -hex 24` makes one). Required unless the address is one only this computer reaches: the Console refuses to start without it, or with a shorter one |
| `CONSOLE_WEB` | The folder of the page's built files; `web/dist`, where `make web` builds them, when not set |
| `CONSOLE_DATABASE_URL` | The Postgres database the Console keeps its records in, such as `postgres://console@db/console`. Not set: they are kept in memory and lost when it stops, which it says as it starts |
| `CONSOLE_KEY` | With a database: the key that seals the secrets kept there (the Comm Head access tokens, the triggers' secrets and their queued records' fields), 32 bytes in hex or base64 (`openssl rand -hex 32`). The Console does not start without it |
| `CONSOLE_TRIGGER_ALLOW_PRIVATE` | `1` lets triggers call back over http and to private addresses, for a development box; production leaves it out, and callbacks go only to public https |
| `CONSOLE_NOTIFY_URL` | A webhook told of each run that ends needing a person or failed, in a few words with a link to the run: a POST of `{"text"}`, as a chat's incoming webhook takes. Its address may hold its own secret, so it is never logged. Not set: no one is told |
| `CONSOLE_URL` | The Console's address as people open it, such as `https://console.example.com`, for that link; not set: no link |
| `CONSOLE_OPENAI_URL`, `CONSOLE_OPENAI_KEY` | The address of OpenAI, or of a service that speaks its API (`https://api.openai.com` when not set), and the account's key there, which also turns speech into text for the microphone in a chat's message box; without the key the Console runs, and a route that needs it says to set it |
| `CONSOLE_ANTHROPIC_URL`, `CONSOLE_ANTHROPIC_KEY` | The Anthropic connector's address (its own when not set) and the account's key (the model note) |
| `CONSOLE_LYZR_URL`, `CONSOLE_LYZR_KEY` | The Lyzr connector's address (its own when not set) and the account's key (the model note) |
| `CONSOLE_KEYS_FILE` | A file that keeps the keys a person enters on the Setup screen, for a Console on one person's own computer: a JSON object of each secret's name and value, written whole and read only by the Console's user. Its keys win over `CONSOLE_OPENAI_KEY` and `CONSOLE_ANTHROPIC_KEY` at start. Comm Head on the same computer reads the same file as its local vault (`COMMHEAD_VAULT=local`). Not set: no key is entered on the page |

**The page** (`web/`: React and TypeScript, built by Vite into `web/dist`):
screens named by the address's hash (`#/runs/s_1`): an off-white sidebar of sections: Talk and Setup, and under Advanced,
shown when asked for, Overview, Runs, Workflows, Recordings, Computers,
Agents, Vault and Audit log; the
lockup and "Desktop Agent" at its head, the section you are in a white
raised item, folding to a rail of icons (on a run's page by itself, unless
the person chose otherwise); a top bar with the sail and the section, a
search box that opens the jump list (also Ctrl or Cmd and K, shown as the
computer's keyboard names it: it finds a section, a workflow, a computer, a
run or an action by its words; a workflow is named there, as in the
workflow pickers, with its newest version and when it was saved, "Bank
accounts · v3, saved 26 Nov, 15:01", so two of one name can be told
apart), and the theme: as the computer, light or
dark, kept in this browser. The content is white, compact (14px text, small
titles), in cards with a hairline edge, 10px corners and a faint shadow;
orange marks a screen's one main action, green what is done, red what
failed, navy what runs. Dark is the palette's black and off-white pairing,
every colour a role token set twice. One open-licence typeface is served
for every word a person reads, labels, column heads and statuses among
them, in sentence case; times and counts use its digits of one width, so a
column lines up. A time is written one way on every screen, its day and
time, "26 Nov, 15:01", with the year when not this year, never a time
alone; only events seconds apart within one run or chat, whose head gives
the day, show the time to the second. The system's monospace is kept for text whose exact
characters matter (a file, a vault's address, a secret's name, a step's
target, a key) and for the sidebar's small uppercase group names. A
screen's head is its title alone, as the top bar names the section. Every
colour text is drawn in is at least 4.5:1 on the canvas and on a card, and
on the insight cards' tints; white on the palette's orange, the main button,
is 3.4:1. The font file, its licence beside it, is
served from `web/public/fonts` and loaded first, so the page asks nothing
of another site and does not redraw in another face.

- **Talk** (`#/talk`, the first screen): an orb, a line to type on, and
  what the agent says and does, on one screen. The orb is the microphone:
  a click, or the talk key, starts listening; it breathes while it
  listens and turns its ring while the agent works. The first thing said
  or typed starts a chat on the first computer with the agent named
  `operator`, asking before it sends or saves, its model given the screen
  as it works; what is said later goes to that chat and changes the task.
  With a key the agent is set to GPT or Claude in Comm Head's own loop:
  one loop, the words heard sent to it at each pause. Beside the orb one
  line says what is happening now: hearing the person, writing down what
  they said, starting the agent, the step under way, or working out the
  next step, so the screen never sits still while something is going on.
  Under it is the list of what happened (`web/src/Activity.tsx`): what
  the person said, shown as soon as it is heard, each step the agent took
  in plain words ("Clicking at 310, 970", "Typing ...") with a mark for
  under way, done or failed and its reason when it gave one, and what the
  agent said. While the model is choosing, the last line counts the
  seconds. Then any approval it asks for, its question said in plain
  words ("Clicking at 234, 416?"), the line to type on, Stop, End
  chat and Details, which opens the chat's full
  screen. A chat already going on the computer is taken up, and one that
  ended is left. Keep on top moves the screen into a small window that
  stays above other programs, where the browser has one; in the Mac app
  the screen moves into the island when the agent starts to work. A Console with
  a key file and no key shows Setup first. The computer's health is
  checked as the screen opens.
- **Setup** (`#/setup`): the key for OpenAI or Claude, each checked and
  saved (`PUT /api/setup/keys/{id}`), saying plainly that voice needs an
  OpenAI key; then what the first computer's system allows
  (Accessibility, Screen Recording), read again every three seconds, with
  Grant having the system ask; and the browser's microphone. Saving a key
  sets the `operator` agent to what the keys can run: the real-time model
  in the live harness with an OpenAI key, Claude in Comm Head's own loop
  with a Claude key alone. A third part, how the agent works, holds three choices. Approvals:
  whether Talk's agent asks before it sends, saves or closes (the chat's
  permission mode, `ask` or `auto`), kept in this browser and used from
  the next chat. Thinking: whether Talk's model thinks before each step
  (the chat's `think`), off by default as it is one to three seconds
  slower, kept and used the same way. Screen pictures: the computer's screenshots setting
  (`PUT /api/computers/{id}/settings`), changed between chats; off, no
  picture of the screen is taken for the agent or sent to the model, and
  Talk starts its chat without the screen.
- **Overview** (`#/overview`): a greeting, three
  insight cards over soft tints (runs failed in 7 days, computers not
  ready, rows done today), each opening its screen; runs today, rows done
  today, the success rate and the runs played with an agent over 7 days,
  the time per row, the computers ready; rows done and failed by day; what
  runs now; the recent runs; each computer's state. It reads the newest
  1000 runs (`GET /api/sessions?limit=1000`), and says so when the last 7
  days held more.
- **Runs** (`#/runs`): status tabs with counts, filters by computer,
  workflow and mode (a chat among them), a search (`/`), **Ask the agent**
  and **New run** (`n`); a chat is named "Chat with the agent". It lists
  the newest 200 runs (`?limit=200`), read again every 5 seconds, and says
  so when the list is full; the jump list offers the newest 50. **Show
  trials** asks for the trials of recordings' drafts too (`?trials=1`),
  each named "Trial of" its recording, with a link to that recording. A
  run with an agent names the agent beside its mode. A run, a recording
  or a trigger whose computer was removed names it "a removed computer",
  on every screen, as a run keeps only the computer's id and one added
  again has a new id.
- **A trial's run page**: a session with `trial_of` is named "Trial of"
  its recording, says it is a trial that really does the task, and leads
  back to the recording's review; it offers no suggested fixes, rows to
  play again or Run again, which belong to a saved workflow. The runs
  lists show no trials, as the Console leaves them out.
- **A run** (`#/runs/{id}`): under a head of one line (back to the runs,
  its name, its state, where and how it runs, with the agent's name and
  harness, the side panel's switch),
  and, for a workflow played as recorded that did not end done, a line
  saying the agent could have stepped in, with a link to run it again;
  once it ends, the **Suggested fixes** its agent's steps make to the
  workflow, as on the workflow's own page; its steps: every step of the
  workflow (or the recording's draft, for a trial), numbered as the
  outline numbers them and grouped by row, each row's values (a sealed
  cell as ••••) and how it ended (`row_results`: where it stopped and why,
  the fields put again) on its head, steps not played yet quiet, the step
  playing marked and kept in view until the person scrolls away, with a
  way back to it; each done step with its time, a failed one with why, one
  the agent took over marked Agent, one found another way or put again
  saying so (its `step_done` words); each opening on its actions in plain
  words ("Put "15 Aug 1995" in textbox "Date of Birth"", "Pressed escape",
  "Clicked option "Lucknow" by the page"), the raw calls one click further
  (**Show the calls**), and the agent's words at their step; with few rows
  every row open, else the one playing and those that failed; a steer
  bar with **Pause** or **Resume**, **Skip row** (asked first, as the row's
  steps not yet played are left undone) and **Stop**, each shown as on its
  way until the run takes it before its next step, and, for a run with an
  agent, a box to tell the agent something, which it reads with its next
  tool's answer and the timeline shows; over the timeline, while it runs,
  each approval the run waits for (an `approval_asked` with no
  `approval_answered` of its id yet), its question with **Approve** and
  **Refuse**, sent to `POST /api/sessions/{id}/answer` as
  `{"id", "decision"}` and shown as sent until the run takes it, a chat's
  as a workflow's; and a side panel, folded away at
  will, opening on its computer's screen, watched while the run plays and
  keeping its last picture once it ends (**Watch the screen now** looks
  again), with a line under it saying what is happening ("Row 2 of 3 ·
  step 9: Put the row's dob in Date of Birth", playing between two steps,
  paused, waiting for a person, in a chat whether the agent works or waits,
  or how it ended), full screen on request, and the Console's
  words when there is no picture, as screenshots turned off; then its
  rows, activity, audit entries and figures, as wide as the person drags the bar beside it (or moves it
  with the arrow keys; a double click gives its first width), kept for the
  next run's page. A run's page takes the window's whole width. A chat's head says its permission mode ("asks before it sends", "goes ahead without asking"), and its approvals come on the Approvals card as a workflow's do. A chat shows as a transcript instead: the person's words and the agent's, each with its time, the agent's with the little markdown agents write read (bold, italics, lists, code; a link as its words and address, never one to follow), as React elements, never HTML; each action
  of the agent's as a card, its tool, what it was called with and how it
  went (refused, by the guard, by the driver or by a person, failed, or done), opening on what came back; a person's stop taking effect; whether
  the agent works or waits for the next task. Its message box sends on
  Enter (Shift+Enter for a new line), as the next task when the agent
  waits or as more it reads before its next action while it works;
  **Stop** (or Esc, anywhere but a field) stops the task and keeps the
  chat; **End chat** ends it. Once the agent has acted on the screen (an
  `agent_did` event), a chat that waits for the next task or has ended
  shows **Save as workflow**: it asks the workflow's name and sends
  `POST /api/sessions/{id}/recording`, then opens the new recording's
  review, where it is checked, tried and saved as any recording's draft
  (the recording note). Its side panel opens on the screen and has
  no rows or figures. Its events are read through
  `fetch`, not `EventSource`, which cannot send the access token.
- **Vault** (`#/vault`): each computer's vault as set here and as its Comm
  Head uses it, the environment Comm Head must be started with until the
  settings are sent to it, an editor (kind, Azure address or AWS region,
  tenant and client ids, sign-in as the machine's identity or a key on the
  computer; no field for a key), **Test the connection**, and the secrets
  the workflows refer to, by name, with the workflows that use them. A
  Comm Head reading its secrets from its own environment (the development
  vault, `env`) is named so, and set on the computer, not here.
- **Audit log** (`#/audit`): every change, who made it and when, each
  action in words (every action the Console and its dispatcher keep has
  its words in `Audit.tsx`; one without shows its code), filtered by action and searched, each subject linking
  to its screen; a trigger's has no link, as its id does not say its
  workflow.
- **Computers**: each computer with its health (system, driver, whether
  an agent can step in, and in which harness: gitagent where it is
  installed, Comm Head's own loop anyway, and neither without a vault
  holding the model's key) and its vault (kind,
  address, how Comm Head signs in), **Test the vault** (its sign-in and
  its result in the same words as on Vault), **Health check**,
  **Record**, **Run**, **Watch the screen** (live, a picture a second, full
  screen on request, nothing kept), **Change** and **Remove**, and a form
  to add one, checked as soon as it is added, with **Cancel**; its address
  starts empty, an example as its placeholder. An address is `https://` only, as
  Comm Head serves nothing else, on the Console's own computer too, and
  the Console always holds it to a certificate; the access token is
  required. Each form takes the fingerprint
  of the computer's certificate as `commhead fingerprint` prints it there;
  left empty, the Console takes the one the computer shows, and the card
  shows the fingerprint it holds the computer to (`cert_sha256`), for the
  person to compare. Changing the address says the token and the
  certificate go with the old one, and asks for the token again; at the
  same address, a new fingerprint pins the certificate its Comm Head made
  anew, with no token. After either, the card says the computer's
  triggers wait (`triggers_paused`), to compare the certificate, and
  **Confirm** (`POST /api/computers/{id}/confirm`) lets them play again,
  once a fresh health check answers; one that does not asks first, "Its
  Comm Head could not be reached at …: confirm anyway?", with why.
  **Screenshots**: "The agent
  may take screenshots", as its last health check shows, on for a new
  computer: the agent reads the screen as text and takes a screenshot when
  the text is not enough; off, none is taken for it. The switch is greyed
  out while a session runs there; a Comm Head too old to have the setting
  says to update it. **In use**: while a session runs on a computer, its
  card says which (a chat or a run), since when, with a link to open it,
  where a person can end it; New run and a new chat say the same under the
  picker and do not start. Both pages read the computers again every 10
  seconds, so a session started or ended elsewhere shows. The picker also
  shows the computer's screenshots, with a link to change them, and the
  chat page says the computer stays in use until the chat is ended.
- **Recordings** (`#/recordings`, under Workflows): every recording the
  Console keeps (`GET /api/recordings?limit=200`), newest first, read
  again every 5 seconds: its name, opening its live panel or its review;
  recording now or stopped; its computer; when it started; its steps; its
  trials and whether the newest played the draft with every row done; the
  workflow it was saved as, linked; a **from a chat** tag, leading to the
  chat, on one made from a chat (`from_chat`); and **Delete**, asked first
  (`DELETE /api/recordings/{id}`), once it has stopped. The live panel
  and the review lead back to it. The review says when the recording was
  made and stopped, or, for one made from a chat, that it was made from
  what the agent did there, linking the chat, and links the workflow it was saved as (the view's
  `saved_as`), and **Save as workflow** sends the recording with the file
  (`"recording"`), so the Console keeps what it became, and a second save
  is that workflow's next version; with no draft the card says nothing of
  saving. A problem that kept the draft from being made is shown with its
  lines as written, and a recording with no steps says nothing was
  recorded. A hover step shows as **Point**, with its element.
- **Record** (`#/record/{computer}`, `-` to choose it): the workflow's name
  and a rows file, its first line the columns, its second the row the
  person types, with the sealed columns ticked, refused before it starts
  when the Console could not read it as CSV. Each header is shown with the
  name the workflow gives its column, as the Console makes it: lower case,
  accents dropped, each run of other characters one `_`, none at either
  end ("Date of Birth" is `date_of_birth`); a name that does not start with
  a letter, is longer than 30, or that two headers share stops the start.
  The page sends those names. Then the live panel
  (`#/recordings/{id}`), read every second: each step's kind, words and
  target, how many elements its target matched, Delete and Value (a column,
  chosen, or named by the person on a recording with no rows file, as one
  from a chat; a vault secret or a fixed text), and a tick to pick it; Pause, Stop and
  review, a note, the start and end of each row, an if, and a wrap of the
  picked steps in an if or each row's steps. An if's condition is an
  element shown or not shown (picked from those the steps acted on, or
  typed) or a row's value compared. A control asked for while another is
  on its way is not sent, and says so. Beside the steps, at the top of
  the side column, which stays in view as steps come, **Type these
  values**: each column of the row with its value, large, and **Copy**
  where the browser gives the page the clipboard (https or this
  computer); a sealed column shows `••••` and says to type the secret.
  It folds away, and shows on the review too. Its row comes from the
  recording's `columns`, `sample` and `sealed`, or, from a Console that
  does not answer them, from what the tab sent when it started the
  recording, a sealed cell never kept.
- **Review**, once stopped: the problems, the suggestions with **Accept**
  (a search before a record is made; a row that ends on another screen
  than it starts on, which Accept answers by starting each row from the
  start page), **Let the agent improve the draft** (a model
  chosen, **Improve the draft**: `POST /api/recordings/{id}/write`; then
  each change that stands, from the recording's `written`, in plain words
  with the agent's reason and **Undo**
  (`POST /api/recordings/{id}/write/{n}/undo`), such as "Made steps 7–9
  one step: Put the row's dob in Date of Birth", and under "What it wanted
  but could not be proven" each change the Console's code refused, with
  code's reason; above, that the agent can only make changes code can
  prove from what was recorded, and to try the draft with two rows; a
  step the agent deleted or merged away is told by the number it had,
  while the page that asked is open),
  **Review with an agent** (a model chosen, **Review the draft**,
  then each step to delete with **Accept** or **Dismiss**, each note with
  **Dismiss**),
  the steps as an outline nested in their for each and if (picked for a
  wrap, or deleted), the file to edit, and **Save as workflow**. A change
  is sent once, never twice on a double click, as steps are named by
  number. **Try it**, above Save (ADR 0017), which says "The agent changed
  the draft: try it with two rows" while an agent's change stands untried:
  the rows to play, typed in a table or pasted as CSV (its headers made
  column names as the Console makes them, read back as a table with any
  problem, sent as `rows_csv`; switching keeps the rows where it can, a
  sealed cell left out of the text), the first
  filled with the row the person typed, a sealed cell typed hidden and
  filled only when this tab started the recording, from the tab's memory
  alone; an empty row stops the start, named as empty before any sealed
  cell, and a sealed cell left empty stops it, saying which to type,
  as the Console never fills a secret; **Add a second row**, asked for plainly, as only a row with
  other values shows a step tied to the sample row; as recorded or with
  an agent stepping in, where the computer can run one; a step to pause
  before; and a warning that a trial really does the task, Submit
  included. **Try it** sends `POST /api/recordings/{id}/try` and stays on
  the screen: the trial's state, its rows done, the step playing or the
  one it paused before, **Resume** and **Stop the trial**, and a link to
  its run page, read from the session's events as the run page reads
  them. Once it ends, each step that failed says why, and in which rows,
  under its words in the steps. The trials made before are listed, newest
  first, each a card: when; how it played (as recorded, or the agent by
  name and its harness); the rows it was given, a sealed cell as ••••,
  each with how it ended (done, failed at a step and why, needs a person,
  the fields put again); how many steps the agent took over; the draft
  version it played and whether the draft changed since; **Watch**, which
  opens its run page, and **Try again with these rows**, which fills the
  Try it form from it (its rows, a sealed cell left to type, and how it
  played); a page loaded again follows the newest. Under a trial,
  each of its `fixes`: "The agent got past step N by doing this first",
  the steps it did in words, a warning for any value they put for every
  row, and **Add these steps to the draft**
  (`POST /api/recordings/{id}/trials/{session}/accept` with `{"event"}`),
  the Console's words shown when the draft cannot take them; the card
  then says the draft changed since the last trial, to try it again. The Save card
  says "Not tried yet", "Tried: every row done", "The draft changed since
  the last trial" or that the last trial did not end with every row done.
  A trial plays the draft the Console holds, so a change made to the file
  on this screen is saved but not tried, and both cards say so.
- **New run**: first, what to run, opened on what the address names:
  `#/chat/{computer}` (`-` to choose it), as **New run** and **Ask the
  agent** open it, or `#/run/{computer}/{workflow}`, as **Run a
  workflow** and a computer's **Run** do. **Ask the agent**: a computer,
  an agent (the one last chatted with in this browser, at first) and, if
  wanted, what it should do first (left empty, the agent waits for the
  first message), and, when it would send, submit, save or close, **Ask
  me before it sends, submits, saves or closes** (the default) or **Let
  it go ahead**, the chat's `permissions`, which starts a chat; offered only
  where an agent can work: a vault there holding the model's key, else it
  says the real reason (no vault; or not known, as the computer was never
  checked or its Comm Head did not answer its last check) (without gitagent, the agent runs in Comm Head's own loop). **Play a workflow**: a computer, a workflow and
  its version, a rows file checked against the workflow's columns and
  shown with its sealed cells hidden (a run's **Run again** fills it with
  the rows that run played, their columns in the workflow's order, a
  sealed cell left empty to type, as the Console never kept it), read as
  the Console reads CSV (a
  quote inside a plain cell is refused before the run starts; a sealed
  cell left empty holds **Start** back, saying which row's to type, as
  the row would type nothing there), the
  inputs (a sealed one typed hidden; a text with no default required), and
  how it plays:
  as recorded, or with an agent stepping in, which only a computer with
  a vault offers (in gitagent, or in Comm Head's own loop where gitagent is not
  installed), and which is chosen until the person
  chooses otherwise wherever it is offered; **Run again** chooses the way
  that run played, and its agent while it is still there. **Check the targets**, beside **Start**, plays
  nothing: it shows the workflow's steps, each with how the computer's
  screen shows its target now (found, several alike, not on the screen,
  window not open) and why, with the first row's values; what it found
  goes when the computer, the version or a value changes. **Try it
  out**, closed until asked for, shows the steps with two choices each:
  **Start here**, which leaves out the steps before it, and **Pause
  before**. A paused run's page says the step it stopped before, and
  **Next step** plays that one alone.
- **Draft from a description**, on Workflows: the task in words, the
  system and the model that writes it; the draft opens in the
  add-from-a-file form, with what the format finds wrong with it, to
  read, change and add, the form saying the draft is ready and the page
  moving to it. The form says its targets are guesses, to be
  checked on a computer (Check the targets) or recorded.
- **Check the targets**, on a workflow's Steps tab too: a computer of its
  system, its text inputs and one row; the steps are then shown with how
  the screen shows each target now, the check made afresh for each version
  chosen. Only a target several elements match
  is red; a step whose window is not open, or not on the screen yet, is
  grey, as its screen may come once earlier steps act; an if on the screen
  says whether it holds now.
- **The steps' outline**, wherever steps are shown: a for each and an if
  say which steps they hold (`steps 04–60`) and end with a line saying
  so, as a long block's steps are hard to tell from those after it. A for
  each that restarts says "each row starts from the start page", and a
  step says the other ways it finds its element, under where the element
  is: "Also found by its label …, or its hint …".
- **While you record**, on both Record screens: what the green and red
  box means and how to make each mark, and whether the computer's browser
  extension is connected: on the form as of its last health check, on
  the panel as the recording's start found it (a health check taken while
  the driver records waits behind the recording and names no browser);
  without it a web page is recorded through accessibility, with weaker
  steps, which the screen says.
- **Workflows** and **one workflow**: the list, the newest saved first; above a workflow's
  steps, the **Suggested fixes** its runs make (what the agent added
  before a step, any value put for every row, and in how many
  runs; or, for a step runs found another way, as by its label, the
  Console's words for naming it so, a fix's `renamed`), each with
  **Accept**, which saves the next version, and
  **Dismiss**, which this browser remembers; a workflow's steps as an
  outline with its inputs, its file to edit and save as the version after
  the newest (an older version saved so becomes the newest again), its
  sessions, and its **Triggers**: each with where it plays, where its
  calls and callbacks go and its records' statuses, its records on
  request, New secrets, Change computers and Revoke, and the form that
  makes one, sent once however often it is clicked; a trigger
  made or rotated shows its two secrets once, with how to sign a call and
  an example body with the workflow's columns. **Sessions**: the
  workflow's newest 200 runs (`?workflow=<id>&limit=200`), with their
  rows counted, saying so when older ones are left out. A version that no
  longer reads under the format's rules is said to be so above the tabs,
  with a way to its File tab; New run says the same and offers no Start,
  and the Console's refusal of a run or a trigger for it is shown line by
  line.
- **Agents**: the agent definitions, each with the model that runs it, an
  editor for their files, where the model is typed as `connector:name`
  with those the Console can list offered, and what each model service
  offers, a connector to a part that opens.

- **Rows that wait for a person**, under an ended run: each row's
  question, its values (a sealed one typed again), an answer for the agent,
  and the workflow's other inputs, which the run before did not keep: each
  starts from its default, a text with none required, a sealed one typed
  hidden; **Play these rows again** starts the new run.
- **Every screen**: a form that makes something sends once, however often
  it is clicked; tabs are a tab list over their panel, moved with the
  arrow keys; the jump list is a modal dialog that gives the focus back.

The Console serves its files to
`GET` without the access token, as they hold nothing secret; when the API
answers `401`, the page asks for the token and keeps it for that browser tab
only (`sessionStorage`; in memory where the browser keeps none). Every
change it sends says `Content-Type: application/json`, a body or none, as
the Console refuses a change that does not. A `429` comes only for a wrong
token from an address that sent many: the page asks for the token again,
saying the right one is taken at once and another try waits the seconds
of its `Retry-After`; a `503` with no
words of its own says the Console is shutting down. The built page loads
only its own files (one module script, one stylesheet, its font and icon;
no inline script), so the Console's `Content-Security-Policy` takes it
as it is. What a person chose for the
page in this browser (the theme, the fold, the side panel and its width,
the agent last chatted with, the fixes dismissed) is kept in
`localStorage` under names starting `osd-`, and the page works on without
it. Before the page is built, `/` says to run `make web`. `npm run dev` in
`web/` serves the page while it is worked on, passing `/api` to a Console
on `127.0.0.1:8000`. Its packages are pinned to exact versions in
`web/package.json` and locked in `web/package-lock.json`. Why React,
TypeScript and Vite, and not plain HTML served by Go, is ADR 0011: the
screens to come (editors, live session events, approvals) need code in the
browser that types check against the API.

**Inside:**

- `internal/computers` (core, no HTTP or SQL): `Registry`, with `Add`,
  `List`, `Get`, `Update`, `Remove` and `CheckHealth`, keeping the
  computers in a `Store` it is given. `CheckHealth` takes the call that
  asks a Comm Head for its health as a function, so the package never
  speaks HTTP.
- `internal/store`: Postgres and memory, behind the same methods (the
  store's note).
- **The follower**, in the Console: for each session not yet forgotten, it
  reads the events Comm Head streams after the last one kept
  (`Last-Event-ID`), keeps each one's exact bytes, and wakes the browsers
  reading the session. A stream that breaks is asked for again, 2 seconds
  later; once `session_ended` is kept, Comm Head is told to delete its
  record (`DELETE /v1/sessions/{id}`). A Comm Head with no record of a
  session ends it failed, saying so. A session still running when its
  computer is removed (a removal is refused while one runs, so only one
  that came in between) ends `needs_person`: its computer may still be
  playing its rows. A session whose Comm Head is not reached for 15
  minutes ends `needs_person`, saying so, so a computer turned off holds
  up nothing, a trigger's records among them, which end `needs_person`
  too, as whether their rows were done is not known; its Comm Head is
  then asked once a minute, not every 2 seconds, and a failure is logged
  when it changes, not at each try. Once its Comm Head answers again, the
  events it missed are kept and its own end takes the Console's place.
  When the Console starts, it follows again every session not yet
  forgotten; as it shuts down, the browsers' event streams end, so it
  stops at once.
- **The client of Comm Head** (`pinned.go`): every call and stream goes
  through one request (`commHeadRequest`: its access token, and
  `Content-Type: application/json` on every change) and one client per
  pinned certificate, which takes only that certificate, connects to no
  link-local or metadata address whatever a name resolves to, follows no
  redirect, and reaches only https. A call that never left the Console
  (its client refused it, the connection was refused, another certificate
  was presented) is `errNotSent`: a session sent so ends at once, unsent,
  where one whose answer was lost is followed as one Comm Head may have
  taken. Once Comm Head has taken a session, a store that fails to read
  it back is logged, never answered as an error, as the dispatcher would
  start it again; a Comm Head answering `429` is not now, as a busy one.
- `internal/access`: the access token rule both servers follow:
  `OnlyThisComputer(addr)`, `Loopback(host)` and `Require(token,
  handler)`, with the checks on requests from browsers above.

## Invariants

- **A computer has a name**, unique whatever its capitals, and **an
  address**: Comm Head's `https://` address, a host and maybe a port,
  nothing after (`https://10.0.0.59:8443`, not `…/v1`), with the
  fingerprint of its certificate.
- **A computer's access token never leaves the Console** but to its own
  Comm Head, over https to the certificate pinned for it (or http to this
  computer itself): no answer holds it, only `has_access_token`; no call
  follows a redirect; and a new address drops the old token. A token is
  kept without spaces at its ends, as one pasted with a new line would
  otherwise be refused.
- **A health check never holds the Console's lock while it waits** on a
  Comm Head, so one slow computer does not hold up the others. It gives up
  after 10 seconds, and runs to its end even when its caller hangs up. A
  computer removed meanwhile is not found, and one given another address or
  token meanwhile keeps no result. A new address or token drops the last
  health check, which no longer says how the computer stands.
- **A workflow has a name no other workflow has**, whatever its capitals,
  checked as each version is saved, so a new version keeps its own name.
- **Computers are listed by name** as people read them, whatever their
  capitals: "acme" before "Zeta".
- **What the Console reads is read strictly**: a field it does not know, in
  other capitals or given twice, is refused, as Comm Head reads a session.
  What it reads from Comm Head is read leniently, so a newer Comm Head
  never breaks it.

## Decided in the design check

- **Kept in Postgres, or in memory**: `Registry` keeps its rules and
  stores through `computers.Store`; the rest goes straight to the store,
  through the methods the Console declares it needs.
- **A session plays as recorded, or with an agent stepping in**, chosen
  each time it starts, never by default: the second sends the row's plain
  values to a model when a step is handed over. A session as recorded goes
  with no agent, and its Comm Head says it plays as recorded.
- **The Console keeps a session's rows' plain cells only**; its sealed
  cells go to Comm Head, never to the store.
- **One Console** follows its sessions; there are no leases.
- **The token for each Comm Head is kept by the Console**, given when the
  computer is added and never shown back, until ADR 0003 settles how the
  Console proves itself to Comm Head.
- **The Console's own access token** follows Comm Head's rule, until people
  sign in. The rule lives in one small package, `internal/access`, which
  Comm Head now uses too.
- **The health check is the computers' logic, the HTTP call is the
  Console's**: `computers` decides what a Comm Head's health means for a
  session; `console` makes the call. The call is a function, not an
  interface: in tests it is the same function, against a pretend Comm Head.
- **Named "health check", not "check"**, in the route, the code and the
  answers: "check" alone is the driver's check before submit. And **"access
  token", not "token"**: a token alone is an element's, in the driver.

## Where the code is

| File | Holds |
|---|---|
| `cmd/console/main.go` | The program: its commands and settings |
| `internal/console/server.go` | The package's doc; `Config` and `Serve`: listen, answer, shut down |
| `internal/console/routes.go` | Every route and its handler; the access token around them; the security headers; answering errors and reading bodies |
| `internal/console/pinned.go` | The client of Comm Heads: a certificate pinned for each, no link-local or metadata address, no redirect; reading the certificate a Comm Head presents |
| `internal/console/computers.go` | The handlers of `/api/computers`; asking a Comm Head for its health, and `askCommHead`, which every call to a Comm Head goes through |
| `internal/console/vault.go` | The handler of `/api/computers/{id}/vault-test` |
| `internal/console/targets.go`, `web/src/Targets.tsx` | The target check: asked of the computer's Comm Head, and shown step by step on New run and a workflow's page |
| `internal/console/screen.go`, `web/src/Screen.tsx` | A computer's screen: passed on from its Comm Head, each watch kept in the audit log; shown live on the page |
| `internal/console/audit.go` | The audit log: each change kept as it is made, and `GET /api/audit` |
| `internal/console/page.go` | Serving the page's built files |
| `internal/console/models.go` | The Console's clients of the model services, a model found by its name, and the handler of `/api/models` |
| `internal/console/speech.go` | The handler of `/api/speech` |
| `internal/console/draft.go` | The handler of `/api/workflows/draft`: what the model is told, the file out of its code fence, one more try with the format's problems |
| `internal/console/workflows.go`, `agents.go` | The handlers of `/api/workflows` and `/api/agents` |
| `internal/console/sessions.go` | The handlers of `/api/sessions`, an approval's answer among them; `commHeadRequest`, the one request every call to a Comm Head is; `callCommHead`, for a call with a body, and `callCommHeadUpTo` for a larger answer |
| `internal/console/follow.go` | The follower of each session's events |
| `internal/console/notify.go` | Telling a webhook of a run that needs a person or failed |
| `internal/console/fromchat.go` | A chat saved as a recording: its agent's actions made a stopped recording's draft |
| `internal/console/kept.go` | Recordings kept in the store: each change kept in order, a recording made again from them, those left recording stopped at start; the list and the removal |
| `internal/console/recordings.go`, `review.go` | The recordings (the recording note) and the review agent's reading of a draft |
| `internal/console/write.go` | The agent that improves a draft: what it is sent and told, its answer read as operations, the undo |
| `internal/console/trials.go` | Trying a recording's draft: the try route, and a recording's trials as it answers them |
| `internal/console/fixes.go` | The fixes runs suggest to a workflow (ADR 0016) |
| `internal/console/triggers.go` | The handlers of the triggers and their hook, and what the dispatcher asks of the Console (the triggers note) |
| `web/src/api.ts` | The API as the page calls it, with the access token; a session's events read through `fetch` |
| `web/src/App.tsx`, `web/src/route.ts`, `web/src/Icon.tsx`, `web/src/Jump.tsx` | The frame (the sections, the top bar, the theme, the fold), the screen the hash names, the token form; the icons; the jump list |
| `internal/console/setup.go`, `web/src/Setup.tsx` | The key file, `GET /api/setup` and `PUT /api/setup/keys/{id}`; the Setup screen |
| `internal/console/permissions.go` | The pass-through of a computer's permissions |
| `web/src/Talk.tsx`, `web/src/Activity.tsx` | The Talk screen; its list of what was said and done |
| `web/src/Overview.tsx` | The overview's greeting, insight cards, figures, chart, running and recent runs, computers |
| `web/src/Chat.tsx`, `web/src/Reply.tsx` | Ask the agent, a chat run as a conversation, and the box that tells the agent something; an agent's reply, its markdown read |
| `web/src/Vault.tsx`, `web/src/Audit.tsx` | The vault settings of each computer; the audit log |
| `web/src/Overview.css`, `web/src/Runs.css`, `web/src/RunPage.css`, `web/src/Admin.css` | Each screen's own look, in the role tokens only, so dark mode reaches it |
| `web/src/ui.tsx`, `web/src/Logo.tsx` | What the screens share: a screen's head, a status, tabs, the computer picker, input fields, an action run one at a time, times, what the browser keeps, a workflow's steps as an outline; the brand's lockup |
| `web/src/csv.ts` | A rows file read as the Console reads CSV |
| `web/src/follow.ts` | Following a run: the run and its events, for the run's page and a trial on the review |
| `web/src/Trial.tsx`, `web/src/Sample.tsx` | Trying a recording's draft, its progress and result; the row a person types, beside the steps |
| `web/src/Written.tsx` | An agent improving a recording's draft: its changes in plain words with Undo, and what code refused |
| `web/src/Answer.tsx`, `web/src/Fixes.tsx` | The rows a run left for a person, played again; the fixes runs suggest |
| `web/src/Computers.tsx` | The computers, their health and vault, Record and Run, the add and change forms |
| `web/src/Recording.tsx`, `web/src/Review.tsx`, `web/src/Shape.tsx` | Starting a recording, its live panel; the review of its draft; the controls both share (a note, each row, an if's condition, the wraps) |
| `web/src/Recordings.tsx` | The recordings kept, each opening its panel or review, and deleted |
| `web/src/Agents.tsx` | The agent definitions and their editor, and what the model services offer |
| `web/src/Run.tsx`, `web/src/Session.tsx`, `web/src/Sessions.tsx` | Starting a run; one run as it plays (timeline, steer bar, side panel); the runs |
| `web/src/Workflows.tsx`, `web/src/Workflow.tsx` | The workflows, and one workflow's versions and a new one |
| `web/src/Upload.tsx` | A file chosen from the computer, read as text |
| `web/src/main.tsx`, `web/src/styles.css`, `web/index.html`, `web/public` | The page's start, its look, its HTML, and its fonts and icon |
| `internal/computers/computers.go` | `Computer`, `HealthCheck`, `Registry` and its rules: the address, the pinned certificate, the pause of a computer's triggers |
| `internal/access/access.go` | `OnlyThisComputer`, `Loopback` and `Require`: the token, and what only a browser's page would send |

## Tests

- **The routes**, through `net/http/httptest`, with a pretend Comm Head
  (another `httptest` server answering `/v1/health`): adding, listing (by
  name), changing and removing computers; every rule refused, http on the
  network and a link-local address among them, with https and IPv6 taken;
  a computer in use not removed; the token in no answer; the Console's own
  token; a web page's form, another site and a rebound name refused;
  an unknown route; and a health check against a ready Comm Head, one whose
  driver is stopped, one that needs updating, one that refuses the token,
  one that cannot be reached, one that redirects, and a slow one that holds
  up no other; a vault's test against a pretend Comm Head whose vault
  connects, one whose vault refuses, one that refuses the computer's token,
  one that cannot be reached, and a computer the Console does not have;
  a computer's screen passed on whole, larger than any other answer, with
  one watch kept for two pictures, none kept when the computer gives no
  picture, a slow audit write holding up no other computer's picture and
  showing none of its own computer's before the watch is kept;
  a 500 answered with no detail, on the API and the trigger hook, and a
  computer not reached answered 502.
- **The pinned certificate**, against a pretend Comm Head over TLS
  (`httptest.NewTLSServer`): a fingerprint given, in capitals, and one
  pinned as presented, each passing a health check; another certificate
  refused; a new address pausing the computer's triggers, with a trigger's
  record waiting and no session started until it is confirmed; a new
  fingerprint pinned anew; a computer kept at an old http address not
  called.
- **Workflows and agents**: versions saved in turn, one saved from an old
  version refused, each read back; a workflow or a definition that breaks
  a rule not saved; a workflow's name another has refused, added or
  renamed, and a recording saved again saved as its workflow's next
  version.
- **Sessions**, against a pretend Comm Head whose first event stream
  breaks after two events: a session as recorded sent with no agent and
  its rows, its events kept, the stream resumed after the last kept, its
  rows' outcomes, its sealed cells not kept, the computer told to forget
  it, a browser's stream; a busy computer; one with no record of the
  session; the mode checked, and an agent's files and model sent;
  a stop; an approval answered, audited without its words; the list kept
  to its limit; an answered run started even when its audit fails; a
  session whose computer was removed, or not reached, ending `needs_person`,
  the second then asked less often; a run that needs a person notified,
  and one done not, waited for without a sleep; shutting down with a
  browser's stream open.
- **Recordings and their review**: a recording whose Comm Head is not
  reached ending with its steps, at the computer's address as it is now,
  stop ending one it cannot reach, and one stopped let go of; the review
  agent's list read among words with brackets, in a fence under an
  object's key, escaped in a string, after an empty list its words
  mention, an item with a number for an id left out; an answer with no
  list, or none whose items can be read, `502` saying why; at most ten
  kept, and a value that looks secret not sent.
- **Fixes**: one fix of two runs alike, accepted once; a row's value in a
  fix taken as the row's; a step two runs found by its label offered as
  one fix that names it so, accepted, then offered no more, and one found
  by its neighbours no fix.
- **The agent's write**: the agent sent the steps, the sample row and the
  evidence, and the six operations as its only answer; the proven ones
  applied with their numbers, an unproven one refused with a reason, one
  the format has not dropped; the draft's version up once; one undone by
  its number; nothing sealed or secret-looking sent; no agent, no draft,
  no key for the model's service and an answer with no list refused.
- **How a run was played**: a trial with an agent saying its mode, agent
  and harness, its rows with the sealed cell `••••` and never its value,
  each row's result with the step it failed at and the fields its submit
  put again, and how many steps the agent took over; the run's own page
  the same; its computer's screen shown while it plays, and screenshots
  turned off answered `409` saying so.
- **Kept recordings**: a recording stopped, changed in review and saved
  as a workflow, found again after a restart on the same store, listed,
  with the very same draft, its version, when it was made and what it
  was saved as, and no sealed value in what is kept; one left recording
  coming back stopped, saying why; one removed only once stopped, its
  trials kept.
- **A chat saved as a recording**: a chat waiting for the person made a
  stopped recording on its computer, named as asked, its draft a step for
  each action in order, the IBAN the guard sealed a sealed input and never
  its reference, listed and kept saying the chat, and audited; an ended
  chat named after itself; a workflow's run, a chat whose agent did
  nothing, one at a task, and a session not kept refused.
- **Trials**: a stopped recording's draft played as a session of no saved
  workflow, its sealed cells not kept, left out of the runs list unless
  asked for, its computer held by a trial and not a chat, shown on the
  recording with its rows counted and `tried` once every row is done; a
  trial that failed saying its step; a draft changed since its trial not
  tried, and tried again as changed; a try refused while it records, with
  no draft, on a busy computer, or with rows, a step or a mode it does
  not take; a failed trial notifying no one; what a trial's agent did
  shown as a fix of the draft, accepted into it once, the draft then
  another version.
- **The target check**, against the pretend Comm Head: the saved
  workflow's file and the rows sent to the computer and its answer passed
  on; values that do not fit refused before the computer is asked; a
  computer in use answered `409` with its reason.
- **`internal/computers`**, on its own: what a change does to a computer's
  token and last health check, and a health check of a computer removed or
  moved while it waited; the address rules (https with its fingerprint,
  never http, no link-local or metadata address); a new address or
  certificate pausing its triggers until confirmed.
- **`internal/access`**: which addresses only this computer reaches; a
  request without the token, or with another, refused; the right token
  taken after ten wrong ones, a further wrong one slowed down; the count
  capped; a change not as JSON, another site's call and, with no
  token, a name not this computer's refused.
- **The page**: its files served without the token while `/api` asks for
  it, its script and stylesheet served as JavaScript and CSS on every
  system, whatever Windows' registry says of `.js` (a browser runs a module
  only when it comes as JavaScript), and a page not built saying how to
  build it (files from memory, `fstest`). Its
  code is type-checked and built by `make web`; it was checked by hand in
  headless Chrome against a real Console and Comm Head (the computer, its
  health and its vault shown). Clicking its buttons is checked by hand in a
  browser.
- **The program's settings**: the default address, an address other
  computers reach refused without a token, a token under 32 characters
  refused, and a database refused without its key.
- **By hand, from `curl` on the Mac**: a computer added for the Mac's own
  Comm Head, whose health check says its driver is not running; and one
  for a Windows computer's Comm Head, whose health check says it is ready.

## Weak spots

- **The page has no tests of its own**: `make web` type-checks and builds
  it, and its screens are checked by hand. Its pure functions (the event
  stream's reader, a run's timeline, a chat's transcript, the CSV reader,
  the ticks a wrap takes, an if's condition) could be tested with Node's
  own runner, which reads TypeScript, with no new package; that waits for
  a decision.

- **A Console without `CONSOLE_DATABASE_URL` loses everything when it
  stops.**
- **A workflow's name is checked by the Console, not the store**: two
  Consoles saving into one database at the same moment could both take a
  name.
- **A session's events reach a browser only through the Console's
  store**: they wait for the follower to keep them, a moment after Comm
  Head writes them.
- **One access token for everyone** calling the Console, until people sign
  in; one per Comm Head, sealed in the Console's store.
- **A certificate pinned on first use is only as good as the comparison**:
  a person who adds a computer without its fingerprint, and does not
  compare the one answered with what `commhead fingerprint` printed,
  trusts whatever answered at that address then.
- **Wrong tokens are counted by the caller's address**: behind a proxy
  that hides it, everyone's wrong tokens are slowed down together, though
  the right one is always taken; and past 10,000 addresses in a minute a
  new one is not counted. The token's length (32 characters or more) is
  what keeps it from being guessed.
- **A recording is kept in the store**, each change to it in order, with
  no sealed value, and made again from it (`recordings.Restored`) when it
  is read after the Console let it go from memory (a day after it
  stopped) or restarted; one the Console left recording comes back
  stopped with the steps kept, at most a second's actions lost, saying
  so. A sealed sample value a person typed into the review's value
  control is kept as its reference, so the recording made again puts the
  reference there.
- **A reference a recording captures is page text**: a page may put
  `⟪app-password⟫` in a field the person typed into. Each captured action
  is taken as a chat's is before it is kept: a value holding a reference
  is the field's sealed input, a reference in an element's name a hidden
  value, so neither a vault secret nor a sealed column is ever named by a
  page, live or in the recording made again.
- **A computer kept with an http address**, from before Comm Head served
  only https, is not called until it is given its https address and
  fingerprint.
