# CLAUDE.md

OpenSkydive: a desktop agent for Windows, macOS and Linux computers (AVDs
among them): the Console people use, and on each computer Comm Head, the
desktop driver and gitagent. Go.

**The prime goal is minimal, clean code.** Fewest packages, fewest
dependencies, standard library first, no feature left half built.

## Where things are
- `docs/architecture.md`: the pieces, the layout, the layer rules, the APIs.
- `docs/adr/`: decisions. `GLOSSARY.md`: the domain's words; use them in code,
  tests and docs.
- `docs/modules/<module>.md`: one note per module: its interface, data,
  decisions, tests and weak spots. Keep it matching the code.

## Working mode — IMPORTANT
- Reviewed, never autonomous: for every change, plan → explain → wait for an
  OK → one small change → review. Never build several things at once.
- A module moves in order: module note, design check,
  agree the seams to test, then one failing test and the code that passes it,
  one slice at a time, then review.
- If an approach fails twice, re-plan instead of stacking patches.
- Once a pattern exists in the repo, follow it. Don't invent a second way.

## Structure
- Organize by domain. Core packages know nothing of HTTP or SQL; handlers
  only translate HTTP to calls on them; `store` is the only place with SQL,
  `protocol` the only shared wire format, `model` the only caller of a
  model service, `speech` the only speech-service caller, `vault` the only
  reader of secrets. Checked by `internal/arch/arch_test.go`.
- Code for one system lives in files named `_windows.go`, `_darwin.go` or
  `_linux.go`, or behind the driver's backend interface; everything else
  builds and behaves the same on all three.
- An interface only where two adapters exist (driver backends, store,
  vault). Elsewhere a plain package.
- A dependency only when the standard library cannot reasonably do the job;
  say why in its module note.
- An ADR only when a decision is hard to reverse, surprising and a real
  trade-off. A new term goes into `GLOSSARY.md` once settled.
- Config and secrets come from environment variables. Never hardcode them.

## Code style — IMPORTANT
- Every file starts with a short comment saying what it holds, separated from
  the `package` line by a blank line so it is not the package's doc. One file
  per package carries the `// Package x ...` comment.
- Every function, exported or not, has a doc comment that starts with its name
  and says what it does, and why when that is not obvious. A test says what
  behaviour it checks.
- Write as a careful person would: a comment says what the code cannot (why,
  a constraint, a gotcha), never restates the line below it; short plain
  sentences; no decision numbers, banners, emoji or filler words ("robust",
  "comprehensive", "seamlessly", "leverage").
- Comments use everyday words a new reader understands at first read: a
  one-line summary, then, if more is needed, short sentences in paragraphs
  split by a blank `//` line, with a concrete example (`"C:"`, `"nul"`) where
  one helps. Always `//` lines, never `/* */`.
- Names come from `GLOSSARY.md` and the domain; never `util`, `helper`,
  `manager`, `data` or `info`.
- No speculative code: no options, wrappers, interfaces or checks for cases
  that cannot happen. Handle the errors that can.
- Errors are short and lower-case and say what failed on what:
  `fmt.Errorf("read secret %q: %w", name, err)`.
- Follow Effective Go and Go Code Review Comments; `gofmt` decides the layout.

## Verification — IMPORTANT
- Tests go through a module's interface, at seams agreed before they are
  written.
- After a change run `make check`. Code for one system is also tested on that
  system: a Windows machine, a Mac, the Linux desktop in Docker.
- Never delete, skip or weaken a test, or add an ignore comment, to get green.
  Fix the root cause.
- Show the command run and its result. Say what is not verified.

## Safety
- Never print or commit secrets or `.env` files.
- Ask before anything destructive: `rm -rf`, `git reset --hard`, force-push,
  dropping data.
- Don't hand-edit generated files or lockfiles.

## Git and docs
- Never commit or push without an explicit OK. Work on a branch named
  `feat/<name>` or `fix/<name>`; it merges into `main` only by decision.
- Small commits, Conventional Commits (`feat:`, `fix:`, `refactor:`, `test:`,
  `docs:`, `chore:`), the message says why. No AI co-author or attribution
  lines.
- Docs describe the system only: no people's names, meetings, client names or
  other vendors' products.

## Commands
- `make build`: every package; the programs in `cmd/` into `bin/`, stamped
  with `VERSION` (`git describe`) and built `-trimpath`.
- `make lint`: gofmt, vet and staticcheck, also as `windows/amd64`,
  `windows/arm64` and `linux/amd64`. staticcheck: `go install
  honnef.co/go/tools/cmd/staticcheck@v0.8.1`.
- `make test`: every package with `-race`. `make web`: the Console's page
  (`web/`, React and TypeScript) checked and built into `web/dist`, which
  `console serve` serves. `make check`: build, lint, test and web; what CI
  runs. `make gitagent`: the agent harness from its pinned source, patched
  for Windows, into `bin/`; not part of check (Rust).
- `make fmt`: gofmt every file. `make db`: a throwaway Postgres on
  `localhost:55433` for the store's tests (`CONSOLE_TEST_POSTGRES`).
- `make desktop-linux`: the Linux driver's real-desktop test on an X desktop
  in Docker. `make release`: the computers' packages into `dist/<version>/`.
  `make package-test-linux`: the Linux package installed, checked and
  removed in Docker. `make console-image-test`: the Console's image with
  Postgres from compose, checked and removed. None is part of check; CI runs
  desktop-linux, package-test-linux and console-image-test.
- `make quickstart`: Comm Head and the Console on this computer alone,
  the computer added and a live agent ready; needs `OPENAI_API_KEY`. On
  Windows: `deploy\quickstart\quickstart.ps1`, after building.
- `make dmg`: `OpenSkydive.app` and its `.dmg` for this Mac's processor,
  into `dist/`; `make exe`: OpenSkydive as one file for a Windows computer
  of `EXE_ARCH`. Both start one person's own computer through the quick
  start's script, and neither is signed.
- A `v*` tag builds the downloads into a draft release: the `.dmg` and the
  `.exe` for both processors and the Linux archive, unsigned
  (`.github/workflows/release.yml`).
- `bin/desktop-driver mcp`: the driver's tools over MCP on stdin and stdout;
  settings `DRIVER_VERIFY` (warn, required, off) and `DRIVER_SCREENSHOTS` (on,
  off). `bin/desktop-driver version` prints its version.
- `bin/commhead serve`: Comm Head, over https, needing `COMMHEAD_TOKEN` of 32
  characters or more. `bin/commhead fingerprint` prints its certificate's
  fingerprint, making it first.

## Conventions
(added one line each as they are settled)

## Keep this file current
One line per rule, concrete and checkable; only what the code does not show.
Check for duplicates or contradictions first. Longer explanations go in
`docs/`, decisions in `docs/adr/`. A rule that must always hold becomes a
hook or a test.
