# Packaging

How the desktop agent reaches the machines it runs on (ADR 0012): each
computer's package, an archive per system and processor with an install
script, and the Console's container image with Postgres beside it. How a
person installs them is `docs/install.md`.

```
 make release ──▶ deploy/release/release.sh v0.4.0 <system/processor…>
                    │ go build commhead, desktop-driver   (macOS with cgo, on a Mac)
                    │ + bin/gitagent-<system>-<processor>  when there (this machine's: bin/gitagent)
                    │ + install, start, uninstall scripts, SHA256SUMS
                    ▼
                  dist/v0.4.0/openskydive-v0.4.0-<system>-<processor>.zip | .tar.gz, SHA256SUMS

 on the computer: install ──▶ checks SHA256SUMS ──▶ its folder, commhead.env (+ a token) ──▶ commhead fingerprint
                          ──▶ starts at sign-in: scheduled task | launch agent | desktop autostart
                                 └▶ start script: commhead.env into the environment ──▶ commhead serve

 deploy/console: Dockerfile (page, server, a final image of the two)  +  compose.yaml (Postgres beside)
```

## Interface

- **`make release`**: every package for `RELEASE_TARGETS` (Windows,
  macOS and Linux, each on amd64 and arm64) into `dist/$(VERSION)/`,
  stamped with the version, `-trimpath`.
- **A package**: `commhead`, `desktop-driver`, `gitagent` when built for
  it, `install`, `start` and `uninstall` scripts (`.ps1` on Windows, `.sh`
  elsewhere), the browser extension's files in `extension/`, and
  `SHA256SUMS` of them all.
