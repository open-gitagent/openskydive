# gitagent on the computer

The runner plays a workflow's steps itself. When a step cannot find what it
acts on, because the screen differs from the recording (a renamed window, a
popup in the way, a row on another page), the runner hands that one step to
the agent (ADR 0005). The agent is gitagent, a harness in Rust
(`open-gitagent/gitagent`, tag `v3.0.0`), which Comm Head starts on the
computer for that step, in the session's agent folder. gitagent asks the
model service's completions, with the model the definition names
(`connector:name`, such as `openai:gpt-5.5`) and that connector's key,
read from the computer's vault (ADR 0004). Its only tools are the driver's,
offered by Comm Head on gitagent's own pipe, so every call it makes passes
the guard (ADR 0006).

```
 runner: a step's target is not on the screen
   └─ Agent.Take(step, task) ──▶ commhead: gitagent
                                  ├─ starts `gitagent --ipc` in the agent folder
                                  │    env: OPENAI_API_KEY (from the vault)
                                  ├─ initialize: model openai:gpt-5.5, its own tools off,
                                  │    the driver's tools offered as client tools
                                  ├─ user: the task ─▶ … callback_request (tool) ─▶ guard.Call ─▶ driver
                                  │                    ◀─ callback_response (scrubbed)
                                  ├─ assistant: its words ─▶ message events (scrubbed)
                                  └─ turn_end ─▶ its last line: RESULT {"status": …}
   ◀─ done, or needs a person ── then the runner checks the step's own checks itself
```

## Comm Head's own loop

Where gitagent is not installed beside Comm Head, or the agent definition
asks for it (`harness: own`), the agent runs in Comm Head's own loop
instead (ADR 0015): `ownAgent` in `internal/commhead/ownagent.go`, on a
model of a connector the model client has (`openai`, `lyzr`). Its
instructions are the definition's `SOUL.md` and `RULES.md`, then the same step or chat rules gitagent is given; each turn
is a Chat Completions call (`model.Client.Converse`, the model's name
as its connector knows it) offering the driver's tools as functions; each
call it asks for is answered through the guard by the same code as
gitagent's (`answerTool`), a tool's pictures following in a user message;
and a turn ends when it calls no more tools, its last words read for the
RESULT line. A step's conversation is its own, a chat's lasts the whole
chat; one turn takes at most 60 completions. Each completion is sent the
newest picture alone, older ones each replaced by a line saying so, and the
tools' answers, newest first, up to 256 KiB, an older answer replaced by a
line saying it was left out (`trim`): every message is sent again with
every completion, so a few screenshots would otherwise make each one
megabytes, until the service refused the chat. A session without gitagent
says, in a message, that its agent runs in Comm Head's own loop. The chat's
loop (`chatLoop`: waiting for the person, what they told, their stop) is
shared by both.

## Interface

**`internal/runner`**:

- `Agent`, what the runner hands a step to: `Take(ctx, Task) (Taken,
  error)`. A `Task` is the row, the step's id, and the step in words, in
  the guard's form (a value the guard holds, found on the screen among
  them, as its reference): its action, its guide, what
  it does (`put "⟪erp-pin⟫" in the textbox "Password" in the window "Sign
  In"`), its checks, why the runner could not do it, and the recorded
  steps around it: up to six played before it and six still to come
  (`Workflow.Around`), each its id and action; and its target and, for a
  set, its own value in the guard's form (`Value`, `"⟪erp-pin⟫"`), whose
  references are the only sealed values the guard lets the agent type.
  `Taken` says whether the agent did it (`Done`) and, when not, why in its
  words.
