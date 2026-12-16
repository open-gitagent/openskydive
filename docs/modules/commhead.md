# Comm Head

The program on each computer that the Console talks to. It answers the
Console's health check; starts the desktop driver, keeps it running and
passes it tool calls; and takes the Console's sessions, plays their
workflows through the guard, and streams their events (the sessions note,
`docs/modules/sessions.md`, describes those routes).

```
 Console ──HTTP──▶ Comm Head ──MCP over stdio──▶ desktop-driver
                    │  GET /v1/health              (a child process,
                    │  /v1/sessions …              restarted when it stops)
                    ├─ Driver: start, hello, calls, restart, stop
                    └─ play: workflow → runner → guard → Driver
```

## Interface

**To the Console: health, the vault's test, and the session routes the
sessions note lists.**

| Route | Answers |
|---|---|
| `GET /v1/health` | `protocol.Health`: Comm Head's build, the protocol versions it speaks, the system, and the driver's state (`running`, `starting`, `stopped`), with why it last stopped while it is not running; and the computer's vault (`vault`: its kind, address and way of signing in), left out when it has none; and `browsers`, each browser whose extension is connected to the driver, as a running driver last named them to `find_browsers`: each health check asks it again in the background, one ask at a time, and answers at once with the last list, so a driver busy with a recording's reads or a session's step never makes a connected browser look gone; while it has named none since it started, the check waits up to 2 seconds for the ask, and leaves them out after |
| `GET /v1/screen` | A picture of the whole screen, as the driver's `read_screen` takes it: `image/png`, `Cache-Control: no-store`, for a person watching from the Console, never given to a session or a model. `409` when the driver's screenshots are turned off (`DRIVER_SCREENSHOTS=off`), `502` when its answer holds no picture, `503` when the driver cannot be asked within 10 seconds. The driver takes calls one at a time, so a picture waits between a session's steps and never mixes with them |
| `GET /v1/screen/stream` | The screen as it changes, for a person watching: one answer that stays open, `multipart/x-mixed-replace; boundary=frame`, each part a JPEG (quality 70) of a picture that differs from the one before, with its `Content-Length`. A picture is taken with `read_screen` 250 ms after the last, so about two a second, and the driver is free for a session's steps in between; a screen that stays the same sends nothing. It ends when the person goes away or a picture cannot be taken, and answers `409`, `502` or `503` as `GET /v1/screen` does when there is no first picture |
| `POST /v1/screen/rtc` | The screen as video, for a person watching: the body is a browser's offer of a WebRTC connection, `{"sdp"}`, the answer Comm Head's own, `{"sdp"}`, with its addresses in it. The screen then goes over that connection as an H.264 video track, fifteen frames a second at most 1280 pixels wide, until the browser leaves; a connection no browser takes up in 20 s is given up. 409 with screenshots turned off; 501 with the reason where the system has no video to give (ADR 0020) |
| `POST /v1/targets` | The target check (`protocol.TargetCheck`: a workflow as a session gives it, with a session's inputs and rows). The workflow is parsed, fitted and its secrets read as a session's are (`fitted`, which `play` shares), then the runner looks for each step's target on the screen as it is (`runner.CheckTargets`), through a guard given the `read` permission alone, whose events are kept nowhere and which asks no person; `200` with `protocol.TargetsFound`, one `TargetFound` for each step that names a target, each text scrubbed, so a sealed value comes back as its reference. `400` for a body or a workflow that does not fit this computer; `409` while a session or a recording runs, as the screen is then theirs; `504` when it takes longer than 25 seconds, under the time the Console waits; `503` when the driver cannot be asked or a secret cannot be read |
| `POST /v1/recordings` | Starts the recording `{"id"}` names on the driver, `201` (`200` for the one already running); `409` while a session or another recording runs; `502` with the driver's reason when the driver will not start one (its system will not tell the person's input). A session is refused with `409` while a recording runs. A session starts under the lock a recording checks the sessions under, so the two asked for at the same moment never both start |
| `GET /v1/recordings/{id}/events` | The recording's events as Server-Sent Events: `captured`, one per action, then `recording_ended`; resumes after `Last-Event-ID`. A recording no stream has followed for 2 minutes, as the Console that started it is gone, ends by itself, so the computer takes sessions again; a driver that restarted mid-recording has the recording started again, the actions it captures kept after those before (what the person did while it restarted is lost); a driver that says its capture stopped, or refuses to start again, ends the recording, `recording_ended` saying why, and it is never asked again. A value that looks like a secret (`guard.LooksSecret`: a key, a token, a card number), typed into a field the screen does not mark as a password, comes as a password field's: `protected`, with no value; one typed into a workbook's cell (an excel action's cell, key or path) comes as `⟪hidden⟫`. An action keeps the evidence the driver gave with it (`evidence`: the outline around its element and what the action changed, ADR 0017) and the other ways to find its target (`label`, `placeholder`, `text`, `near`); each value in them that looks like a secret (`guard.SecretsIn`) comes as `⟪hidden⟫`, which names no value, and the outline is cut to `protocol.MaxAround` characters and the changes to `protocol.MaxChanges` lines, cut and never refused |
| `POST /v1/recordings/{id}/stop` | Stops it; the field the person was still in is captured, then `recording_ended` |
| `PUT /v1/settings` | The Console's settings for this computer (`protocol.Settings`: screenshots on or off), the only copy: applied at once and kept in the settings file (`settings.json` beside the vault file). The driver holds them and every session's guard asks them on each call; with screenshots off no screenshot is taken for the agent, while `GET /v1/screen` still shows the screen. They change only between sessions: while one runs they are refused, `409`, under the sessions' lock (`WhileIdle`), so a session works with one setting from start to end and none starts halfway through a change. `200` with the settings; `400` for settings Comm Head does not know; `500` when the file cannot be written. Settings that cannot be read at a start leave screenshots off, the safe guess, until the Console sends them again |
| `PUT /v1/vault` | The Console's vault settings for this computer (`protocol.VaultSettings`), opened at once for the sessions that start after and kept in the vault file; `{"kind": ""}` is no vault, kept too. `200` with the vault as health shows it; `400` for settings that cannot work here (a key sign-in with no key set); `500` when the file cannot be written |
| `POST /v1/vault/test` | `protocol.VaultTest`: whether Comm Head signs in to its vault and may read from it (`connected`), and when not, why (`problem`); `200` either way, within 40 seconds. Nothing is read back (the vault note) |
| `GET /v1/permissions`, `POST /v1/permissions/{name}` | `protocol.Permissions`: what the system lets Comm Head, and so the driver it starts, do: `accessibility` (read, press and type) and `screen` (pictures of it). The `POST` has the system ask the person at the computer for the one named, `accessibility` or `screen`, and open the page of System Settings where it is granted, then answers the same; `400` for another name. Only macOS asks for either: on Windows and Linux both are always true. Screen Recording granted while Comm Head runs shows only after it starts again |