- **Install**: checks each file against `SHA256SUMS`, stops a running
  Comm Head wherever it was installed and waits for it to go, makes the
  folder's programs the package's (one the package lacks, as an older
  gitagent, goes), writes `commhead.env` once (an update keeps it, closed
  to other people), registers the driver as the browser extension's
  native messaging host, starts Comm Head now and at each sign-in, and
  asks its health where it listens, over https with its token.

  Comm Head needs an access token of 32 characters or more and serves
  https alone (ADR 0003). When `commhead.env` holds no token that long,
  the install writes one: 48 hex digits from the system's random source
  (`/dev/urandom`; .NET's `RandomNumberGenerator` on Windows). It reads
  the certificate's fingerprint with `commhead fingerprint`, run with
  `commhead.env`'s settings, which makes the certificate the first time,
  in Comm Head's own folder. Its health is asked with the token: on macOS
  and Linux by `curl -k`, the token given on curl's standard input, never
  its command line, as this asks the computer itself; on Windows the
  certificate is taken only by that fingerprint, checked on a TLS 1.2
  connection the script makes itself, as Windows PowerShell's web calls
  check a certificate on a thread where a PowerShell check cannot run.
  The scheduled task's commands are told to stop on an error, so a task
  an administrator made, which the person cannot replace, stops the
  install with how to remove it. As it ends it prints the
  token, when it made it, and the fingerprint, for the person to give the
  Console.

  A running Comm Head is found by the whole command its start script
  runs, `<folder>/commhead serve`, matched from its start, so an editor
  open on `commhead.env` or a tail of `commhead.log` is never stopped.
  The folder is first written as the start script runs from it (`cd`,
  then `pwd`): `XDG_DATA_HOME=/home/x/data/` names
  `/home/x/data//openskydive`, which runs as
  `/home/x/data/openskydive/commhead serve`. A Comm Head still
  running 10 seconds after it was told to stop stops the install.

  The host (`run.openskydive.agent`) is registered for this person alone:
  a manifest naming the installed `desktop-driver` and the one extension
  that may start it, in each browser's own folder for hosts on macOS and
  Linux (Chrome, Edge, Chromium, Brave, and Firefox, each only where the
  browser is), and in the install folder on Windows, named under
  `HKCU\Software\…\NativeMessagingHosts` for Chrome, Edge and Firefox.
  The extension itself is copied to `extension/` in the install folder,
  for the browsers' policy to install or a person to load unpacked; the
  uninstall removes the host's registrations.

  | System | Folder | Started by |
  |---|---|---|
  | Windows | `C:\OpenSkydive` (`-Dir`), its access the person's, the system's and administrators' alone, given in the call that makes the folder; a folder someone else made first is refused | the scheduled task `OpenSkydive`, at logon, interactive; `start.ps1` starts Comm Head again 10 seconds after it stops |
  | macOS | `~/Library/Application Support/OpenSkydive` | the launch agent `run.openskydive.commhead`, kept alive, at most every 10 seconds |
  | Linux | `~/.local/share/openskydive` | `openskydive.desktop` in the desktop's autostart list; started now when installed from the desktop session |

- **Start**: sets each `NAME=value` line of `commhead.env` in the
  environment, never running it as a script, and runs `commhead serve`.
  On Windows it reads the file again before each start, so a change takes
  effect once Comm Head is stopped, and keeps the settings read before
  when the file cannot be read, saying so in the log. Comm Head's log goes
  to `commhead.log` in the folder on every system.
- **Uninstall**: stops Comm Head (the start script replaces itself with
  it), removes what starts it, deletes the folder: on Windows the one its
  task names, on Linux the one its autostart entry starts, else the
  script's own when `commhead.env` is beside it, so a shell whose
  `XDG_DATA_HOME` is not the desktop's still finds it. While Comm Head
  still runs 10 seconds after it was told to stop, the uninstall fails,
  saying so, and keeps the folder. The sessions' files, the vault
  settings the Console sent and Comm Head's certificate stay in Comm
  Head's cache folder, so an install again keeps the fingerprint the
  Console holds.
- **The Console's image**: the page built by Vite and the server by Go,
  each in its own stage, run from a final image of the two as a user who is
  not root (`CONSOLE_ADDR=0.0.0.0:8000`, `CONSOLE_WEB=/web`). Each base
  image is pinned by its digest beside its tag, as is the Postgres that
  compose, CI and `make db` start. `compose.yaml` runs it with Postgres
  17, its settings from `console.env` (`console.env.example` says what
  goes in it); compose passes on only the settings it names, so each the
  Console reads is named there.
  `.dockerignore` keeps every `.env` and `console.env`, the builds and
  `node_modules`, in any folder, out of every image's build. The database's
  password is letters and digits alone, as it goes into the Console's URL
  for it; Postgres is not published.

**The apps for one person's own computer** open a window of their own,
never a tab in the browser, and closing it stops everything they
started. Both listen on ports of their own (`127.0.0.1:47800` for the
Console, `47880` for Comm Head), since 8000 and 8080 are often held by
another program, and show the page only once the Console holds the
computer.

- **macOS, `OpenSkydive.app` in a `.dmg`** (`deploy/release/macos-app.sh`):
  its program is `macos-window.m`, a window with the system's web view,
  compiled with the system's compiler, so nothing is carried; gitagent
  goes in beside Comm Head when one built for the processor is there. It runs the
  quick start's script and stops it on quit; a copy of the script left by
  an app that crashed is stopped first. It asks macOS for Accessibility
  and Screen Recording itself as it starts, so they are listed under the
  app's name, and on the first start of a new build first clears what
  macOS holds for an earlier build. It clears nothing on a later start: a
  grant cleared at every start was gone each time the person reopened the
  app, as macOS asks after Screen Recording is granted. The build is told
  by its program file's time, kept in `build` in the app's folder.
  Showing the island, the app gives up the front, so the agent can bring
  another program's window forward.
  It tells macOS it is at work for as long as it runs, so the page goes
  on listening at full speed while another program is in front; macOS
  otherwise slows a hidden window's timers, and speech was heard late.
  **The island**: the yellow button, the Window menu, or the page, when
  the agent starts to work, moves the page into a small rounded panel at
  the top of the screen, above every other program's windows, so the
  window is not in the agent's way; a click there does not take the
  keyboard from the program the agent works in. The page asks for it by
  the message `osd` (`island`, `window`), and stays there when the agent asks the person to
  approve something: the question and its two buttons take the place of
  the list in the island. A click on the island leaves the keyboard with
  it, which the driver takes for the agent's window not being in front:
  the page sends `yield` as each of the agent's steps begins and the app
  gives the keyboard back, by taking the island off the screen and
  putting it back. What the page's microphone did (listening,
  hearing, how long a thing said was and how many words came back, never
  the words) the page tells the app in messages that begin `mic: `, which
  the app keeps with their time in `page.log` in its folder, so a
  microphone that stopped hearing can be looked into afterwards.
- **Windows, one `.exe`** (`cmd/openskydive`, `windows-launch.ps1`): the
  window is the system's browser, Edge, showing one page with no tabs or
  address bar and its own settings folder. The program's console window
  is hidden, and what goes wrong is said in a message box. With no Edge
  the page opens in the person's browser, and a message box stops it.

## Decided in the design check

- **Started at sign-in, never a system service**: a service runs outside
  the signed-in desktop, where the driver sees no window (ADR 0012).
- **Installed for one person, with no administrator**: the person (or
  robot) the agent works as. On Windows a folder on `C:` rather than in
  the profile, locked to that person, so no one else can replace a program
  that runs as them.
- **Settings in a file beside the programs**, as environment variables
  for Comm Head: Comm Head reads only its environment (CLAUDE.md), and the
  file survives an update.
