---
status: accepted
---
# Comm Head's runner plays a workflow's steps; the agent takes a step only where the screen differs

Played directly, a step takes about a second; played by the agent, about eight. The runner in Comm Head plays each step itself and hands a step to gitagent only when it fails on the screen (a renamed window, a popup, a row on another page), then checks the agent's work.

The runner plays every step itself. A step whose target is not on the screen, read again a few times, or whose value did not take, is handed to the session's agent, in gitagent or in Comm Head's own loop (ADR 0015), with the recorded steps around it; the runner then checks the step's own checks itself, so the agent's word is not taken for it. A step that names several elements alike is never handed over: that is a recording to fix. What the agent did may come back as a suggested fix (ADR 0016).

## Considered Options

- gitagent plays every step: simpler, but about eight times slower and a model call per step.
