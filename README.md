<div align="center">

<img src="docs/media/openskydive-logo.svg" alt="OpenSkydive by Lyzr" width="420">

**Talk to your computer, and it does the work. On your machine, with your
keys, under your rules.**

[Home page](https://openskydive.fly/)

[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
![Platforms: macOS, Windows, Linux (early)](https://img.shields.io/badge/platforms-macOS%20%7C%20Windows%20%7C%20Linux%20%28early%29-lightgrey.svg)
![Status: preview](https://img.shields.io/badge/status-preview-fe4b1e.svg)
[![Go 1.27](https://img.shields.io/badge/go-1.27-00ADD8.svg)](go.mod)

</div>

![OpenSkydive searches the web for the tallest building, then writes a two-line note about it in TextEdit](docs/media/search-and-write.gif)

*Typed: "Find the tallest building in the world and write two lines about it
in TextEdit." Typing is shown at real speed; the agent's steps are sped up.*

OpenSkydive is an open-source desktop agent for macOS, Windows and Linux.
Say or type what you want ("open Chrome and search for flights to Goa",
"reply to this email saying I'll call tomorrow", "fill this form from the
spreadsheet"), and it works in your apps the way you would: it clicks,
types, switches windows and reads what is on the screen.

It is built for privacy and safety first. It reads apps through the
system's accessibility layer, so it can work with screen pictures turned
off. Every action passes a guard that never lets it delete anything,
asks you before it sends, and keeps your secrets away from the model.

> **Status: preview.** It works day to day on macOS and Windows. On Linux
> it is early: the driver and the package pass their tests on a Linux
> desktop, but a full chat there is not tested yet and there is no app to
> install, only the archive. Builds are not code-signed yet, so your system
> will warn you the first time you open one.

---

## What it does

- **Voice or text.** Tap Fn twice on a Mac, or click the orb, and say what
  to do. Or type it. Change your mind halfway and it follows the new
  instruction.
- **Works in your real apps.** Browsers, mail, chat, Office, TextEdit,
  Notepad, Java and older desktop apps: anything the system's
  accessibility layer can see.
- **Sees the screen, or doesn't.** With screen pictures on, the model sees
  the screen before each step and acts quickly. With them off, nothing
  leaves the computer as a picture, and the agent works from the
  structured text of each window.
- **Shows its work.** A small island at the bottom of the screen says what
  the agent is doing and why ("Pressing ⌘N to start a new document").
- **Instant commands.** "New tab", "go back", "scroll down", "next tab" run
  at once, without asking the model.
- **Workflows.** Record a business process once, review it as plain steps,
  then replay it for one row or a whole spreadsheet. Another system can
  start a workflow through a signed webhook or on a schedule.
- **Any model.** Connectors for OpenAI, Anthropic and Lyzr, plus any
  OpenAI-compatible endpoint. A definition names its model as
  `connector:name`, such as `openai:gpt-5.5`.
- **Runs on gitagent.** Agents run on
  [gitagent](https://github.com/open-gitagent/gitagent), the open,
  git-native agent harness. An agent is a folder of plain files
  (`agent.yaml`, `RULES.md`, `SOUL.md`) in the
  [OpenGAP](https://github.com/open-gitagent/opengap) format, so you can
  version, review and share it like code. Talk uses a lighter loop built
  into OpenSkydive, so spoken instructions are acted on quickly.
- **An MCP server.** The desktop driver is a standalone MCP server
  (`desktop-driver mcp`) that any MCP client can use to read and act on
  the desktop.

## Privacy and security

OpenSkydive is designed so that you stay in control of what the agent sees,
does and sends.

**What leaves your computer**
- Only what the agent needs goes to the model service you choose, with
  your own key: your words, the text of the windows it reads, and screen
  pictures when you allow them.
- No telemetry, analytics or crash reporting. Nothing is sent to us.
- Screen pictures and voice clips are never stored on disk or written to
  logs.
- **Screen pictures can be turned off** in Setup. The agent then reads
  windows through the accessibility layer only.

**What the agent may do**
- **A guard checks every action** before it reaches your apps. The model
  cannot get around it.
- **It never deletes.** An action on anything named delete, remove, erase
  or discard is refused, whatever the model says.
- **It asks before it sends.** By default, anything that may send, submit,
  save or close (a Send button, Enter in a message box, ⌘S, closing a
  window) waits for your approval, shown with the reason in plain words.
  You can turn this off in Setup.
- **It never opens a terminal or a shell**, and never types into one.
- **File dialogs ask first.** Picking a file to open or upload needs your
  approval.
- **Hands off means stop.** When you use the mouse or keyboard, the agent
  pauses until you let go.

**Secrets**
- Passwords and other secrets a workflow types are **sealed**. The model
  sees a reference such as `⟪erp-password⟫`, never the value. Only the
  driver types the real value, and every answer is scrubbed of it before
  the model sees it.
- Teams keep secrets in Azure Key Vault or AWS Secrets Manager, read by the
  computer's own identity. On a single machine, the key you enter in Setup
  is kept in a file only your user can read.

**For teams**
- The Console calls each computer over HTTPS, with that computer's
  certificate pinned and a token.
- Runs, approvals and changes are kept in an audit log.

## Get started

### macOS

1. Download `OpenSkydive-<version>-arm64.dmg` from the releases and drag
   OpenSkydive to Applications.
2. Open it. The build is not signed yet, so the first time, right-click
   the app and choose **Open**.
3. In **Setup**, enter your OpenAI key (it is kept on this Mac) and grant
   **Accessibility** and **Screen Recording**. Allow the **Microphone**
   when macOS asks.
4. Quit and reopen once, so macOS applies Screen Recording.
5. Tap **Fn twice** and say what to do. Press Fn once to stop listening.

### Windows

Run the setup `.exe` from the releases. Unsigned builds are blocked where
Smart App Control is on; signed builds are coming. To talk, click the orb
or press Ctrl+Shift+Space (a talk key like Fn is not on Windows yet).

### From source (any system)

Needs Go 1.27 and Node.js.

```
git clone https://github.com/open-gitagent/openskydive
cd openskydive
OPENAI_API_KEY=... make quickstart
```

This builds everything and starts the Console and Comm Head on this
computer. Open the address it prints.

### For a team

Run the Console once on a server with Docker, then install the package on
each computer the agent works on. See [docs/install.md](docs/install.md).

## Setup choices

| Choice | Default | What it does |
|---|---|---|
| Approvals | Asks first | Asks you before the agent sends, submits, saves or closes |
| Thinking | Off | On: the model thinks before each step, slower and more careful |
| Screen pictures | On | Off: no picture of the screen is taken or sent; the agent reads windows as text |

## The desktop driver as an MCP server

```
bin/desktop-driver mcp
```

It serves the driver's tools over MCP on stdin and stdout: find and read
windows, click, type, keys, scroll, spreadsheets, and batches of these.
Settings:

- `DRIVER_VERIFY`: `warn` (default), `required` or `off`. Decides what an
  action that may submit gets without a check of its fields.
- `DRIVER_SCREENSHOTS`: `on` or `off`.

## Develop

```
make build    # every package, the programs into bin/
make test     # every package, with the race detector
make check    # build, lint (for macOS, Windows and Linux), test and the web page: what CI runs
make dmg      # the macOS app and its .dmg
make exe      # the Windows setup .exe
```

The code is Go, standard library first, organized by domain, with the
page in React and TypeScript. Each module has a note in
[docs/modules/](docs/modules/); please keep it in step with the code.

## License

MIT. See [LICENSE](LICENSE).