Comm Head serves HTTPS alone, with a certificate of its own: at its first
start it makes an ECDSA P-256 key and a certificate it signs itself, and
keeps them beside its settings (`commhead.crt` and `commhead.key`,
readable by its own user alone), the same ever after. The Console knows it
by its fingerprint, the SHA-256 of the certificate as sent, in lower-case
hex, which it checks on every call (ADR 0003). A certificate with half of
itself gone is refused, not made anew, as a new one changes the
fingerprint: a person removes both, and gives the Console the new one.
Every route asks for the access token (`Authorization: Bearer <token>`)
and answers `401` without it; what a request from a browser must also
show is `internal/access`'s, which the Console shares.

**To the computer: the program.** `commhead serve` runs it until Ctrl+C or a
stop signal, logging its certificate's fingerprint as it starts;
`commhead fingerprint` prints the fingerprint, making the certificate first
when there is none, and needs no token, so the install can show it to the
person; `commhead version` prints its build. Its settings come from the
environment:

| Variable | Means |
|---|---|
| `COMMHEAD_ADDR` | The address to listen on; `127.0.0.1:8080` when not set |
| `COMMHEAD_TOKEN` | The access token, at least 32 characters. Comm Head refuses to start without it on any address: every user of the computer, and every web page its browser opens, reaches its loopback address too |
| `COMMHEAD_SESSIONS` | The folder that keeps each session's events; `commhead/sessions` in the user's cache folder when not set. The folder that holds it keeps Comm Head's other files: the vault's and the Console's settings, and the certificate |
| `COMMHEAD_OPENAI_URL`, `COMMHEAD_LYZR_URL` | A model service's address for the session's agent, when it is not at its usual place: `https://`, a host and the service's version alone (`/v1` for OpenAI or a service that speaks its API, `/v4` for the Lyzr connector, whose own address is used when not set), as the model's key goes there (the gitagent note). Any other form stops Comm Head at start, the error showing the address with its password hidden, or not at all when it cannot be read as one |
| `COMMHEAD_VAULT`, `COMMHEAD_VAULT_URL`, `COMMHEAD_AZURE_…`, `COMMHEAD_AWS_…` | The computer's vault, Azure Key Vault or AWS Secrets Manager, as the vault note says; `env`, the development vault of `COMMHEAD_SECRET_…` variables, only on an address of this computer alone (`127.0.0.1`, `::1`, `localhost`). A vault the Console set earlier, kept in the vault file, wins over it at start, as over any other. A kind of vault Comm Head does not know, or settings its vault cannot work with, stops Comm Head before it starts anything |