- **The step's rules**, which each harness adds to the agent's own: read
  the recorded steps first; when the screen is not yet where the step
  can be done (a form not moved on to its page, a field it needs first),
  do what a person must to get there, then the step, with values only
  from the step, the recorded steps or a person, never made up (a value
  none gives is a person's to give); never do a step still to come;
  never finish, send or delete what the workflow works on unless that is
  the step; say each thing done besides the step. The runner still
  checks the step itself once the agent says it is done. What the rules
  say the computer refuses, the guard's agent view refuses in code
  (`guard.Agent`, the guard note): an action that may finish, send or
  delete off the handed step's element, a sealed value the step does not
  name, and shells and terminals; the
  rest (no step still to come, no value made up) is the agent's to keep,
  and a fix is held to it by `recordings.Heal`.
- `Play(ctx, d, a, w, b, emit)`: `a` is nil when the session has no agent;
  a step that loses its target then fails as before.
- The hand-off: a step the agent could put right on the screen goes to
  it: its target not on the screen, a set that did not take, or a click
  the driver says did not reach its element (`reached: false`, as one that
  landed on something over it), each after the runner's own repairs;
  never a check that does not hold, a call the guard refused, a
  person's no, a driver that stopped, an ambiguous target (several
  elements alike: a draft to fix, never a guess), a stop or a limit. The
  runner writes a `step_handed` event as it hands the step over, and a
  `message` event as it gets it back, however it comes back. Once the agent says done, the runner
  checks the step itself: a set's field holds its value (a sealed value
  by its reference, as the guard scrubs a read; in a password field,
  whose value is never read, the agent's own fill of it must be among
  what it did, or the step fails), a click's or press's after checks hold, a
  find's target is there (and its value is captured), a wait_for's target
  shows or is gone. A step that acts whose window is still not there is
  checked in the front window, where the agent acted (a window titled
  otherwise); a find or a wait_for must show in its own window, as it acts
  on nothing. A step the agent did not do, or did but whose checks fail,
  fails. A step it did and the runner checked writes an `agent_did`
  event: each of the agent's clicks (with their button and count), field
  fills and keys, in order, as a recording keeps a person's actions, its
  element named by what the agent's read of the window gave for its token
  (`did.go`: the window as a step names it, the element's role, name,
  id, label and placeholder; a value as the guard scrubs it, a sealed or
  found value as its reference; an action given `expect` as one that may
  submit). What the agent did is kept whole or not at all: once it makes an
  action no step can say (keys typed with `type_keys`, a paste, a batch, a
  click on a point or with modifiers, an action on an element no read
  named), nothing is kept for that step and no fix is offered, as one
  that left the action out would miss a step the agent needed. A call the
  guard or the driver refused did nothing, and is not kept. The Console
  offers them as a fix to the workflow, which a person accepts or not.
- **A person's message** from the run page (`person_message`) stops the
  agent's next tool call before it is made: its answer says the call was
  not made and gives the message, as "A person watching this run says:
  ...", once, hidden as the rest of the answer is, so the agent reads it
  before it acts again, not one action late. One sent while a call runs
  comes with that call's answer. The steps of a `run_batch` already sent
  play on: the driver is not asked between them.

**`internal/commhead`**: `gitagent`, a `runner.Agent`:

- One `gitagent --ipc` process per step handed over, in the session's
  agent folder, given at most 90 seconds; a turn that ended before then
  counts, however slowly gitagent then exits. Its environment holds only
  what it needs (`PATH`, the temp and system folders, the language, the
  model's key as `<CONNECTOR>_API_KEY` and, when Comm Head was given the
  service's address, `<CONNECTOR>_BASE_URL`), never Comm Head's settings; its home
  folder is one of its own, so it reads no settings of the person's
  (`~/.gitagent`).
- `initialize` sets the model as the definition names it, turns gitagent's own tools
  off (`replaceBuiltinTools`), offers the driver's tools, as the driver
  lists them, as client tools, and allows those alone (`allowedTools`), so
  no tool from anywhere else, an MCP server or a plugin, skips the guard.
  As released, gitagent applied these only to the tools it offers: a call
  naming `exec`, `read_file` or `write_file` still ran its own shell and
  file tools. `offered.patch` makes a call of a tool not offered get the
  error result gitagent gives a tool it does not know ("Unknown tool
  `exec`. Available tools: ..."), and run nothing; a model may name any
  tool, by mistake or because a page it read told it to.
- The model's key is a value the guard hides but never swaps in
  (`guard.Rules.Hidden`), so it is hidden in every event, tool result,
  error and log line, should gitagent, the model or the screen ever show
  it.
- Each tool call comes as a `callback_request` and goes through
  `guard.Call`; its answer goes back as the driver's text, scrubbed.
- Each `assistant` message becomes a `message` event, through the guard.
- At `turn_end`, what the turn used of the model (its `metadata.usage`:
  tokens in and out, requests, the cost when gitagent knows the model's
  price) is written as a `usage` event of the step's row; a turn that used
  nothing writes none.
- At `turn_end`, the last line of the agent's last words that starts
  `RESULT ` says `{"status": "done"}` or `{"status": "needs_person", "why":
  "…"}`; a turn with no such line is not done, and its reason quotes the
  first line the agent said ("I couldn't pick the country: …"), clipped to
  200 characters.

**A chat** (`gitagent.Chat`): a session with an agent and no
workflow. One `gitagent --ipc` process for the whole chat, so the agent
remembers its earlier turns: the instruction is its first `user` message,
written first as a `person_message` event, or, with none, the chat starts
with `agent_waiting` and the person's first message; each turn ends with an
`agent_waiting` event, and the person's next message (`Session.Next`)
starts the next turn. A message sent while a turn runs stops the agent's
next tool call, as in a workflow's session. A person's stop
of the task (`stop_task`) refuses the agent's next tool call, telling it
the person stopped the task, writes `task_stopped`, and sends gitagent
`abort`, which ends the turn at its next step without an error, the
conversation kept; what the person told it for that task and it had not
read is left unread, `task_stopped` saying so, and the chat then waits as
after any turn. A stop asked after a task's last action, which it never
met, is dropped as the next task starts. Its rules
(`chatRules`, the `systemPromptSuffix`) ask it to do the task, then stop
and say what it did or what it needs, to give `expect` with an action
that may send, submit, save or close, called alone, which the chat's
permission mode may have a person approve first (guard note), and never
to delete, which the guard refuses in a chat. Once a task's turn ends,
however it ends, what the agent did in it is written as an `agent_did`
event with no step, before `agent_waiting`, for a person to save the chat
as a workflow (recording note): each action that worked, as for a step,
and more kinds, as a person reviews and tries the draft first (an app
opened by its name, as a click in the launcher, or with one page as the
browser opened at it; text typed or pasted into an element, as a set,
typed key by key for `type_keys`; the pointer rested on an element, with
the window as the agent last read it as its evidence, `role "name"` a
line, so the recording keeps it as a step when what came next was not
there before; keys typed into a window, with no element, as a set of
the field that has its focus, as the window's last read showed or the
agent's last action on an element gave it, left out when that is no
field, as a calculator's button; each step of a batch, as a call of its
own: all of one that ran whole, and of one that failed those before the
step the driver says it stopped at, `stopped_at`). Each action in a
browser's page keeps that page's address, as the agent's last read of its
window gave it (the value of its `document`, an http or https address,
its query and fragment left out; one a read cut with `…` is none), so a
recording made of a chat in a page open already starts by opening the
browser at it, as a person's does; an address holding a sealed value's
reference opens nothing. An action no step can
say (a click on a point, keys to a window whose focus is no known field,
an element only a read inside a batch named, as a batch's answer gives
no elements, several pages at once) is left out alone; a task that
acted on nothing writes none; one that cannot be written is logged, and
the chat goes on. A turn past 15 minutes ends
the chat failed, the time it waited for a person's approval
(`Session.Waited`) left out; 30 minutes with nothing said ends it done,
as a chat holds its computer, and an approval waits as long, then is
refused; a person's stop ends it stopped. gitagent waits for each tool's
answer that long plus 90 seconds (`callbackTimeoutMs`), so it never gives
up on a call a person may still approve. gitagent is given 10 seconds to exit once the chat
has ended. A chat with no agent ends failed, saying why.

**A session** has an agent when Comm Head has gitagent beside it (`make
gitagent` puts it in `bin/`), a vault holding its model's key
(`openai-api-key` for `openai:gpt-5.5`), a definition
that keeps the agents module's rules (`agents.Check`), and the session
names its model (`agent.model`; a session sent with none plays
as recorded, and says so). Comm Head writes the session's agent folder (`agent.files`, and
gitagent's settings in `.gitagent/gitagent.yaml`: its sandbox, learning,
memory, skills and hooks off) in a temporary folder, with gitagent's own
output folder beside it (`--out-dir`; its default, `/tmp/gitagent`, is not
on Windows), and removes both when the session ends. A session with no
agent says why in a `message` as it starts, and plays on.

**Comm Head's settings**: a model service's address, when it is not at
its usual place: `COMMHEAD_OPENAI_URL` (`https://`, a host and `/v1`
alone) and `COMMHEAD_LYZR_URL` (`https://`, a host and `/v4` alone;
Lyzr's own when not set, as gitagent does not know it), as the model's
key goes there; any other form stops Comm Head at start.

## Decided in the design check

- **The model's key is a secret in the computer's vault**, named for its
  connector (`openai-api-key`), given only to the gitagent process
  (ADR 0004).
- **The tools come on gitagent's own pipe** (its client tools), not from a
  second MCP process: no process more, no way back into Comm Head to open,
  and nothing of Windows' environment to pass on.
- **One process per step handed over**, so each starts with the step alone
  in its context; 90 seconds at most.
- **gitagent's own tools are off**: it can only act through the driver,
  and only through the guard. Its memory tool is off with them until memory
  proposals come with the Console's store (the agents note).
- **gitagent v3.0.0 is built from source**, with small patches
  (`deploy/gitagent/`): to build and run on Windows, to send a tool's
  pictures to the model, and to run only a tool it offered; for each
  system, by `make gitagent` and CI.
- **gitagent starts no shell**: as released, it starts one for every run,
  even with its own tools off. On Windows that needs bash, which only Git
  for Windows brings, and Windows' pseudo console asks for the cursor's
  place before it shows anything, which gitagent never answers, so the run
  stopped after 30 seconds. The patch starts the shell with the terminal's
  first command instead, which never comes here: a computer needs nothing
  but the three programs.
- **No hooks**: gitagent runs an agent's hooks as shell scripts on the
  computer; the agents module refuses a folder that has them.
- **An ambiguous target is not handed over**: a step that names several
  elements alike is a draft to fix, not a step for the agent.

## Seams to test

- **The hand-off, in the runner**, against the pretend driver and a pretend
  agent: a lost target handed over and done, its checks then holding or
  not; an agent that needs a person; a refused call, a check that does not
  hold, and an ambiguous target never handed over; no agent, as before.
- **`gitagent`, in Comm Head**, against a pretend gitagent (the test
  program run as one, speaking gitagent's protocol): the driver's tools
  offered, a tool call through the guard (a sealed value swapped in going
  out, scrubbed coming back), the agent's words as message events, the
  `RESULT` line read, a turn with none, and one that runs past its limit.
- **The real gitagent**, with its scripted model, which needs no network:
  `TestTheRealGitagentTakesAStep` runs it when `COMMHEAD_TEST_GITAGENT`
  names its program by its full path; passed on the Mac with
  `bin/gitagent` 3.0.0. `TestTheRealGitagentRunsNoToolItWasNotOffered`
  scripts a call of `write_file` and one of `exec`, and checks neither
  ran (without `offered.patch` both did).
- **A session through Comm Head**, against the pretend gitagent: a lost
  step taken by the session's agent, its folder holding the definition and
  gitagent's settings, the PIN and the model's key in no event; a session
  with no agent saying why.
- **A chat**, against the pretend gitagent, which can end a turn and wait
  for the next message, and ends one aborted after a call: two tasks in
  one gitagent session with the chat's rules, a tool call through the
  guard, `agent_waiting` after each turn, and the chat ended done after
  its idle time; a stop of the task, its next call not made,
  `task_stopped` and the chat waiting; what the person told it before a
  stop left unread, never a task; a stop asked after a task's last action
  leaving the next task alone; a chat with no first task waiting for one;
  a chat with no instruction played through Comm Head, waiting first; and an
  instruction played through Comm Head as a chat, its first message
  written. In its own loop through Comm Head, a chat's task kept as one
  `agent_did` of no step before `agent_waiting`: an app opened, a field
  filled with the IBAN the guard found as `⟪found_1⟫` (in no event), a
  hover with the window read before it, a click given `expect` as one
  that may submit; a call the guard refused and one the driver failed
  left out. Each click of a batch that ran whole, of one that stopped
  part-way those before its `stopped_at`; keys typed into a window as a
  set of the focused field its read showed, and left out once a pressed
  button has the focus. The real gitagent through two turns, and through a stopped one
  (`COMMHEAD_TEST_GITAGENT`).
- **Comm Head's own loop**, against a pretend model service and the
  pretend driver: a
  step taken and a chat held; a call with broken arguments and one of a
  tool the driver lacks answered as failed calls; the 60-completion
  limit; a step past its time; a person's stop of a chat's task; the
  model's key in no event; the newest picture alone sent, and old tool
  answers left out past the budget; what the agent did kept with a
  click's button and count, and nothing kept once it made an action no
  step can say.
- **A chat end to end**, by hand: the Console, Comm Head on the Linux
  desktop in Docker with the development vault, the real driver, and a
  small script speaking gitagent's protocol in place of the model.
- **By hand**: a chat on a real model, in each harness.

## Where the code is

| File | Holds |
|---|---|
| `internal/runner/agent.go` | `handOver`: which steps go; the step in words (`task`); the runner's own check after (`confirm`) |
| `internal/runner/runner.go` | `Agent`, `Taken`; `Play` takes the agent |
| `internal/commhead/agent.go` | `agentSetup.agentFor` (the harness, the key, gitagent's folder and settings); the step's and the chat's rules; `agentSession`, what both harnesses share: `hide`, `task`, `stopped`, `answerTool`, `chatLoop`, `writeDid`; `result`, the RESULT line read |
| `internal/commhead/gitagent.go` | `gitagent.Take` for a step and `gitagent.Chat` for a chat, each speaking gitagent's protocol through `start`, `turn` and `end`; `agentEnv` |
| `internal/commhead/did.go` | What the agent did for a step or a chat's task, kept from its reads and actions as a recording's actions |
| `internal/commhead/ownagent.go` | Comm Head's own loop: `ownAgent.Take` and `Chat`, a `conversation` of `turn`s over `model.Client.Converse` |
| `internal/commhead/supervise.go` | `Driver.Tools`: the driver's tools, as gitagent is offered them |
| `internal/commhead/play.go` | A session's agent, given to the runner; `chat`, an instruction played as a chat |
| `deploy/gitagent/` | `build.sh` (the pinned commit, the patches, cargo), `windows.patch` (runs on Windows), `pictures.patch` (a tool's picture reaches the model) and `offered.patch` (only a tool offered runs) |
| `.github/workflows/gitagent.yml` | gitagent built and started on Linux, macOS and Windows |

## Weak spots

- **A screenshot reaches the model only through our patch**: gitagent's
  compat provider, the Chat Completions shape most services take, left a
  tool's pictures out; `pictures.patch` sends them as image parts in a
  user message after the tool messages, and Comm Head passes a result's
  pictures as gitagent's images. The Lyzr connector's `/v4` reads them
  (tried by hand: a test picture's number read back, about 320 more input
  tokens; with none, the agent said it saw none). gitagent asks OpenAI
  through a provider of its own, which the patch does not touch: whether
  a tool's picture reaches the model there is not tried yet. The computer's screenshots setting
  decides whether one is taken at all; the operator's rules have it read
  the screen as text first.
- **A model that cannot read pictures fails after a screenshot**: the
  endpoint refuses the call with the picture in it, and each one after,
  until gitagent drops the old tool output; Comm Head's own loop sends the
  newest picture alone, so it fails until the next completion with none. Nothing detects it yet: for an
  agent whose model reads text alone, turn screenshots off on the
  computers it works on.
- **The patches are ours** until gitagent takes them; the Windows one
  changes how gitagent starts its shell on every system; gitagent's own terminal, core
  and tools tests pass with it. `offered.patch` keeps gitagent's own tools
  away from the model whatever the model names; without it, the guard
  would never see such a call. CI builds gitagent and runs the real
  gitagent test on each system.
- **Comm Head's session tests take seconds**: a step whose target is lost
  is read again five times, a second apart, before it goes to the agent.
- **A step whose window is still not there is checked in the front
  window** once the agent is done: right when the window was only titled
  otherwise, wrong if the agent left another window in front.
- **A password typed some other way fails its step**: a sealed value put
  into a password field with `type_keys` or a paste leaves nothing the
  runner can check, so the step fails though the field may hold it.
- **A call that failed is taken to have done nothing**: the driver's
  refusals say "nothing done", but a click that failed after it pressed,
  or a batch that failed partway, is not kept, and a fix may then miss
  what it did.
