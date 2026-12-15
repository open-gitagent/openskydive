---
status: accepted
---
# A live agent keeps one connection open to its model

An agent's turn was a request for each completion (ADR 0015): the whole
conversation is sent again every time, and an action took one to two
seconds to start. A real-time model takes a conversation over one open
connection, keeps what was said itself, and turns a typed or spoken
instruction into a tool call in about half a second. So Comm Head's own
loop gains a second way to talk to a model: the live harness (harness
`live`), the same loop over one open connection, kept for a whole chat.

The loop, the guard, the rules, the events, the usage and a person's stop
are the ones of the own loop. Only how a turn reaches the model differs.
gitagent stays the default, and nothing changes for an agent that does
not ask for `live`.

This connection is Comm Head's, outbound to the model service. Between
the Console and Comm Head nothing changes: HTTPS and server-sent events,
as ADR 0002 decided.

## Considered Options

- **Faster completions only**: a smaller model on the same requests is
  quicker, but still sends the whole conversation each time, and cannot
  take speech.
- **A live harness of its own, beside the own loop**: a third adapter of
  the runner's agent, with its own copy of a turn's handling. The two
  differ only in the conversation, so that alone is what has two forms.
- **The Console holds the connection**: the model's key and the tool
  calls would then pass through the Console; both stay on the computer
  (ADR 0004, ADR 0006).

## Consequences

- A WebSocket library is a dependency of `internal/model`
  (`github.com/coder/websocket`): the standard library has none.
- A network that blocks WebSockets outbound cannot run a live agent; the
  chat then fails and says the service was not reached, and the same
  agent definition runs in the own loop with another model.
- Only a connector with a real-time service runs one: `openai` today. A
  live agent on another connector fails its chat, saying so.
- The service keeps the conversation and drops the oldest of it by itself
  when it grows past what the model takes; Comm Head trims nothing there.
- A person's new words reach the agent before its next action, as in the
  other harnesses; the response under way is not yet cancelled for them.