- **Unsigned for now**: signing goes into `release.sh` once the
  certificates exist, with no change to the package. Until then
  `SHA256SUMS` shows a package arrived whole, and nothing of who made it.
- **`SHA256SUMS` lists the files before it exists**: `release.sh` takes the
  list of files first, then writes the sums, so it never lists itself.
- **gitagent from its own build**: it is Rust, built per system in CI
  (`.github/workflows/gitagent.yml`, three systems) or by `make gitagent`
  for this machine, and copied in as `bin/gitagent-<system>-<processor>`;
  this machine's `bin/gitagent` goes into its own package.
- **The desktop's autostart on Linux, not a systemd user service**: many
  desktops start no graphical session target, and a service started from a
  terminal has no display.

## Tests

- **`make package-test-linux`**: this machine's processor's Linux package,
  on the X desktop in Docker: installed from the archive from the desktop
  session, as a person would, so the install starts Comm Head; the folder,
  its settings' mode, the 48-character token it made and the autostart
  entry checked, and the token and fingerprint it printed, the fingerprint
  being `commhead fingerprint`'s; Comm Head answering over https with that
  certificate, a call without the token refused, its driver running and
  the package's version; then uninstalled,
  Comm Head stopped and nothing left. Then installed where
  `XDG_DATA_HOME`, with a trailing slash, says, updated (the Comm Head
  running replaced by a new one) and uninstalled, and installed once more
  and uninstalled from a shell without `XDG_DATA_HOME`, Comm Head stopped
  each time. The start at sign-in by the autostart list is not tried. In CI (`package` job).
- **`make console-image-test`**: the image built and started with Postgres
  from `compose.yaml` under a throwaway project and made-up secrets: the
  page served once the Console listens, the API refusing a call without
  the token and answering one with it, a computer added (as JSON, its
  https address and fingerprint given) kept across a restart of the
  Console; all
  removed after, the volume too. In CI.
- **Windows, by hand on a Windows laptop** whose Smart App Control is on,
  before the token and https: the shipped package, as built on a Mac,
  installed in another folder (`-Dir`) and then, a newer build, in
  `C:\OpenSkydive`, Comm Head moved from the one to the other; the
  folder's access, the task and the settings checked; Comm Head answering
  through the scheduled task; an update over the running install;
  uninstalled from inside its folder with nothing left; installed again,
  finding the vault settings sent before. Smart App Control judges each
  build by its hash, not by its folder: an earlier build was refused
  wherever it was put, these two ran in either.
- **The token, the fingerprint and the folder made locked, on Windows**:
  not run yet; `install.ps1` needs a run on a Windows computer (Windows
  PowerShell 5.1) before a release.
- **The extension's ids** (`internal/arch`): the Chrome and Edge id worked
  out from the manifest's key, and the Firefox id, found in both install
  scripts.
- **macOS, by hand on a Mac**: installed with its port set beforehand in
  `commhead.env` (another program held 8080), which the install and an
  update kept; the launch agent running Comm Head; a picture of the screen
  refused, saying why, until Screen Recording was allowed, then given; a
  window's elements read once Accessibility was allowed; uninstalled with
  nothing left, and installed again with both permissions kept, the
  programs being the same files.

## Where the code is

| File | Holds |
|---|---|
| `deploy/release/release.sh` | The packages, per system and processor |
| `deploy/release/install.sh`, `start.sh`, `uninstall.sh` | macOS and Linux |
| `deploy/release/install.ps1`, `start.ps1`, `uninstall.ps1` | Windows |
| `deploy/release/test-linux.sh` | The Linux package's test, inside the desktop's container |
| `deploy/console/Dockerfile`, `compose.yaml`, `console.env.example`, `test.sh` | The Console's image, its compose file, its settings' example, its test |
| `.dockerignore` | What no image's build is given |
| `Makefile` | `release`, `package-test-linux`, `console-image-test`, `db` |
| `internal/arch/install_test.go` | The install scripts against the extension's manifest |

## Weak spots

- **Unsigned programs**: Smart App Control, an application control policy
  or Gatekeeper may refuse them until they are signed; and `SHA256SUMS`
  proves no maker, as whoever can change an archive can change its sums.
- **The token is printed on the screen** when the install makes it, for
  the person to give the Console: it stays in the terminal's scrollback.
- **macOS forgets its permissions on each update** of an unsigned
  program: Accessibility and Screen Recording are granted again after an
  install. Signing keeps them.
- **`commhead.log` grows** until it is deleted; nothing turns it over yet.
- **Linux does not start Comm Head again** should it stop, until the next
  sign-in.
- **The archives keep the builder's user and group names** for their
  files; unpacking as another person ignores them.
- **The Console's compose file is for one machine**: a managed Postgres,
  TLS in front and backups are the deployment's own.
