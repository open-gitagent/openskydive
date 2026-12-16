# Architecture

## The pieces

```
 Browser ──HTTP──▶ Console (one container)                       Computer (one installed package)
                   ┌───────────────────────┐   HTTPS request      ┌─────────────────────────────┐
                   │ UI (static, built)    │   + SSE events       │ Comm Head  :8080 (https)    │
                   │ Go backend:           │ ───────────────────▶ │  · sessions, recording      │
                   │  computers, workflows,│   its certificate    │  · runs the workflow        │
                   │  recordings, sessions,│   pinned, its token  │  · starts gitagent, driver  │
                   │  triggers             │ ◀─────────────────── │  · guards every tool call   │
                   │ Postgres              │                      │  · reads secrets by name    │──▶ the vault (Azure or AWS)
                   │ (vault secrets by     │                      ├─────────────────────────────┤      (the machine's identity, read only)
                   │  name; tokens sealed) │                      │ gitagent (Rust harness)     │──▶ the model service's completions
                   └───────────────────────┘                      ├─────────────────────────────┤      (connector:name, key from the vault)
          another system ──signed call──▶ /hooks                  │ desktop-driver (Go, MCP)    │◀── browser extension (native messaging)
                                                                  └─────────────────────────────┘
```

- **Console**: the only thing people use. A Go backend serving the built UI,
  shipped as one Docker container. Holds computers, workflows, agents,
  recordings, sessions, triggers and the audit log in Postgres.
- **Comm Head**: runs on each computer, listens on its address over https
  alone, with a certificate of its own whose fingerprint the Console pins,
  and answers only calls carrying its access token (ADR 0003). It takes a
  session from the Console, runs it, and streams events back over HTTPS +
  Server-Sent Events (no WebSockets: some enterprises block them, ADR 0002).
- **gitagent**: the agent harness, on the computer, calling the model
  service's completions with the model the agent's definition names, as
  `connector:name` (`openai:gpt-5.5`). Where it is not installed, or an
  agent definition asks for it, Comm Head runs the agent's loop itself
  over the same completions: its own loop (ADR 0015). A definition may
  also ask for the live harness: that loop over one open connection to a
  real-time model (ADR 0019).
- **desktop-driver**: reads and acts on the computer's apps (MCP over
  stdio). In a browser it reads and acts through the page itself when the
  browser's extension is there, which the browser links to it by starting
  the driver's program as its native messaging host (ADR 0014); without
  it, through accessibility as everywhere else.