On Ctrl+C or a stop signal, Comm Head stops taking requests and ends those
under way: each request's context ends, so an event stream waiting for its
session's next event does not hold the shutdown up, and the Console reads
the rest when it connects again. The session running then ends failed,
saying Comm Head stopped, and the driver is stopped.

The driver gets Comm Head's environment without Comm Head's own settings,
so its own (`DRIVER_VERIFY`, `DRIVER_SCREENSHOTS`) pass through and the
access token does not. The driver is `desktop-driver`, found beside Comm
Head's own program (`make build` puts both in `bin/`), as a program started
at sign-in has no useful `PATH`; and gitagent so too. Each is taken by its
exact file name, `desktop-driver.exe` on Windows, never another ending
Windows would run in its place (`desktop-driver.com`).

**The vault** Comm Head reads secrets from is the one the Console last set
(`PUT /v1/vault`, kept in its vault file) or else the one its
`COMMHEAD_VAULT` settings name; each session reads it as it starts.

Health gives `gitagent` `stopped` when it is installed beside Comm Head, and
`""` when not, so the Console can say which harness an agent runs in there:
gitagent is started for each step handed to the agent, not kept running;
without it, the agent runs in Comm Head's own loop (the gitagent
note). Either needs the vault to hold the key of the agent's model. An
agent whose definition asks for the live harness runs in that loop over
one open connection to a real-time model, kept for the whole chat (ADR
0019): it is told the same rules, and to act at once without saying first
what it will do.

**In a chat the agent waits for the person's hands.** Before each of the
agent's tool calls in a chat, Comm Head asks the system how long ago the
mouse or keyboard was last used (`input_darwin.go`, `input_windows.go`;
Linux does not ask yet). Input later than 300 ms after the agent's own
last action is the person's, and while it is newer than 1.5 s the call
waits (`yield`): the agent never acts under the person's hands, and goes
on once they are still. A wait of three seconds is said in the chat. A
person at the computer itself scrolls the chat, clicks its microphone and
looks at other windows while the agent works, so their input alone ends
no task. Only one who keeps using the computer for 30 seconds has it
back: the call is not made, a `task_stopped` event says so, and the turn
ends as a person's stop ends it. A stop asked for during the wait stops
the task at once. The system does not tell a person's input from the
driver's, which is why the agent's last action is the mark; a workflow's
session does not wait this way.
On macOS a touch is a key, a mouse button or the scroll wheel: moving the
mouse alone makes the agent wait for nothing, so a hand resting on it
slows no task. Windows counts a move too, as its system does not
say which it was.

