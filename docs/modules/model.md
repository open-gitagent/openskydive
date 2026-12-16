# Model client

The calls to a model or agent service: listing what it offers, for a
person to choose what runs an agent definition; one completion, for
drafting a workflow, reviewing a recording's draft and improving it; and,
on a computer, each turn of an agent in Comm Head's own loop, offered the
driver's tools (ADR 0015). One package, `internal/model`, the only one
that calls such a service; the Console uses it with the account's keys,
Comm Head with the key from the computer's vault (ADR 0004). gitagent
calls the service itself: an agent it runs makes no call through here.
For an agent in the live harness, it also holds one open conversation
with a real-time model (ADR 0019).

A **connector** is one service. A definition names what runs it as
`connector:name`, such as `openai:gpt-5.5`
(`protocol.SplitModel`), the form gitagent reads too.

| Connector | Service | Lists | A completion |
|---|---|---|---|
| `openai` | OpenAI, or any service that speaks its API, at that service's address | `GET /v1/models`, `Bearer` | `POST /v1/chat/completions`, `Bearer` |
| `anthropic` | Anthropic | `GET /v1/models`, `x-api-key` | `POST /v1/messages`, `x-api-key` and `anthropic-version` |
| `lyzr` | Lyzr, whose Studio agents stand in for models: the agent's id is the name | `GET /v3/agents/`, `x-api-key` | `POST /v4/chat/completions`, `Bearer` |

```
 Console ── GET /api/models ─────── Client.Models ───▶ the service's list
 Console: draft, review, write ──── Client.Complete ─▶ its Chat Completions
 Comm Head: its own loop ────────── Client.Converse ─▶ its Chat Completions, with tools
 Comm Head: the live harness ────── Client.Live ─────▶ its real-time service, one open connection
```

## Interface

- `OpenAI(address, key)`, `Anthropic(address, key)` and
  `Lyzr(address, key)`: a client of that connector's service at `address`
  (`OpenAIAddress`, `AnthropicAddress`, `LyzrAddress` for the service's
  own) with the account's key. `For(connector, address, key)`
  finds one by its connector's name, at the service's own address when
  `address` is `""`; `false` for a name that is no connector.
- `Models(ctx) ([]Listed, error)`: what the service offers to run an
  agent: `ID`, `Name`, `Description`, and `Model`, the model an agent that
  stands in for one answers with. OpenAI's models are listed in the order
  of their ids, Anthropic's as the service orders them, the newest first. An answer that holds no list is an error, not an empty
  list.
- `Complete(ctx, name, messages) (Reply, error)`: one completion from the
  model `name`, given the conversation `messages` (a role and its content
  each); its system message stands in for the agent's own instructions
  (ADR 0008). `Reply` is the text, and the tokens it used when the service
  says so (`Usage`, with `Known` false when it gives none or a zero). A
  completion with no text, or cut off at its length limit, is an error.
