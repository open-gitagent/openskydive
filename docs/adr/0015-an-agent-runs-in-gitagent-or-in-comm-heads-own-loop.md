---
status: accepted
---
# An agent runs in gitagent, or in Comm Head's own loop

The agent that steps in for a lost step, or holds a chat, ran only in
gitagent (ADR 0004, ADR 0006): a computer without it played as recorded,
and the Console offered no agent there. gitagent is a Rust program built
from a pinned source with patches of ours, signed with the rest of the
package, and on a locked-down computer it may be the one program left
out. So Comm Head gains a second harness of its own: a loop over the
model service's Chat Completions with the driver's tools offered as
functions, each call answered through the same guard, the model's key
read from the computer's vault as before.

gitagent stays the default. An agent definition may ask for Comm Head's
own loop (harness `own`), and a computer without gitagent runs every
agent there, saying so in the session. The step's rules, the RESULT
line, the events, the usage and the person's stop are the same in both,
so the runner and the Console do not know which ran.

## Considered Options

- **gitagent only**: one harness to keep, but no agent at all where it
  cannot be installed, and every fix to the loop waits on a Rust build.
- **Comm Head's own loop only**: one less program on each computer, but
  gitagent's own handling of long turns (dropping old tool output, its
  limits) would have to be rebuilt first.
- **The choice per computer**: the computer's settings would decide, but
  an agent tuned in one harness would behave differently from computer
  to computer; the agent definition is what is reviewed.

## Consequences

- An agent runs on any computer with a vault holding its model's key.
- Comm Head calls the model service itself in its own loop, through
  `internal/model`, still the only package that calls one; the key stays
  in Comm Head's memory, as it already did on its way to gitagent.
- The own loop runs a model of a connector `internal/model` has (`openai`,
  `lyzr`); gitagent knows more services, so an agent on another connector
  runs only there.
- The own loop keeps a step's whole conversation, up to 60 completions:
  a very long turn is stopped there. What each completion is sent is
  trimmed, as gitagent trims its own: the newest picture alone, and the
  tools' answers, newest first, up to 256 KiB, an older one replaced by a
  line saying it was left out.
- Two adapters of the runner's `Agent` share the tool answers and the
  chat's loop, so a change to how a call is guarded is made once.
