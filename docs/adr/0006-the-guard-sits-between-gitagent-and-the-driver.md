---
status: accepted
---
# Every tool call from gitagent passes Comm Head's guard before the driver

gitagent has read and write access on the AVD, so instructions alone cannot be trusted to hold. Its tools are the driver's, reached only through Comm Head, where the guard applies the session's permissions, swaps sealed values in and out, and refuses a submit without its check, whatever the model asked. A model service's own guardrails are a second layer, not the only one.

## Amended

The same holds for Comm Head's own loop (ADR 0015): every tool call of the
agent, in either harness, goes through the guard. The guard also holds the
agent to rules of its own in code, whatever its permissions or what it
reads on a page: it opens no app by a path and no shell, terminal or
script, nor a script the path would find by its name; it opens http and
https pages only, and only in a browser; it sends keys, text or a paste
only to what a read showed, never to a terminal, known by its name or by
what its read shows; an upload, or any action in a file dialog, waits for
a person's approval; it types a sealed value only into the element of the
step handed to it; and an action that may finish, submit, send, pay or
delete goes only on that element, which the runner tells the guard (in a
chat, none: the agent leaves such an action to the person). The guard
note lists the rules.

## Amended again

Off its step, and in a chat, an agent's save or close (closing a window,
the save shortcut, a Save or Save as menu item) waits for a person's
approval instead of being refused: none sends anything away, and a save
that asks where goes on in a file dialog, which asks again.

## Amended a third time

A chat no longer leaves an action that may send, submit, save or close to
the person. It runs in a permission mode chosen as it starts: `ask`, the
default, where each such action waits for the person's approval on the
run page, or `auto`, where it goes without asking. People asked to let
the agent finish a task they gave it, and asking each time is the
default that keeps them in charge.

The driver still decides what may send or submit. In `ask` the guard
sends the action with `_outward` "hold": the driver checks it as on the
agent's own step, `expect` and its fields, and holds it with nothing
done; only then is the person asked, and once they approve, the call goes
again as on the step. So a person is never asked about an action the
driver would then refuse. In `auto` it goes as on the step.

Everything else stays: no shell, terminal or script; sealed values only
into their own step's element; an upload or a file dialog asks; and a
delete, known by its control's name or its dialog's title, is refused in
both modes. Workflows are unchanged. The time a chat waits for an
approval is not counted against its task's limit.
