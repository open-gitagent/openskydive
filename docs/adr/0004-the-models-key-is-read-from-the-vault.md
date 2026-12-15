---
status: accepted
---
# The model's key is read from the computer's vault

gitagent, on each computer, calls the model service itself, with the model the agent's definition names (`connector:name`, such as `openai:gpt-5.5`). The key it needs is a secret in the computer's vault, named for the connector (`openai-api-key`), read by Comm Head when a session starts, like the secrets a workflow names (ADR 0010), and handed only to the gitagent process it starts, in that process's environment, or used by Comm Head itself for its own loop (ADR 0015). It never reaches the driver, an event, a log or the Console.

## Considered Options

- **A completions proxy on the Console**, which adds the key: no computer holds the key and every call is counted in one place; but it needs every computer to reach the Console (today only the Console calls the computers), a proxy that carries every model call of every session, and the model client before an agent can run at all.
- **The key in Comm Head's settings**: no vault needed, but one more long-lived secret set by hand on every computer and rotated nowhere.

## Consequences

- An agent runs on any computer that has a vault, with no path back to the Console.
- The computers' administrators keep the key with their other secrets and rotate it there; a rotated key is used from the next session.
- The key is in gitagent's memory and environment while it runs: an administrator of the computer could read it, as they could a secret a step types.
- A computer with no vault, or without the model's key in it, runs workflows but cannot hand a step to the agent; each session there says so in a message as it starts, and a step that loses its target fails as it would with no agent.
- Model calls are counted where they are made: each harness reports each turn's usage in the session's events, which the Console keeps.
- The key is scrubbed from everything the guard emits, like a sealed value, and is never typed: no workflow may name a secret called `<connector>-api-key`.