**The talk key starts and stops listening.** On macOS, Fn tapped twice in
a row asks the page that holds the microphone to listen, whichever
program is in front, and the next press of Fn ends it and sends what was
said. Comm Head looks at the key every 15 ms (`talkkey.go`,
`talkkey_darwin.go`): the system gives a key's state, and how long ago a
key that types was last pressed, without leave to watch the keyboard, so
no key a person types is read. A press held longer than a tap, or with
another key, is Fn's ordinary use and starts nothing. The press is
written into the running chat's events as `talk_key`, which the page
follows; with no chat an agent listens in, or no page open on it, the key
does nothing. Windows and Linux have no talk key yet: Fn is not a key
those systems are told of.

**Inside: `Driver`.** The guard reaches the driver only through it, and the
runner only through the guard.

| Call | Does |
|---|---|
| `StartDriver(command, build, log)` | Starts the driver and keeps it running until `Stop`; returns at once. `build` is the version Comm Head gives in its hello |
| `Call(ctx, tool, args)` | One `tools/call`; returns the driver's result exactly as it sent it |
| `State()` | `running`, `starting` or `stopped`, and why it last stopped |
| `Stop()` | Stops the driver for good, and returns once it has |

`Call` waits while the driver is starting or about to be started again, up
to the end of `ctx`. Its errors say whether the call reached the driver;
the two of its own are the runner's (`internal/runner`), which reacts to
them and may not import Comm Head:

| Error | Means |
|---|---|
| `runner.ErrNotSent` | The call never reached the driver: none was running before `ctx` ended (the error says why), Comm Head stopped it, or `ctx` had ended already. Trying again is safe |
| `ctx`'s error | The caller gave up after the call was sent; the driver was told to cancel it (`notifications/cancelled`), so the action may have begun |
| `runner.ErrDriverStopped` | The driver had the call and stopped before it answered (the error gives its reason): the action may or may not have happened |
| Any other | The driver answered with a JSON-RPC error, such as "too many calls waiting" |

A call that reached the driver is never sent again, as the first may have
pressed a button. One that met a driver that had just exited goes to its
next start.

## Invariants

- **One driver at a time**, a child of Comm Head. Its stdin and stdout carry
  MCP and nothing else, a line at most 64 MiB (a longer one gets the
  driver killed and started again); what it writes to stderr goes to Comm
  Head's log.
- **Comm Head's own settings never reach the driver**, and so neither do
  the apps it opens: `COMMHEAD_…` variables, in any capitals, are left out of its
  environment. The Vault module adds its credentials to that list.
- **Running means it said hello.** A started driver is `starting` until it
  answers `initialize`; Comm Head then sends `notifications/initialized`
  and it is `running`. A driver that does not answer within 10 seconds is
  stopped and counts as one that failed.
- **A driver that stops is started again**, after 1 second, then 2, 4, up
  to 30 seconds between tries while it keeps failing; once one has run for a
  minute, the wait goes back to 1 second. Comm Head never gives up, and
  health says why the driver last stopped: the driver's last line on
  stderr since it said hello (the first line of a panic, not its stack;
  never a warning it wrote while starting), with its exit code; or its
  refusal of the hello. Its stderr is a pipe apart from its answers, so a
  warning written as it started can arrive after the hello: the driver
  counts as running only once its stderr has been quiet for 100 ms (at
  most a second), and what came before is dropped.
- **A call reaches the driver at most once.** Every call the driver has and
  has not answered fails as soon as Comm Head sees it exit: at once, or
  within about 2 seconds when an app it opened holds its output open. None
  waits for a reply that will not come. A reply that comes after its call
  gave up is dropped. A call whose `ctx` has ended is not sent. MCP does
  not let a client cancel its hello, so Comm Head never does.
- **Stopping the driver is stopping it alone, never what it started.** The
  driver opens the person's apps (`open_app`); they must outlive a driver
  restart. On Windows a child joins its parent's job object, so the driver
  is never put in one that kills its members.
- **The driver stops cleanly first**: Comm Head closes its stdin, so the
  driver hands back what it holds in the apps and exits; after 5 seconds it
  is killed.

## Decided in the design check

