# Agents

An agent is a defined worker: its instructions and rules, and the model
that runs it. Its definition is a folder of a few files, sent with each session
(ADR 0007), which Comm Head writes for gitagent (the gitagent note) or reads
itself when the agent runs in its own loop (ADR 0015). This module says
what a definition holds and checks one, so no agent runs on a definition
that breaks a rule. One package, `internal/agents`, a core package: no
HTTP, no SQL. The repo keeps the operator agent in `agents/operator`; the
Console keeps each definition's versions in its store, each with its
model and its harness (`POST /api/agents`, the console
note).

```
 agents/operator/ ── Load ──▶ files ── Check ──▶ Definition{name, version, description}
                                                    │
 session's agent.files ── Comm Head: Check ─────────┴─▶ gitagent's folder, or no agent and why
```

## The folder

| File | Holds | |
|---|---|---|
| `agent.yaml` | `name` (lower-case letters, digits and `-`, starting with a letter), `version` (a semver label people raise, such as `0.1.0`), `description` | Required; any other field is refused |
| `SOUL.md` | Who the agent is and how it works | Required, not blank |
| `RULES.md` | What it must and must not do | Optional |

Nothing else: not `hooks/` (gitagent would run them as shell scripts on the
computer), not `.gitagent/` (Comm Head writes gitagent's settings), not
`memory/` or `skills/` (gitagent's are off). Each file is at most 256 KiB.
`agent.yaml` is one YAML document with no anchors or aliases (`&`, `*`):
their copies multiply, so a file of a few hundred bytes could take hours to
read on Comm Head. A byte-order mark at its start, as some Windows editors
write, is dropped.

## Interface

- `Load(fsys) (map[string]string, error)`: the files of a folder, by
  path, as a session sends them.
- `Check(files) (Definition, error)`: the rules above; the error names
  each file and rule broken.
- `Definition`: `Name`, `Version`, `Description`.

**Comm Head** checks a session's `agent.files` before it writes gitagent's
folder: a definition that breaks a rule gives the session no agent, and
the session says why in its message (`This session has no agent: its
definition breaks a rule: …`) and plays on.

## Decided in the design check

- **The folder holds three files, read strictly**: what gitagent needs
  (it requires the same three fields and a `SOUL.md`), and nothing that
  runs code on the computer. `agent.yaml` is read with `goccy/go-yaml`, the
  YAML library workflows already use: three plain fields would need little,
  but gitagent reads the file as YAML, so this module must read it the same
  way, quotes and all.
- **The answer's format is Comm Head's**: the `RESULT` line is in the rules
  Comm Head gives gitagent with every step, so a definition cannot change
  it; the operator's `SOUL.md` only says to stop when a person must decide.
- **No hooks**: gitagent runs an agent's hooks as shell or Python scripts,
  so a hook would be code sent by the Console running on the computer; the
  guard already enforces permissions, approvals and sealing.
- **The version in `agent.yaml` is a label**; the version a session records
  is the Console's own number for each saved definition, as for workflows.
- **The harness is the Console's, not the folder's**: a saved version says
  `gitagent` (the default), `own` or `live`, and a session sends it with
  the files; `agent.yaml` has no field for it, so the same folder runs in
  any of them.
- **Memory proposals wait for a review screen**: gitagent's memory stays
  off, and a definition holds no `memory/`, since nobody could review a
  proposal yet (ADR 0009). The checks the old code made on a
  proposal (nothing that looks like a key, no line that reads as an order)
  move with them.
- **The memory test (ADR 0009) waits**; until then a service's own memory
  stays off and the ADR stays proposed.
- **`agents/operator` is written fresh**, for the new driver's tools and
  for any system: no taskbar, no Ctrl+A or Cmd+A.

## Where the code is

| File | Holds |
|---|---|
| `internal/agents/agents.go` | `Load`, `Check`, `Definition` and the rules |
| `internal/agents/agents_test.go` | The operator agent loads and passes; each rule broken |
| `agents/operator/` | `agent.yaml`, `SOUL.md`, `RULES.md` |
| `internal/commhead/gitagent.go` | `agentFor` checks the session's definition |

## Seams to test

- **`Load` and `Check`**: `agents/operator` loads and passes; a folder that
  breaks each rule is refused, naming the rule.
- **Comm Head**: a session whose definition breaks a rule has no agent and
  says why.

## Weak spots

- **The operator's instructions are untried on a real model**: they wait
  for runs on one.
- **No memory**: what an agent learns in a session is lost until proposals
  come with a screen to review them.