- **Vault**: Azure Key Vault or AWS Secrets Manager holds the secrets a
  workflow needs (an app's password, say); Comm Head reads them by name on
  the computer, and they never reach the Console (see [Secrets](#secrets)).

One package installs the three programs on a computer (not one binary):
Comm Head is the service; it starts and supervises the driver, and starts
gitagent for each step or chat it hands over (ADR 0001).

## Repository layout

```
cmd/
  console/          main for the Console backend
  commhead/         main for Comm Head (serve, fingerprint, version)
  desktop-driver/   main for the driver (mcp, browser-host, version)
  openskydive/      one file for a person's own Windows computer: unpacks the programs and the page it holds, and starts them
internal/
  protocol/         the wire between Console and Comm Head: session payload, events, version (one package both sides import)
  computers/        name, Comm Head's address, token and pinned fingerprint, health check  ─┐
  workflows/        the workflow file: model, validation, binding                         │ core logic:
  recordings/       recording events → a draft workflow; suggested fixes (Heal)            │ no HTTP, no SQL,
  sessions/         session = computer + workflow + rows; lifecycle on Comm Head           │ tested on their own
  guard/            permissions, the agent's rules, sealed values, checks before submit    │
  triggers/         another system's signed calls, their records, callbacks, the dispatcher│
  agents/           agent definitions: load and check (agent.yaml, SOUL.md, RULES.md)     │
  runner/           plays a workflow's steps on the driver; hands the agent only steps that need it ─┘
  model/            the one client of the model services, a connector each: what one offers, a completion (with usage, tools it may call)
  speech/           the one speech client: a spoken clip into its words, for the microphone in a chat's message box
  vault/            secrets by name: Azure Key Vault, AWS Secrets Manager, a development vault; values go only to the guard
  store/            Postgres repositories and migrations (pgx), and the same in memory
  access/           the access token both servers ask for, and the checks that keep a web page from calling either
  console/          Console HTTP: routes.go, one handler file per resource, SSE to the browser
  commhead/         Comm Head HTTP: routes.go, handlers, its certificate, process supervision, the agent's harnesses
  desktop/          the driver: tools, element model, the check before submit, recording
    browser/        its link to the browser extension: the native messaging host, the socket, the calls
    windows/ macos/ linux/   one backend per system
    conformance/    the tests every backend passes on a real desktop
  arch/             no code: tests of the rules below
agents/
  operator/         the operator agent: agent.yaml, SOUL.md, RULES.md (reviewed like code)
extension/          the browser extension, for Chrome, Edge and Firefox (plain JavaScript)
web/                Console UI
testapps/
  bank/             the bank app (web, go run ./testapps/bank), its Java form for the Java bridge (java BankAccountControls.java, by hand), the bank workflow and its rows, for end-to-end runs
deploy/
  console/          the Console's Dockerfile, its compose file with Postgres, and their test
  release/          a computer's package per system: release.sh, install/start/uninstall scripts, the Linux test;
                    and for one person's own computer, the Mac app and its .dmg (macos-app.sh) and the one-file Windows program (windows-exe.sh)
  quickstart/       one command that starts the Console and Comm Head on one computer, with the computer added and a live agent ready
  gitagent/         gitagent built from its pinned source, patched
docs/
```

Rules: handlers only translate HTTP to calls on the core packages; core
packages know nothing of HTTP or SQL; `store` is the only place with SQL;
`protocol` is the only shared wire format; `model` is the only package that
calls a model service, and `speech` the only one that calls the speech
service; `vault` is the only package that reads secrets, and only Comm
Head imports it; code for one system lives in files named for it
(`_windows.go`, `_darwin.go`, `_linux.go`) or behind the driver's backend
interface.

`internal/arch` checks the ones the compiler does not, on every system in
CI: a core package imports no `net/http` (nor a package below it, nor the
module's own HTTP packages: `access`, `model`, `speech`, `vault`, `console`,
`commhead`), no SQL package and not `store`; only `store` imports a SQL
package; only Comm Head imports `vault`; only the programs in `cmd/` import
a server; nothing outside the driver imports its insides; a file that
imports one system's calls or builds for one system by its build line is
named for it; no package but `model` names a model service's address; and
the install scripts name the extension the
package ships. That handlers only translate, and that `protocol` alone
carries the wire, are kept by review: the servers cannot import each other,
so what they share goes through `protocol`.

Each core module is deep: a small interface with its behaviour behind it,
tested through that interface. A seam gets an interface only where something
varies across it: the driver (one backend per system), the store (Postgres,
and an in-memory adapter for tests) and the vault (Azure Key Vault, AWS
Secrets Manager, the development vault, and a pretend vault in Comm Head's
tests). Elsewhere a module is a plain package until a second adapter exists.

### Where the routes are

Each server has one `routes.go` that lists every route and the handler it
calls, with the standard library's router (`net/http` `ServeMux` patterns such
as `GET /api/computers/{id}`), so the whole API reads in one place. Handlers
sit beside it, one file per resource:

```
internal/console/
  routes.go         every /api and /hooks route → its handler; the token, the audit and the error answers wrapped here
  server.go         the server itself: config, start, shut down
  page.go           the built UI, served
  computers.go      /api/computers: add, change, confirm, remove, health check, vault settings, screenshots setting
  pinned.go         reaching a computer's Comm Head: https, its certificate checked against the pin
  vault.go          /api/computers/{id}/vault-test
  screen.go         /api/computers/{id}/screen and its stream, each watch audited
  targets.go        /api/computers/{id}/targets, the target check
  workflows.go      /api/workflows; draft.go, the draft from words; fixes.go, the fixes runs suggest
  recordings.go     /api/recordings; review.go, the review agent's reading of a draft
  sessions.go       /api/sessions: start, list, events (SSE), stop, answer, steer
  follow.go         following each session's events from its Comm Head into the store
  notify.go         telling a chat webhook of a run that needs a person or failed
  agents.go         /api/agents; models.go, what the model services offer
  speech.go         /api/speech: a spoken clip into its words
  audit.go          the audit log, and /api/audit
  triggers.go       a workflow's triggers, their signed calls (/hooks), the dispatcher's Console side
internal/commhead/
  routes.go         every /v1 route → its handler; the Console's token checked around them
  commhead.go       the server: listen over https, start the driver and the sessions, shut down
  cert.go           its certificate: made once, kept, and its fingerprint
  keep.go           the files it keeps, readable by its own user alone
  sessions.go       /v1/sessions: take, events (SSE), stop, answer, steer, forget
  play.go           what a session plays: its workflow, through the runner and the guard; or its instruction, as a chat
  recordings.go     /v1/recordings and its events
  health.go         /v1/health
  screen.go         /v1/screen and /v1/screen/stream: the screen for a person watching
  rtc.go            /v1/screen/rtc: the screen as video over a WebRTC connection (ADR 0020)
  video_*.go        the screen captured and encoded as video, per system
  targets.go        /v1/targets: the target check, read-only
  vault.go          /v1/vault and /v1/vault/test
  settings.go       /v1/settings: screenshots on or off
  supervise.go      starts and restarts the driver; lists its tools
  child.go          one start of the driver: its hello, its calls, stopping it
  agent.go          the session's agent: which harness runs it, its rules, its tool calls → guard → driver, a chat's loop
  did.go            what the agent did for a step or a chat's task, kept as a recording's actions
  gitagent.go       gitagent for a step or a whole chat, spoken to with its own protocol
  ownagent.go       Comm Head's own loop: the agent's turns over its model's completions with the driver's tools
  livetalk.go       the live harness: the same turns over one open connection to a real-time model
  input_<system>.go how long ago the mouse or keyboard was last used, which hands a chat's computer back to the person
```

## The agent

The agent's definition lives in this repo under `agents/<name>/` and is
reviewed like code. The Console keeps the versions it knows (from the repo, or
edited on its Agents screen) and sends the definition with each session; Comm
Head writes it to a fresh folder for that session and starts gitagent there.
A computer therefore never needs git access, never needs reinstalling when an
agent's instructions change, and every session runs exactly the version it was
sent. Workflows are not part of the agent folder: they are in Postgres and go
in the payload separately.

The folder holds three files, which `internal/agents` checks before gitagent
sees them (`docs/modules/agents.md`):

```
agents/operator/
  agent.yaml        name, version (a label), description: nothing else (the harness is chosen in the Console)
  SOUL.md           its standing instructions
  RULES.md          hard rules, kept apart so they are easy to review
```

- **The model** is not in the folder: the session names it as
  `connector:name`, and Comm Head gives gitagent that name, so one
  definition can run on a different model per environment.
- **The tools** are not in the folder either: Comm Head offers gitagent the
  driver's tools on gitagent's own pipe, so every call passes the guard, and
  turns gitagent's own tools off (`docs/modules/gitagent.md`).
- **Its limits are code, not words**: whatever its instructions or a page
  it reads say, the guard holds the agent to its own rules: no shell,
  terminal or script, by its path or by a name on the path; addresses only
  to a browser; keys only into what a read showed and never a terminal,
  known by what its read shows; an upload, or anything in a file dialog,
  only once a person approves it; a sealed value typed only into the
  element of the step handed to it; and nothing finished, sent or deleted
  but on that step (the guard note).
- **No hooks**: gitagent would run them as shell scripts on the computer.
  `RULES.md` guides the model; the guard enforces.
- **Memory is off**: gitagent's memory, learning and skills are turned off.
  A lesson the agent learns is to come back as a proposed change for a
  person to accept (ADR 0009); none of that is built yet.

## Calls to the model services

- **gitagent → the model service**, from the computer: the agent's own
  model calls. gitagent knows the services by their connector's name;
  Comm Head gives it the session's model as `connector:name`, the key,
  read from the computer's vault (`<connector>-api-key`, such as
  `openai-api-key`, ADR 0004), as `<CONNECTOR>_API_KEY`, and the service's
  address when one is set (`COMMHEAD_OPENAI_URL`, `COMMHEAD_LYZR_URL`:
  https, a host and the service's version alone). No code of ours makes
  the call.
- **Comm Head → the model service**, through `internal/model`, for an
  agent in its own loop (ADR 0015): where gitagent is not installed, or
  the definition asks for it, Comm Head runs the agent's loop itself, each
  turn a Chat Completions call offering the driver's tools, with the same
  key. An agent in the live harness (ADR 0019) talks to a real-time model
  over one open connection instead, kept for the whole chat.
- **Console → the model service**, through `internal/model`: drafting a
  workflow from a task in words, the review agent's reading of a
  recording's draft and an agent's improving of one (a completion each,
  from the model the person chooses), and listing what each service
  offers for the Agents screen. A key for each connector comes from the
  Console's environment (`CONSOLE_OPENAI_KEY`, `CONSOLE_ANTHROPIC_KEY`, `CONSOLE_LYZR_KEY`, and
  their addresses) and is never logged (`docs/modules/model.md`).
- **Console → the speech service**, through `internal/speech`: a clip a
  person spoke into a chat's microphone, for its words, at the OpenAI
  connector's address with its key (`CONSOLE_OPENAI_KEY`); nothing of it
  is kept (`docs/modules/speech.md`).

## Secrets

Passwords and keys a workflow needs (an app's sign-in, say) live in the
organisation's vault, Azure Key Vault or AWS Secrets Manager: never in Postgres, a
workflow, a row or a session's payload.

- **By name only.** A step refers to a secret by its name, written
  `⟪ebs-password⟫` (letters, digits and `-` only, as Azure allows), and
  only as a value to type or check: never in an address, a path, keys or a
  window's title. The name sits in the workflow the Console keeps, and Comm
  Head reads the names from the workflow a session plays. A model's key
  (`<connector>-api-key`) is never a workflow's to name.
- **Read on the computer, at the start of a session.** Comm Head reads each
  named secret from the vault and hands it to the guard as a sealed value.
  The driver types it into the app's field; it goes nowhere else: not to
  the model, the events, the logs or the Console. A secret that cannot be
  read stops the session before its first step, naming the secret and
  never its value.
- **Signing in as the machine.** On an AVD, Comm Head uses the machine's
  managed identity, given read access to the secrets only (the "Key Vault
  Secrets User" role); on an EC2 machine, its instance role. No key is
  installed. A computer elsewhere (the test VM, a laptop, Amazon WorkSpaces)
  uses an app registration's credentials or an access key from its
  environment instead.
- **Which vault, set from the Console or on the computer.** The Console's
  Vault screen sends a computer what is not secret (the kind, an Azure
  vault's address or an AWS region, the ids, how it signs in), which Comm
  Head checks is Azure's or AWS's own before it uses it; a key is set only
  on the computer (ADR 0010).
- **Managed in the organisation's cloud.** Its admins add, change and
  rotate secrets there; the Console never writes them. Each session reads
  them afresh, so a rotated password is used from the next session on.
- **No SDK.** Azure's REST API (a token, then the secret), or AWS's (each
  request signed with Signature V4), with the standard library.

Comm Head's configuration, from its environment (its own settings,
`COMMHEAD_ADDR`, `COMMHEAD_TOKEN` and `COMMHEAD_SESSIONS`, are in
`docs/modules/commhead.md`):

| Variable | Means |
|---|---|
| `COMMHEAD_OPENAI_URL`, `COMMHEAD_LYZR_URL` | A model service's address for the agent, when it is not at its usual place: https, a host and the service's version alone (`/v1`, `/v4`) |
| `COMMHEAD_VAULT` | `azure` or `aws`; `env` for the development vault and `local` for a file of keys (`COMMHEAD_VAULT_KEYS`), each on an address of this computer alone; or not set for no vault |
| `COMMHEAD_VAULT_URL` | The vault, such as `https://<name>.vault.azure.net` |
| `COMMHEAD_AZURE_CLIENT_ID` | With a managed identity: which one, when the AVD has several. With app credentials: the app registration |
| `COMMHEAD_AZURE_TENANT_ID`, `COMMHEAD_AZURE_CLIENT_SECRET` | App credentials, only outside Azure; never logged |
| `COMMHEAD_AWS_REGION` | AWS Secrets Manager's region, such as `eu-west-1` |
| `COMMHEAD_AWS_ACCESS_KEY_ID`, `COMMHEAD_AWS_SECRET_ACCESS_KEY` | An access key, only off EC2 (Amazon WorkSpaces among them); never logged |
| `COMMHEAD_SECRET_<NAME>` | With `env`: a secret's value, its name in capitals with `-` as `_` (`COMMHEAD_SECRET_OPENAI_API_KEY`) |

They start with `COMMHEAD_`, so none reaches the driver or the apps it opens
(see `docs/modules/vault.md`).

## APIs

Console (browser → Console), every `/api` route asking for the access token;
a change sent as `Content-Type: application/json`, and a call from another
web page's origin refused (`internal/access`):

| Route | Does |
|---|---|
| `GET/POST /api/computers`, `GET/PUT/DELETE /api/computers/{id}` | Computers: name, https address, access token, pinned fingerprint (`cert_sha256`); each answered with the session in use there; one in use is not removed |
| `POST /api/computers/{id}/confirm` | A person has checked a changed address or certificate: its triggers play again |
| `POST /api/computers/{id}/health-check` | Reach its Comm Head, report version and health |
| `PUT /api/computers/{id}/vault`, `POST /api/computers/{id}/vault-test` | Its vault settings, nothing secret, sent to its Comm Head; ask its Comm Head to test its vault |
| `GET /api/computers/{id}/permissions`, `POST /api/computers/{id}/permissions/{name}` | What its system lets the agent do, and asking the person there for one: both asked of its Comm Head |
| `GET /api/setup`, `PUT /api/setup/keys/{id}` | Which model services the Console has a key for; a key a person enters for `openai` or `anthropic`, checked with the service and kept in the Console's key file |
| `PUT /api/computers/{id}/settings` | Its screenshots on or off, sent to its Comm Head, which keeps them; between sessions only |
| `GET /api/computers/{id}/screen` | A picture of its screen, live; each watch kept in the audit log |
| `GET /api/computers/{id}/screen/stream` | Its screen as it changes, one answer that stays open; the watch kept in the audit log |
| `POST /api/computers/{id}/screen/rtc` | Its screen as video: the offer and answer of a WebRTC connection from the browser straight to the computer; the watch kept in the audit log |
| `POST /api/computers/{id}/targets` | The target check: how its screen shows each step's target of a saved workflow now; nothing is played |
| `GET/POST /api/workflows`, `GET/PUT /api/workflows/{id}`, `GET /api/workflows/{id}/versions/{n}` | List, save, version workflows; a save names the version it changed, `409` when another was saved since |
| `POST /api/workflows/draft` | A first draft of a workflow from a task in words, written by a model, read by the format, never saved |
| `GET/POST /api/workflows/{id}/fixes` | The fixes runs suggested to a workflow, with how many runs needed each; one accepted into its next version |
| `POST/GET /api/workflows/{id}/triggers`, `POST /api/triggers/{id}/rotate`, `PUT /api/triggers/{id}/computers`, `POST /api/triggers/{id}/revoke`, `GET /api/triggers/{id}/records` | A workflow's triggers (the triggers note) |
| `GET/POST /api/agents`, `GET/PUT /api/agents/{id}` | Agent definitions and the model that runs each |
| `GET /api/models` | What each model service the Console has a key for offers |
| `POST /api/speech` | The words spoken in a clip, for a chat's message box (the speech note) |
| `POST /api/recordings`, `GET /api/recordings/{id}`, `POST /api/recordings/{id}/controls`, `POST /api/recordings/{id}/stop` | Record on a computer: its steps as they are captured, the panel's controls, the draft on stop |
| `POST /api/recordings/{id}/accept`, `POST /api/recordings/{id}/review` | Accept a suggestion on a draft; have the review agent read the draft |
| `POST /api/sessions` | Start: computer + workflow version + inputs + rows, played as recorded or with an agent stepping in; or a chat: computer + agent, its first task in words if wanted, and its permission mode, `ask` (the default) or `auto`. A saved workflow that no longer reads under the format's rules is `400`, naming each line to fix and saying to save it as a new version (so is a trigger made on it) |
| `GET /api/sessions?limit=N&workflow=W`, `GET /api/sessions/{id}` | The newest sessions (200 unless asked, at most 1000), of one workflow when `workflow` is given, without their rows; one with its rows' outcomes |
| `GET /api/sessions/{id}/events` | Live events (SSE), from the store as the Console keeps them |
| `POST /api/sessions/{id}/stop`, `.../answer`, `.../steer` | Stop it; a person's answer to an approval it asked (`run.approve`); steer it (pause, resume, one step, skip a row, tell the agent, stop the agent's task) |
| `GET /api/audit` | The audit log, the newest first |
| `POST /hooks/triggers/{id}`, `GET /hooks/triggers/{id}/records/{record}` | Another system's signed calls: no Console token, a signature instead; a call sent again answers its records as duplicates |

Comm Head (Console → computer), over https alone, every route asking for
the access token:

| Route | Does |
|---|---|
| `GET /v1/health` | Version, protocols it speaks, driver and gitagent state, vault, screenshots |
| `GET /v1/screen` | A picture of the screen for a person watching; never given to a session or a model |
| `GET /v1/screen/stream` | The screen as it changes, each changed picture a JPEG in one answer that stays open; for a person watching alone |
| `POST /v1/screen/rtc` | The screen as video: answers a browser's offer of a WebRTC connection and sends an H.264 track over it; 501 where the system has no video |
| `POST /v1/targets` | The target check: a workflow's targets looked for on the screen as it is, through a guard that lets only reads go; refused while a session or a recording runs |
| `POST /v1/sessions` | Take a session: `{agent_id, agent (the definition's files), workflow, rows, permissions}`; the workflow names its secrets |
| `GET /v1/sessions/{id}/events` | Event stream (SSE): steps, tool calls, approvals, messages, results |
| `POST /v1/sessions/{id}/stop`, `.../answer`, `.../steer` | Stop; a person's answer to an approval; steer |
| `DELETE /v1/sessions/{id}` | The Console has saved every event: forget the session |
| `PUT /v1/vault` | Take the Console's vault settings, nothing secret, and keep them for the next start |
| `POST /v1/vault/test` | Sign in to the vault and check it allows reads; nothing is read back |
| `GET /v1/permissions`, `POST /v1/permissions/{name}` | What the system lets Comm Head do (Accessibility, Screen Recording); have it ask the person there for one |
| `PUT /v1/settings` | Take the computer's settings (screenshots on or off) and keep them, the only copy; refused while a session runs |
| `POST /v1/recordings`, `GET /v1/recordings/{id}/events`, `POST /v1/recordings/{id}/stop` | Record the person's actions, streamed as they come |

Both sides speak protocol version 2 (`protocol.Version`), and each says
plainly when the other speaks another.

## Data (Postgres, Console only)

computers · agents and their versions · workflows and their versions ·
sessions and their events · triggers and their records · the audit log
(migrations `001` to `011`, `docs/modules/store.md`). Secrets of the vault
are kept by name only; their values are never stored here, nor a row's
sealed cells. What the Console does keep that is secret (each computer's
Comm Head access token, each trigger's two secrets, and a trigger record's
fields until it ends) is sealed with AES-GCM under `CONSOLE_KEY`, each
bound to its own row (a computer's token to its id, its address, its
pinned certificate and whether its triggers are paused), so a value copied
to another row, or a row changed under it, does not open. Values sealed in
an older form are sealed anew as the migration that changes the form
applies, in its transaction (`sealing`, migrations 009 and 011). Each
computer keeps its pinned certificate fingerprint and whether its
triggers are paused (migration 010). Without `CONSOLE_DATABASE_URL` the Console keeps the same
in memory.

## Decisions

| ADR | Decision | Status |
|---|---|---|
| [0001](adr/0001-one-package-on-each-avd.md) | One package on each computer; Comm Head supervises the driver and starts gitagent | accepted |
| [0002](adr/0002-http-and-server-sent-events.md) | HTTP requests and Server-Sent Events between the Console and Comm Head | accepted |
| [0003](adr/0003-authenticating-the-console.md) | Comm Head is reached over https, its own certificate pinned, with an access token | accepted |
| [0004](adr/0004-the-models-key-is-read-from-the-vault.md) | The model's key is read from the computer's vault | accepted |
| [0005](adr/0005-the-runner-plays-the-steps.md) | The runner plays the steps; the agent takes a step only where the screen differs | accepted |
| [0006](adr/0006-the-guard-sits-between-gitagent-and-the-driver.md) | Every tool call passes the guard before the driver, and the agent's limits are code | accepted |
| [0007](adr/0007-the-agent-definition-travels-with-each-session.md) | The agent's definition is sent with each session | accepted |
| [0008](adr/0008-instructions-come-from-the-definition.md) | The model follows the definition's instructions, not its service's | proposed |
| [0009](adr/0009-memory-changes-only-through-review.md) | Memory changes only through review; a service's own memory is off until a test shows it helps | proposed |
| [0010](adr/0010-secrets-are-read-on-the-computer.md) | Comm Head reads secrets from the vault on the computer, signed in as the computer | accepted |
| [0011](adr/0011-the-consoles-page-is-react-built-by-vite.md) | The Console's page is React and TypeScript, built by Vite | proposed |
| [0012](adr/0012-each-computers-package-is-an-archive-started-at-sign-in.md) | Each computer's package is an archive and an install script, started at sign-in; the Console a container image | accepted |
| [0013](adr/0013-a-trigger-is-a-signed-push-and-a-signed-callback.md) | A trigger is another system's signed push of records, and a signed callback of each one's end | accepted |
| [0014](adr/0014-the-browser-extension-talks-only-to-the-driver.md) | The browser extension talks only to the driver, through native messaging | accepted |
| [0015](adr/0015-an-agent-runs-in-gitagent-or-in-comm-heads-own-loop.md) | An agent runs in gitagent, or in Comm Head's own loop | accepted |
| [0019](adr/0019-a-live-agent-keeps-one-connection-open-to-its-model.md) | A live agent keeps one connection open to its model | accepted |
| [0016](adr/0016-runs-suggest-fixes-a-person-accepts-them.md) | Runs suggest fixes to a workflow, and a person accepts them | accepted |
| [0018](adr/0018-excel-is-recorded-and-played-through-its-automation.md) | Excel is recorded and played through its own automation, a sheet's rows named by a key column's value | proposed |

## Still open

- **Signing**: the programs are unsigned until the company's certificates
  exist (ADR 0012): a computer with Smart App Control, or a Mac's
  Gatekeeper, may refuse them meanwhile, and the release's `SHA256SUMS`
  shows only that a download arrived whole.
- **The Console's own TLS**: it serves plain http; a deployment puts TLS in
  front of it.
- **Secrets**: one Key Vault per environment or one shared, and whether the
  Console should check that a workflow's secret names exist before a session
  starts (it would need list access, not read).
- **Memory proposals** (ADR 0009) are not built.