- **Sessions come later.** The plan had this module play one step; but
  reading a workflow is the Workflows module and playing its steps the
  runner's. Sessions, their event file and the event stream come in a module
  right after Workflows, with the runner's first step, so nothing is built
  twice or as a stand-in.
- **No handshake replay.** The old bridge cached the client's `initialize`
  and replayed it to a restarted driver, as a stdio server took one
  handshake per process and the platform was the client. Here Comm Head is
  the only client and the driver answers every `initialize`, so Comm Head
  says hello itself at each start.
- **A call is stopped by cancelling it, not by killing the driver.** The new
  driver stops a call on `notifications/cancelled`. Killing the driver, the
  old way, is left for a driver that stops answering.
- **Little per-system code.** The driver alone is stopped, the same way on
  every system, and gitagent too, which starts no program of its own (the
  gitagent note). A program's file ending (`.exe` on Windows) is the only
  part that differs (`cmd/commhead/program_windows.go`).
- **HTTPS with a certificate of its own, and a token** (ADR 0003): the
  Console pins the certificate by its fingerprint, so no certificate
  authority is needed on a computer, and the token says the request is
  from the Console. A certificate is made once and kept, never renewed:
  the Console trusts it by its fingerprint, not by its dates.
- **`Driver` is part of `internal/commhead`**, not a package of its own: only
  Comm Head talks to the driver, and the layout rules let only `cmd/` import
  Comm Head.
- **`Driver` is one deep piece.** Without it, the runner, the guard and the
  health check would each start the process, say hello, match replies to
  calls, notice a crash, wait and start it again: four calls hide all of
  that.
- **No Go interface in front of the driver.** What changes between the real
  driver and the pretend one in the tests is the command `Driver` starts, so
  the command is the seam; an interface would have one implementation.
- **`Call` gives back the driver's result as it is.** The guard will pass it
  on to gitagent unchanged; the runner will read what it needs from it, and
  that reading comes with the runner.
- **`Call` waits for a driver that is starting**, so no caller needs its own
  retry around a restart; it never sends a call twice, as the first may
  have pressed a button.
- **`Stop` rather than a context and a wait**: one call, and nothing a
  caller must remember to do in the right order.
- **The waits between restarts** come from one small function, tested on
  its own; the `Driver` tests make them short.
- **No new words for the glossary and no ADR**: Comm Head and the driver
  are in the glossary, health is the protocol's, and none of these choices
  is hard to undo.