- `Converse(ctx, name, messages, tools) (Reply, error)`: the next turn of
  a conversation, as `Complete`, offering `tools` (`Tool`: a name, what it
  does, its arguments' JSON schema, sent only when it has one) as
  functions. A `Message` may hold the calls the model made (`Calls`, each
  a `Call`: its id, the tool's name, its arguments as JSON text), the
  result of one (`CallID`, role `tool`), or pictures (`Images`, each an
  `Image`: a media type and base64 bytes), sent as image parts after the
  text; `Reply.Calls` are the calls it asks for. A reply with neither text
  nor calls is an error, an empty or blank text counting as none.
  `Complete` is `Converse` with no tools.
- `Live(ctx, name, instructions, tools) (*Live, error)`: one open
  conversation with the real-time model `name` (`gpt-realtime-2.1`), over
  a WebSocket to the service's `/v1/realtime`, the key as `Bearer`. It
  answers in text. `Say` adds a person's words, `Hear` a clip of their
  speech (one channel of 16-bit samples, `ClipRate` a second, sent a
  second at a time and then closed), `Show` a picture with the words that
  say what it is, `Result` a tool call's result. `Respond` asks for an
  answer to all of it and waits: a `Reply` as `Converse` gives. `Cancel`
  ends the response under way, and its `Respond` returns `ErrCancelled`;
  a cancel that comes too late is no error. `Close` ends the
  conversation. A connector with no real-time service (`lyzr`) refuses
  with an error that says so.
- Errors say which call failed, of which service, and the service's
  reason, on one line of at most 200 bytes: the first line of an error's
  message, or for a validation error each field and message, not what was
  sent; the key is hidden should it ever appear.
- No redirect is followed (Go would carry the key's header to the other
  address), an answer over 4 MiB is refused, and a call gives up after 5
  minutes; the Console's list gives up after 30 seconds.

**The Console**: `GET /api/models` answers what each connector it has a
key for offers, `[{"connector", "models", "problem"}]` in the order of
the connectors' names; a service that cannot be listed says why in
`problem`, so the others are still shown; `503` with no key at all. A
route that asks a model (`POST /api/workflows/draft`, a recording's
`review` and `write`) takes it as `{"model": "connector:name"}`: `400`
for a name not in that form or of a connector the Console does not call,
`503` naming the setting when it has no key for that connector, `502`
with the service's reason when the call fails. Its settings:

| Variable | Means |
|---|---|
| `CONSOLE_OPENAI_KEY` | The account's key at OpenAI, or at the service `CONSOLE_OPENAI_URL` names. The same key turns speech into text (`docs/modules/speech.md`). Without it the Console runs, and a route that needs it answers `503`, saying to set it |
| `CONSOLE_OPENAI_URL` | The service's address, `https://` and its host alone; `https://api.openai.com` when not set |
| `CONSOLE_ANTHROPIC_KEY` | The account's key at Anthropic |
| `CONSOLE_ANTHROPIC_URL` | Anthropic's address, `https://` and its host alone; `https://api.anthropic.com` when not set |
| `CONSOLE_LYZR_KEY` | The account's key at Lyzr |
| `CONSOLE_LYZR_URL` | Lyzr's address, `https://` and its host alone; `https://agent-prod.studio.lyzr.ai` when not set |

An address in any other form stops the Console at start: the key goes
there with every call. The error shows the address with its password
hidden, or not at all when it cannot be read as one.

**Comm Head** reads the key of a session's model from the computer's
vault, the secret `<connector>-api-key`, such as `openai-api-key`
(`workflows.ModelKey`). No workflow may name a secret of that form, so no
step can type a model's key. Its settings, `COMMHEAD_OPENAI_URL` and
`COMMHEAD_LYZR_URL`, are in `docs/modules/commhead.md`.

## Decided in the design check

- **One client, a connector a small set of values**: the services differ
  only in their paths, how the key is sent and how a list is read, so a
  connector is a `Client` made with those, not an interface with a type
  for each. Another service is one more file.
- **`connector:name`, as gitagent reads it**: one way to name what runs an
  agent across the product. The name holds letters, digits, `-`, `_`, `.`
  and `/` only: gitagent reads `name@address` as where to send the key,
  so such a name is refused when a definition is saved and when a session
  is taken.
- **Nothing is written to a service**: a person makes a Studio agent in
  Lyzr's own Studio, and the Console keeps only its id.
- **Not streamed**: a draft is one pass, waited for whole, with a long
  limit. Streaming comes when a screen shows a pass as it is written.
- **Chat Completions for a completion**, the common shape, on `openai`
  and `lyzr`. **Anthropic is asked through its own Messages API**, over
  plain HTTPS as the others are, with no library of its own: `Converse`
  turns the same `Message`s into its form (the system's text beside the
  messages, a call and its result as blocks, turns of one role sent as
  one message) and reads its blocks back, so the callers do not change.
  Its model is asked with the service's own defaults; an answer may be
  16,000 tokens at most, and one that reaches that is an error.
- **Anthropic's thinking is not sent back**: a later turn carries the
  text and the calls of the earlier ones only. The service checks
  thinking it is given again against the conversation it came from, and
  Comm Head shortens an old conversation (the newest picture alone, old
  tool answers left out), which would fail that check.
- **Zeros are no usage**: a service may give zeros for tokens it did not
  count; a reply with none, or zeros, says its usage is not known.

- **A WebSocket library, `github.com/coder/websocket`**: the real-time
  service is reached only over a WebSocket, and the standard library has
  none. It has no dependencies of its own.
- **A clip's words are written down beside the answer**: the service is
  asked to write down what it heard in each clip, and `Heard` gives the
  words as they come. The model does not wait for them: it hears the
  clip itself.
- **Only the two newest pictures of the screen are kept**: `Watch` adds
  the screen as it is now under an id of its own, and takes the oldest
  out once a third is given. An old picture costs as much as a new one
  and says nothing the newer do not.
- **The service does not decide when a person has stopped speaking**: a
  clip is whole when it is given, so the service's own listening for
  silence is turned off.
- **Events are read all the time**, also between responses, so the
  service's pings are answered and the connection stays open while a
  person thinks.

## Where the code is

| File | Holds |
|---|---|
| `internal/model/model.go` | `Client`, `For`, `Listed`, `Models`, `Complete`, `Converse` and its `Message`, `Call`, `Image`, `Tool`; a service's reasons |
| `internal/model/openai.go` | The `openai` connector: its address, its list |
| `internal/model/anthropic.go` | The `anthropic` connector: its address, its list, a conversation in its Messages API's form |
| `internal/model/lyzr.go` | The `lyzr` connector: its address, its list |
| `internal/model/live.go` | `Live`: the real-time conversation and what is sent over it |
| `internal/model/openai_test.go`, `anthropic_test.go`, `lyzr_test.go`, `live_test.go` | Against a pretend service |
| `internal/console/models.go` | The Console's clients by connector, a model found by its name, `GET /api/models` |

## Seams to test

- **`Models`, `Complete` and `Converse`**, for each connector against a
  pretend service that checks the key's header, the path and the body:
  the list, a completion with and without usage, a key refused, the
  service not reached, no key in any error, a blank answer refused; a
  turn offering tools, sending the calls made, their results and a
  picture, and reading the calls asked for.
- **`Live`**, against a pretend real-time service that keeps what it is
  sent: how it opens, words answered with a tool call and then text, a
  clip in parts, a picture, a response cancelled, a late cancel, each
  failure's reason without the key, a key refused, no service.
- **The Console's routes**, against the pretend service: both connectors
  listed, one that refuses its key, no key set; a model named badly or of
  a connector it does not call.
- **By hand**: one real call of each, with a key.

## Weak spots

- **OpenAI's list holds every model of the account**, those that take no
  chat among them (speech, pictures, embeddings): the service does not
  say which is which, so a person picks one that can run an agent.
- **Lyzr's `/v4` and its list's shape are not in its published
  documentation**: a bare list with `_id`, `name`, `description` and
  `model`, and the common Chat Completions shape, as real calls answered.
- **The Anthropic connector has not made a real call**: its requests
  follow the service's documentation and pass against a pretend service;
  no key for it was at hand. A model that declines a request
  (`stop_reason` `refusal`) fails the turn with that reason; no second
  model is asked.
- **Anthropic's model thinks afresh each turn**, as its thinking is not
  sent back: a long task may take more steps than it would otherwise.
- **A connector the Console does not call can still run an agent**:
  gitagent knows more services than this package (any that speak Chat
  Completions, given `<NAME>_API_KEY` and `<NAME>_BASE_URL`), so a
  definition may name one, but the Console cannot list its models or
  draft with them, and Comm Head's own loop cannot run it.
- **No retry**: a call a service drops fails; the person asks again. A
  live conversation whose connection ends fails its chat; it is not
  opened again.
- **A live conversation is trimmed by the service, not by us**: it drops
  the oldest of a long conversation by itself, old pictures among it only
  then.
- **A call of a cancelled response stays in the conversation without a
  result**: nothing cancels yet, so what the service makes of it is not
  known.
- **A long completion and the Console's own limits**: the Console's
  shutdown waits 15 seconds, so a draft under way when it stops is lost.
