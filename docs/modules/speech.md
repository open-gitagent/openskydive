# Speech client

A person says a chat message in place of typing it. The page records a
clip from the browser's microphone, the Console sends it to the speech
service, and the words come back into the message box for the person to
read and send. One package, `internal/speech`, the only one that calls the
speech service; only the Console uses it.

```
 page: Speak ── POST /api/speech {"kind", "clip"} ── speech.Client.Text ──▶ POST <address>/v1/audio/transcriptions  Bearer
      ◀── {"text"} ── into the message box ── the person sends it: a chat's next task, or a steer of a working agent
```

Speech only fills the box. What is sent goes the way typed words go
(`POST /api/sessions/{id}/steer`), so the agent, the guard and the audit
log see no difference.

## Interface

- `New(address, key)`: a client of the speech service at `address` with
  the account's key. The Console gives it its OpenAI connector's address
  and key, so one key runs both.
- `Text(ctx, clip, kind) (string, error)`: the words spoken in `clip`, a
  recording of the media type `kind` as the browser names it, such as
  `audio/webm;codecs=opus`. The service tells a clip's format by its file's
  name, so the clip is sent as `clip.webm`, `clip.mp4`, `clip.ogg` or
  `clip.wav`; any other kind is `ErrKind` and nothing is sent. The words
  come back trimmed; a clip in which nothing is said gives `""`. A
  language, as its two or three letters (`"en"`), is told to the service
  when given: untold, it wrote English spoken with an accent as another
  language's words.
- The model is `gpt-4o-mini-transcribe`, the service's quick one: a spoken
  sentence takes about a second.
- Errors say the service's status and the first line of its reason, at
  most 200 bytes, with the key hidden: the service repeats a key it
  refuses.
- No redirect is followed (the clip would go to the other address), an
  answer over 1 MiB is refused, and a call gives up after a minute; the
  Console's route gives up after 30 seconds.

**The Console**: `POST /api/speech` takes `{"kind": "audio/webm", "clip":
"<base64>"}`, and with it `"language"`, the language the page's browser
is set to (`"en-IN"`, of which the service is told `en`), and answers `{"text": "..."}`. `400` for a clip that is empty
or no sound the service reads, `413` over 8 MiB, `502` with the service's
reason when it refuses, `503` when the Console has no OpenAI key. Its
setting:

| Variable | Means |
|---|---|
| `CONSOLE_OPENAI_KEY` | The OpenAI connector's key (the model note), which the speech service takes too, at `CONSOLE_OPENAI_URL`. Without it the Console runs, and the route answers `503`, saying to set it |

**The page**: `Speak` (`web/src/Speak.tsx`), the microphone button beside a
chat's message box and the orb of the Talk screen. One click starts
listening, the next stops. While it listens, each thing said is sent when
the person has been quiet for 0.8 seconds after it, or has spoken for 15
seconds without a pause, and the microphone goes on listening for the
next, so nobody waits for a click to be heard; a recording in which
nobody spoke is dropped.

A sound is speech once it was three times louder than the room's own
noise for 0.2 seconds, and for 0.4 seconds while the agent works, as what
is sent then stops what the agent is doing: a key, a click or a cough is
shorter. Once speech began, a sound 1.8 times louder than the room keeps
it going, so a soft end of a sentence is not cut off. The room's noise is
followed all the time, quickly down and slowly up, so a fan that starts
does not shut the microphone and a voice does not count as the room.

The button tells its owner what it is doing (`onHearing`: idle,
listening, hearing, sending), which the Talk screen shows in words, and
it swells with the loudness it hears. What is sent is cut to begin just
before the speech, counted back from the recording's end, and sent as
WAV, so the quiet before it is not read as words. A thing said in which
no words were found is told to the owner too (`onProblem`), and the Talk
screen asks the person to say it again. Sound the browser put to sleep is
woken at every look, and a microphone the system ended is asked for
again. The words are added to what the box holds, or the clip goes
straight to a live agent. It is not shown in a browser that cannot
record, which is any page loaded over http from another computer.

## Decided in the design check

- **The words are shown, never sent on their own**: speech is misheard now
  and then, and a misheard steer would move a working agent. The person
  reads the words and presses Enter.
- **The clip travels inside JSON**: every change the Console takes is JSON,
  which a page on another site cannot send (`internal/access`). A body of
  sound would need that rule loosened for one route.
- **Off without a key**: what a person says leaves the Console for the
  speech service, so a Console is given a key only where that is allowed.
- **Nothing is kept**: neither the clip nor its words are stored or
  logged, and the route is not in the audit log; the message the person
  then sends is handled as any typed one.
- **No setting for the address or the model**: one service and one model
  until a second is needed.
- **No interface yet**: one client, tested against a pretend service
  (`httptest`).

## Where the code is

| File | Holds |
|---|---|
| `internal/speech/speech.go` | `Client`, `New`, `Text`, `ErrKind`, `Address`; the service's reasons |
| `internal/speech/speech_test.go` | Against a pretend speech service |
| `internal/console/speech.go` | `POST /api/speech` |
| `web/src/Speak.tsx` | The microphone button; `hearSpeech` in `web/src/api.ts` |

## Seams to test

- **`Text`**, against a pretend service that checks the key's header, the
  path, the model and the file's name and bytes: each kind a browser
  records, a key refused with no key in the error, a kind that is no sound.
- **The Console's route**, against the pretend service: a clip, an empty
  one, one that is no sound, a key refused, and no key set.
- **By hand**: one real clip through the route, and the button in a
  browser, which no test presses.

## Weak spots

- **The button has no test**: the page has no test runner; it is checked
  by the type checker and by hand.
- **One clip, read after the person stops**: nothing is shown while they
  speak. Words as they are said need the service's streaming.
- **Only in the Console's page**: there is no way yet to speak to the
  agent on the computer itself, without the page open.
- **What is said leaves for the speech service**: a deployment that keeps
  everything inside its own network needs a speech service there, and a
  setting for its address.