- **Health says why the driver stopped** (`driver_error`, a new field the
  Console reads leniently), so a computer whose driver keeps failing, such
  as a Mac before its backend is moved in ("no desktop backend for darwin
  yet"), shows why without anyone reading its log.

- **A WebRTC library, `github.com/pion/webrtc/v4`**: the screen as video
  needs a WebRTC connection to a browser, and the standard library has
  none. It is pure Go, so Comm Head still builds for every system with
  no C compiler, but for the macOS capture, which is cgo as the driver's
  macOS backend is.
- **A frame that stands alone is asked for, never made by the encoder
  itself**: one as the browser connects and one every two seconds, also
  re-encoding the last picture when the screen stands still, since the
  capture sends nothing then.

- **A live agent hears a person's speech itself**: a message said as a
  clip goes to the real-time model as sound, with no speech-to-text
  first, so the action starts about as soon as after typed words. The
  service also writes the words down, a moment later, and they are
  written into the session's events, sealed values hidden, so the person
  reads what was heard. The other harnesses take typed words alone, and
  the page reads the words from the recording for them.

- **A chat may let its agent watch the screen**, in the live harness or
  Comm Head's own loop, which adds the picture before each completion,
  with the open windows as `find_windows` lists them, and keeps the
  newest alone, the message before it taken out whole, so its agent takes
  none itself and asks for no window list. In that loop what a person
  says ends the completion under way and goes to the model in the next,
  and the same call a third time running is not made, the model told so.
  A chat's words that are an instant command and nothing more ("new tab",
  "scroll down", "go back", "reload the page", "zoom in", "find on page",
  "address bar", also after "go to the" or "switch to the"; `instant.go`) are done at once on the window in front,
  through the guard, with no model call: about half a second where the
  model takes two. Each only moves about or opens something; nothing that
  sends, saves, closes or changes writing is one, nor a single word such
  as "back", which the microphone may hear by chance. OpenSkydive's own
  window in front, or a failed action, leaves the words to the model, and
  the model is told of each instant command with what is said next.
  The guard is shown the listed windows, so keys may go to one, and a
  GPT-5 model is asked without its hidden reasoning (`model.Quick`), a
  step then taking a second or two, unless the session's `think` asks the
  model to think (the Setup screen's Thinking, off by default), slower and
  more careful. In a chat each tool is offered with `why`, a few plain
  words the person reads beside the action and in an approval; the driver
  takes no notice of it. With the session's
  `watch`, the model is given a picture of the screen (a JPEG, as the
  stream sends) before each of its answers, when the screen has changed
  since the last one, and only the two newest stay in the conversation.
  The model service takes pictures, not video. The pictures are for
  seeing; in the own loop the agent acts from the picture first, a
  click at a point it reads off it, and reads a window's text where the
  picture is not enough. Each of its actions goes to the driver with
  `_points: "screen"`, so a point is read as one on the screen. They are taken from the driver directly, not
  through the guard: a chat holds no sealed value a picture could show.
  A chat asking to watch fails on a computer whose screenshots are
  turned off, and no picture is kept or logged.

## Where the code is

`cmd/commhead/main.go` is the program: its commands and settings.
`internal/commhead/`:

| File | Holds |
|---|---|
| `commhead.go` | The package's doc; `Config` and `Serve`: listen over HTTPS, start the driver and the sessions, shut them all down |
| `cert.go` | Comm Head's certificate: made once (`makeCertificate`), found again (`certificate`), and its fingerprint (`Fingerprint`) |
| `keep.go` | Writing the files Comm Head keeps, readable by its user alone: `keepFile` and `keepJSON`, whole or not at all; `writeFile`, for the agent's folder too |
| `routes.go` | Every route and its handler; the access token checked around them, by `internal/access`, which the Console shares |
| `health.go` | `GET /v1/health` |
| `screen.go` | `GET /v1/screen` and `GET /v1/screen/stream` |
| `rtc.go` | `POST /v1/screen/rtc`: the WebRTC connection and its video track (`showVideo`) |
| `video_darwin.go`, `video_darwin.m`, `video_windows.go`, `video_linux.go` | `startScreenVideo`: the screen captured and encoded as H.264 by the system's own parts on macOS; no video yet on the other two |
| `targets.go` | `POST /v1/targets`, the target check |
| `supervise.go` | `Driver` and its calls: starting the driver, starting it again with the waits between tries (`nextWait`), stopping it for good; how many times it has run (`runs`); `toolResult`, a tool's answer as every caller reads it |
| `child.go` | One start of the driver as a child process: its environment, its hello, its calls and their replies, cancelling, stopping it, why it exited |
| `sessions.go` | The handlers of `/v1/sessions` and the event stream |
| `agent.go` | Which harness runs a session's agent (`agentFor`: gitagent, or Comm Head's own loop where it is asked for or gitagent is not installed), the rules each is given, and what both share (`agentSession`: text hidden by the guard, a row's answer, a person's stop, the guarded tool answers, a chat's loop) |
| `instant.go` | The instant commands: words that name a shortcut or a scroll, done on the window in front with no model |
| `ownagent.go` | Comm Head's own loop: the agent's turns over its model's completions with the driver's tools, its conversation kept within bounds (`trim`) (the gitagent note) |
| `input_darwin.go`, `input_windows.go`, `input_linux.go` | How long ago the mouse or keyboard was last used, as each system says it |
| `talkkey.go`, `talkkey_darwin.go`, `talkkey_windows.go`, `talkkey_linux.go` | The talk key: its taps told from its other uses (`taps`), watched while Comm Head runs (`watchTalkKey`), read as each system gives it |
| `livetalk.go` | The live harness: the own loop's turns over one open connection to a real-time model (`model.Live`), a tool's picture shown after its result |
| `did.go` | What the agent did for a step, kept whole or not at all, or for a chat's task, as a recording keeps a person's actions (the gitagent note) |
| `play.go` | What a session plays: its workflow, parsed and bound, its secrets read from the vault, played by the runner through the guard; or its instruction, as a chat with its agent (the gitagent note); why one it cannot play ends failed |
| `permissions.go`, `permissions_darwin.go`, `permissions_windows.go`, `permissions_linux.go` | `GET /v1/permissions` and `POST /v1/permissions/{name}`; what macOS allows and its own requests, and the systems that ask for nothing |
| `vault.go` | The vault held for sessions to read; opening it from the vault file or Comm Head's settings; `PUT /v1/vault` and `POST /v1/vault/test` |
| `settings.go` | The computer's settings, held by the driver: `Settings`, `Pictures`, loading them from the settings file, and `PUT /v1/settings`, between sessions only |
| `recordings.go` | The computer's one recording: started on the driver, read from it, a value that looks like a secret made protected, its evidence, its target's other ways and an excel action's values with secrets hidden, within the protocol's sizes (`safeEvidence`, `safeTarget`, `safeExcel`), streamed, stopped; ended when the driver's capture stops |
| `*_test.go` | `driver_test.go` (the pretend driver, which is the test program run as one, and `Driver`'s tests), `supervise_test.go` (the waits), `routes_test.go` (health, and the token on every route), `screen_test.go` (the picture, and screenshots turned off), `sessions_test.go` (the session routes), `play_test.go` (a secret typed, sessions this computer cannot play, an instruction played as a chat, and a session without gitagent run in Comm Head's own loop), `ownagent_test.go` (a step taken and a chat held in the own loop, against a pretend model service), `vault_test.go` (a pretend vault; the vault in health, and its test), `commhead_test.go` (HTTPS with the certificate it logs, a vault Comm Head cannot use, and shutting down with a stream open), `cert_test.go` and `cert_other_test.go` (the certificate made once and kept, refused when half gone, its files readable by Comm Head's user alone), `recordings_test.go` (a recording streamed and stopped, a secret-looking value protected, an action's evidence kept with no secret in it and cut to size, a driver that restarts, refuses or stops capturing), `settings_test.go` (the settings taken, kept, and refused while a session runs), `targets_test.go` (the target check: each step's target as found, nothing acted on, a sealed value as its reference, a workflow that does not fit, and refused while a recording runs) |

`cmd/commhead/main_test.go` checks the program's commands and settings;
`cmd/commhead/program_windows.go` and `program_other.go` hold a program's
file ending.

## Tests

- **`Driver`, against a pretend driver**: the test program runs itself as a
  small MCP server that can answer, crash, panic, refuse or never answer
  the hello, fail at start, or ignore its closed stdin, and keeps a record
  of every start and call. Calls and their replies, every waiting call
  failing once when it stops, a call right after a crash going to the next
  start, the driver's own reason, cancelling, a call not sent once its
  caller gave up, its environment, restarting, and stopping it cleanly or
  by force are checked through `Driver`'s calls. It needs no desktop, so it
  runs on all three systems in CI.
- **The waits between restarts**, through `nextWait`.
- **The routes**, through `net/http/httptest`: health with a running driver
  and with one that keeps failing, and the access token on every route; the session
  routes, as the sessions note says; health with a vault and without one;
  the vault's test with a pretend vault that connects, one that does not,
  and no vault; a session and a recording asked for at the same moment,
  200 times over, exactly one starting each time (with a 1 ms pause put
  between the check and the start by hand, the code before the shared
  lock started both within a few rounds).
- **The computer's settings**: `PUT /v1/settings` taken, shown in health
  and applied at once; settings it does not know refused; kept, and found
  again by a start; none kept, screenshots on; a file that cannot be read,
  screenshots off; refused while a session runs, neither applied nor kept,
  and taken once it has ended. The guard's own test checks a picture
  is refused, before the driver is asked, while they are off.
- **A picture reaches the agent**: a tool's picture goes to gitagent with
  its text, as gitagent's images, and in Comm Head's own loop as an image part
  of a user message after the tool's result.
- **What a session plays**, with a pretend vault: a secret the driver types
  while every event shows only its reference; a secret on a computer with
  no vault, and one the vault does not hold, ending the session before its
  first step.
- **`Serve`**, with the pretend driver: HTTPS with the certificate whose
  fingerprint it logs, a client pinning another refused, plain HTTP not
  answered; a shutdown with an event stream open and its session running
  ends at once, the session failed; a kind of vault it does not know, a
  vault address in no Azure, and a region that is not AWS's, stop it at
  start.
- **The certificate**: made once and found again with the same
  fingerprint; one whose key or certificate is gone refused, nothing made
  anew; its files `0600` on macOS and Linux.
- **The recording**: a driver that refuses to record answers `502` with its
  reason and leaves the computer free; one whose capture stops ends the
  recording saying why, never asked to start again; a key typed into a
  plain field sent as protected, with no value; an action's evidence and
  its target's label, placeholder, text and near sent on with a key and a
  card number in them hidden, an outline too long cut to 4000 characters
  and 45 changes to 40.
- **The program's settings**: the default address, a token missing or
  under 32 characters refused on every address, the vault's settings,
  a model service's address checked, `fingerprint` printing the same fingerprint each
  time with no token, and the programs beside taken by their exact name.
- **By hand**: on the Mac, `commhead serve` and `curl /v1/health` give the
  driver `stopped` with "no desktop backend for darwin yet", the waits grow
  1, 2, 4 seconds, and Ctrl+C ends it with code 0 (done). On Windows, the
  driver `running`, and a driver killed by hand started again (to do, on
  the laptop or the test VM).

## Weak spots

- **The runner and the guard cannot name `Driver`**: the layout rules let
  only `cmd/` import `internal/commhead`. The guard declares the interface
  it sends calls to (`guard.Driver`), which `Driver` has; the runner calls
  the guard through its own (`runner.Driver`); and the two errors `Call`
  returns live in the runner.
- **The access token is one shared secret** in the environment, set at
  install, and the same on every route; nothing rotates it.
- **A certificate's key in a file**: the key is readable by Comm Head's
  user, and so by anything running as that user; someone who copies it can
  pose as Comm Head until a person removes the files and gives the Console
  the new fingerprint.
- **Comm Head is started by hand.** The driver must run in the signed-in
  person's session, or it cannot see the desktop: Comm Head starts at
  sign-in, or a service starts it in that session. Which one is the package
  format's question, still open, for the Packaging module.
- **Run by hand in a terminal, Ctrl+C reaches the driver too**, and it ends
  on it before Comm Head closes its stdin; Comm Head may then start it once
  more before it stops it. Started at sign-in, there is no terminal.
- **A driver that hangs without exiting** is noticed only by a call that
  times out; nothing checks it in between.
- **A watched screen slows a session a little**: the driver takes one
  call at a time, so each picture waits between the session's own calls,
  a few tenths of a second each, while a person watches.
- **A chat sends and submits as its permission mode says**: in `ask`, the
  default, a person approves each such action of the agent's on the run
  page; in `auto` it goes without asking (guard note). It deletes nothing
  in either. An approval unanswered for the chat's idle time is refused,
  and its card stays on the page until the session ends.
- **The screen's picture shows what the screen shows**: a value the guard
  seals in a session's events is in it when a field shows it. The picture
  goes only to the person asking, with the access token, and the Console
  keeps each watch in its audit log.
- **Video on macOS only**: Windows and Linux answer 501 and are watched
  as pictures. The capture runs for real only by hand on a Mac; its test
  uses a pretend capture.
- **No relay for the video**: a browser that cannot reach the computer's
  own addresses gets no video, only the pictures.
- **The talk key is not checked on a real keyboard by a test**: its taps
  are tested on a pretend key; that the system reports Fn as the code
  reads it is checked by hand on a Mac. macOS may itself start dictation
  on two presses of Fn, where that shortcut is turned on in the
  keyboard's settings.
