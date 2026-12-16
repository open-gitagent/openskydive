// Chats with the agent: the form that starts one from New run, a chat run
// as a transcript with its message box and the way to save what its agent
// did as a workflow, and the box that tells a workflow's agent something.

import { useEffect, useLayoutEffect, useRef, useState, type FormEvent } from "react";
import { recordChat, startChat, type Agent, type Computer, type Permissions, type Session, type SessionEvent } from "./api";
import { chatListens, chatWaits } from "./follow";
import { Icon } from "./Icon";
import { Reply } from "./Reply";
import { Speak } from "./Speak";
import { go } from "./route";
import {
  clock,
  ComputerSelect,
  ComputerState,
  errorText,
  keep,
  kept,
  outcomeState,
  outcomeWords,
  Status,
  took,
  typing,
  usageWords,
  useAction,
  whyNoAgent,
} from "./ui";

// agentKey is where this browser keeps the agent last chatted with.
const agentKey = "osd-chat-agent";

// speakKey is where this browser keeps whether speech is sent at once.
const speakKey = "osd-speak-at-once";

// permissionChoices are the permission modes a chat starts in, in words,
// asking first the default.
const permissionChoices: [Permissions, string, string][] = [
  [
    "ask",
    "Ask me before it sends, submits, saves or closes",
    "Each such action waits on this page for your Approve or Refuse, such as Enter in a chat box or a Submit button.",
  ],
  ["auto", "Let it go ahead", "It sends, submits, saves and closes without asking, checking the fields first."],
];

// permissionWords say a chat's permission mode on its page.
export function permissionWords(permissions: Permissions | undefined): string {
  return permissions === "auto" ? "goes ahead without asking" : "asks before it sends";
}

// ChatForm is New run's form for a chat: the computer, the agent, if the
// person wants, what it should do first (left empty, the chat starts with
// the agent waiting for their first message), and whether it asks before
// it sends, submits, saves or closes. It starts the chat and shows it as
// it goes.
export function ChatForm({
  computers,
  agents,
  chosen,
  onChosen,
}: {
  computers: Computer[];
  agents: Agent[];
  chosen: string;
  onChosen: (id: string) => void;
}) {
  const [agent, setAgent] = useState("");
  const [task, setTask] = useState("");
  const [permissions, setPermissions] = useState<Permissions>("ask");
  // watch is whether a live agent's model is given the screen as
  // pictures; only a live agent can be.
  const [watch, setWatch] = useState(false);
  const live = agents.find((a) => a.id === agent)?.harness === "live";
  const [error, setError] = useState("");
  const [starting, setStarting] = useState(false);
  const chosenComputer = computers.find((c) => c.id === chosen);
  const noAgent = whyNoAgent(chosenComputer, agents);

  // Once the agents are read, the one last chatted with is chosen, or else
  // the first.
  useEffect(() => {
    if (!agent && agents.length > 0) {
      setAgent(agents.find((a) => a.id === kept(agentKey))?.id ?? agents[0].id);
    }
  }, [agents, agent]);

  // start starts the chat, then shows it.
  async function start(e: FormEvent) {
    e.preventDefault();
    setStarting(true);
    setError("");
    try {
      const s = await startChat(chosen, agent, task.trim(), permissions, live && watch);
      keep(agentKey, agent);
      go(`/runs/${encodeURIComponent(s.id)}`);
    } catch (err) {
      setError(errorText(err));
      setStarting(false);
    }
  }

  return (
    <form className="grid" style={{ gap: 24 }} onSubmit={start}>
      <section className="card form">
        <div className="row">
          <label className="field">
            <span>Computer</span>
            <ComputerSelect computers={computers} value={chosen} onChange={onChosen} />
          </label>
          <label className="field">
            <span>Agent</span>
            <select value={agent} onChange={(e) => setAgent(e.target.value)} disabled={!!noAgent} required>
              {agents.map((a) => (
                <option key={a.id} value={a.id}>
                  {a.name} {a.label}
                </option>
              ))}
            </select>
          </label>
        </div>
        {chosenComputer && <ComputerState computer={chosenComputer} />}
        {noAgent && <p className="notice">{noAgent}</p>}
        <label className="field">
          <span>What should it do first?</span>
          <textarea
            rows={3}
            value={task}
            onChange={(e) => setTask(e.target.value)}
            placeholder="Open the bank app and add the account Payroll USD at Example National Bank."
            maxLength={2000}
          />
          <span className="hint">Leave it empty to start and message it later.</span>
        </label>
        {live && (
          <label className="choice">
            <span className="check">
              <input type="checkbox" checked={watch} onChange={(e) => setWatch(e.target.checked)} />
              Let the agent watch the screen
            </span>
            <span className="quiet small">
              Its model is given a picture of the screen before each answer, so it sees what its tools do not read. The pictures go to the model's service,
              are kept nowhere, and the choice is in the audit log.
            </span>
          </label>
        )}
        <div className="field">
          <span>When it would send, submit, save or close</span>
          <div className="choices">
            {permissionChoices.map(([value, words, more]) => (
              <label key={value} className="choice">
                <span className="check">
                  <input type="radio" name="permissions" checked={permissions === value} onChange={() => setPermissions(value)} />
                  {words}
                </span>
                <span className="quiet small">{more}</span>
              </label>
            ))}
          </div>
          <span className="hint">
            Either way it never deletes, opens a terminal or types into one, and an upload or a file dialog always asks you first.
          </span>
        </div>
        <p className="quiet small">
          The agent works on the computer's desktop and says when it is done; then give it the next task, tell it more while it
          works, or stop it. The model sees your words as you write them, and the screen as text, or as a screenshot when the text
          is not enough and the computer allows it. A chat holds the computer until you end it, or until 30 minutes pass with
          nothing said.
        </p>
      </section>
      <div className="actions">
        <button type="submit" className="primary" disabled={starting || !!noAgent || !!chosenComputer?.in_use}>
          {starting ? "Starting…" : "Start"}
        </button>
      </div>
      {error && <p className="notice bad">{error}</p>}
    </form>
  );
}

// Line is one line of a chat's transcript: words a person or the agent
// said, one action of the agent's with how it went, or a note, such as a
// person's stop taking effect.
type Line =
  | { kind: "said"; id: number; who: "you" | "agent"; at: string; text: string }
  | { kind: "act"; id: number; tool: string; input?: Record<string, unknown>; refused: boolean; result?: string }
  | { kind: "note"; id: number; text: string };

// transcript is a chat's events as its lines: each tool call with its
// result, the latest call of that tool still without one, as a person's
// words may come between the two.
function transcript(events: SessionEvent[]): Line[] {
  const lines: Line[] = [];
  for (const e of events) {
    if (e.kind === "person_message" || e.kind === "message") {
      lines.push({ kind: "said", id: e.id, who: e.kind === "person_message" ? "you" : "agent", at: e.at, text: e.text ?? "" });
    } else if (e.kind === "tool_call") {
      lines.push({ kind: "act", id: e.id, tool: e.tool ?? "", input: e.input, refused: e.decision === "refuse" });
    } else if (e.kind === "task_stopped") {
      const unread = e.text ? `; ${e.text}` : "";
      lines.push({ kind: "note", id: e.id, text: `You stopped the task: its next action was not made${unread}.` });
    } else if (e.kind === "tool_result") {
      for (let i = lines.length - 1; i >= 0; i--) {
        const line = lines[i];
        if (line.kind === "act" && line.tool === e.tool && line.result === undefined) {
          line.result = e.text ?? "";
          break;
        }
      }
    }
  }
  return lines;
}

// toolTitle is a tool's name as words, such as "Click element".
export function toolTitle(tool: string): string {
  const words = tool.replace(/_/g, " ");
  return words.charAt(0).toUpperCase() + words.slice(1);
}

// oneLine is what a tool was called with, on one short line, such as
// `element_token: s1:4, value: Payroll USD`.
function oneLine(input: Record<string, unknown> | undefined): string {
  if (!input) {
    return "";
  }
  const text = Object.entries(input)
    .map(([k, v]) => `${k}: ${typeof v === "string" ? v : JSON.stringify(v)}`)
    .join(", ");
  return text.length > 90 ? text.slice(0, 89) + "…" : text;
}

// answerState says how a tool's answer went. The guard keeps a failed
// call as "failed: " and why, "failed: refused by the guard: " for one a
// person refused once the driver held it, and the driver's answer as its
// JSON, with isError set when the tool failed or refused; a driver's
// refusal says "refused, nothing done: " and why, such as a window it
// would not close.
//
// A very long answer is kept cut short, and is then no longer JSON: it is
// done unless it still holds an isError that is true.
export function answerState(result: string): "done" | "refused" | "failed" {
  if (result.startsWith("failed: refused by the guard")) {
    return "refused";
  }
  if (result.startsWith("failed: ")) {
    return "failed";
  }
  let answer: { isError?: unknown; content?: { type?: string; text?: string }[] };
  try {
    answer = JSON.parse(result);
  } catch {
    return result.includes('"isError":true') ? "failed" : "done";
  }
  if (answer?.isError !== true) {
    return "done";
  }
  const text = answer.content?.find((c) => c.type === "text")?.text ?? "";
  return text.startsWith("refused, nothing done") ? "refused" : "failed";
}

// ActCard is one action of the agent's: the tool and what it was called
// with, how it went, and what came back, shown when opened. One with no
// answer once the chat has ended never got one.
function ActCard({ line, ended }: { line: Extract<Line, { kind: "act" }>; ended: boolean }) {
  const [open, setOpen] = useState(false);
  const unanswered = line.result === undefined && !line.refused;
  const answered = line.result === undefined ? "done" : answerState(line.result);
  const refused = line.refused || answered === "refused";
  const failed = refused || answered === "failed" || (unanswered && ended);
  const state = unanswered && !ended ? "running" : failed ? "failed" : "done";
  const words = refused ? "refused" : unanswered && ended ? "no answer" : state;
  return (
    <div className={`chat-act${open ? " open" : ""}`}>
      <button className="chat-act-head" aria-expanded={open} onClick={() => setOpen(!open)}>
        <span className="chat-act-tool">{toolTitle(line.tool)}</span>
        <span className="chat-act-args">{oneLine(line.input)}</span>
        <Status state={state === "running" ? "running" : failed ? "failed" : "done"}>{words}</Status>
      </button>
      {open && <pre className="chat-act-result">{line.result === undefined ? "No answer yet." : line.result.slice(0, 4000)}</pre>}
    </div>
  );
}

// ChatView is a chat run as a transcript: the person's words and the
// agent's, each with its time, and each action of the agent's as a card;
// while it runs, the message box, Stop, which stops the task the agent
// works on and keeps the chat, and End, which ends the chat. Esc stops a
// working agent from anywhere on the page, as the box's own Esc does.
// Once the agent has acted on the screen, a chat that waits or has ended
// can be saved as a workflow (SaveChat).
export function ChatView({
  session,
  events,
  stopping,
  onTell,
  onSpeak,
  onStopTask,
  onEnd,
}: {
  session: Session;
  events: SessionEvent[];
  stopping: boolean;
  onTell: (text: string) => Promise<boolean>;
  // onSpeak sends what a person said as a clip, for a live agent, whose
  // model hears it itself; left out for any other agent.
  onSpeak?: (clip: string) => Promise<boolean>;
  onStopTask: () => Promise<boolean>;
  onEnd: () => void;
}) {
  const box = useRef<HTMLDivElement>(null);
  const following = useRef(true);
  const [stoppingTask, setStoppingTask] = useState(false);
  const [note, setNote] = useState("");
  const running = !session.ended_at;
  const listening = chatListens(events);
  const starting = running && !listening;
  const waiting = running && chatWaits(events);
  const working = running && listening && !waiting;
  const lines = transcript(events);
  const acted = events.some((e) => e.kind === "agent_did");

  // The newest line stays in view, unless the person scrolled up to read.
  useLayoutEffect(() => {
    const el = box.current;
    if (el && following.current) {
      el.scrollTop = el.scrollHeight;
    }
  }, [events.length]);

  // A stop is shown as on its way until the agent waits again.
  useEffect(() => {
    if (waiting) {
      setStoppingTask(false);
    }
  }, [waiting]);

  // stopTask asks the agent to stop the task it works on; a stop that
  // could not be sent is shown as not on its way.
  async function stopTask() {
    if (!working || stoppingTask) {
      return;
    }
    setStoppingTask(true);
    setNote("");
    if (!(await onStopTask())) {
      setStoppingTask(false);
    }
  }
  const stopNow = useRef(stopTask);
  stopNow.current = stopTask;

  // Esc stops a working agent from anywhere on the page but a field, which
  // has its own, a dialog such as the jump list, which Esc closes, or a
  // picture shown full screen, which Esc leaves.
  useEffect(() => {
    // pressed stops the task on an Esc nothing else took.
    function pressed(e: KeyboardEvent) {
      if (e.key === "Escape" && !e.defaultPrevented && !typing(e.target) && !document.fullscreenElement && !document.querySelector('[role="dialog"]')) {
        stopNow.current();
      }
    }
    window.addEventListener("keydown", pressed);
    return () => window.removeEventListener("keydown", pressed);
  }, []);

  // send tells the agent the words, and says where they went: its next
  // task when it waits, or what it reads before its next action.
  async function send(text: string): Promise<boolean> {
    const sent = await onTell(text);
    if (sent) {
      setNote(waiting ? "Sent as its next task." : "Sent: the agent reads it before its next action.");
    }
    return sent;
  }

  // speak sends a clip of what the person said, and says so as send does.
  async function speak(clip: string): Promise<boolean> {
    const sent = !!onSpeak && (await onSpeak(clip));
    if (sent) {
      setNote(waiting ? "Heard as its next task." : "Heard: the agent takes it before its next action.");
    }
    return sent;
  }

  return (
    <>
      <div
        className="chat"
        ref={box}
        onScroll={(e) => {
          const el = e.currentTarget;
          following.current = el.scrollHeight - el.scrollTop - el.clientHeight < 40;
        }}
      >
        {lines.map((line) =>
          line.kind === "act" ? (
            <ActCard key={line.id} line={line} ended={!running} />
          ) : line.kind === "note" ? (
            <p key={line.id} className="chat-working quiet small">
              {line.text}
            </p>
          ) : (
            <div key={line.id} className={`chat-says ${line.who}`}>
              <span className="chat-who">
                <span>{line.who === "you" ? "You" : "Agent"}</span>
                <time className="faint">{clock(line.at)}</time>
              </span>
              {line.who === "you" ? <p>{line.text}</p> : <Reply text={line.text} />}
            </div>
          ),
        )}
        {lines.length === 0 && waiting && <p className="chat-working quiet small">Say what the agent should do.</p>}
        {starting && <p className="chat-working quiet small">Starting the agent…</p>}
        {working && <p className="chat-working quiet small">{stoppingTask ? "Stopping at its next action…" : "The agent is working…"}</p>}
      </div>
      <div className="steer">
        {running ? (
          <>
            <span className="quiet small">
              {stopping
                ? "Ending the chat…"
                : starting
                  ? "Starting the agent: you can message it in a moment."
                  : note ||
                    (waiting
                      ? "The agent waits for your next task. The computer stays in use until you end the chat."
                      : "Tell it more while it works: it reads it before its next action.")}
            </span>
            <div className="steer-controls">
              {waiting && acted && <SaveChat session={session} />}
              {working && (
                <button className="quiet small" onClick={stopTask} disabled={stoppingTask || stopping} title="Stop the task at its next action (Esc)">
                  <Icon name="stop" />
                  {stoppingTask ? "Stopping…" : "Stop"}
                </button>
              )}
              <button className="quiet small danger" onClick={onEnd} disabled={stopping} title="End the chat and free the computer">
                {stopping ? "Ending…" : "End chat"}
              </button>
            </div>
            <Composer working={working} disabled={starting} onSend={send} onSpeak={onSpeak && speak} onStop={stopTask} />
          </>
        ) : (
          <>
            <span className="steer-end">
              <Status state={outcomeState(session.outcome)}>{outcomeWords(session.outcome)}</Status>
              <span className="quiet small">
                after {took(session.started_at, session.ended_at)}
                {session.usage && ` · ${usageWords(session.usage)}`}
              </span>
            </span>
            <div className="steer-controls">
              {acted && <SaveChat session={session} />}
              <a className="btn primary small" href={`#/chat/${encodeURIComponent(session.computer)}`}>
                New chat
              </a>
            </div>
          </>
        )}
      </div>
    </>
  );
}

// SaveChat is a chat's Save as workflow: it asks the workflow's name,
// makes what the agent did a recording, as if the person had recorded it,
// and opens its review, where it is checked, tried and saved as any
// recording's draft.
function SaveChat({ session }: { session: Session }) {
  const [asking, setAsking] = useState(false);
  const [name, setName] = useState("");
  const saving = useAction();

  // save makes the recording and opens its review.
  function save(e: FormEvent) {
    e.preventDefault();
    saving.act("save", async () => {
      const r = await recordChat(session.id, name.trim());
      go(`/recordings/${encodeURIComponent(r.id)}`);
    });
  }

  if (!asking) {
    return (
      <button className="quiet small" onClick={() => setAsking(true)} title="Make what the agent did a workflow's draft, to review, try and save">
        Save as workflow
      </button>
    );
  }
  return (
    <form className="save-chat" onSubmit={save}>
      <input
        value={name}
        onChange={(e) => setName(e.target.value)}
        placeholder="The workflow's name"
        aria-label="The workflow's name"
        autoFocus
        required
      />
      <button type="submit" className="primary small" disabled={saving.busy !== ""}>
        {saving.busy ? "Saving…" : "Save"}
      </button>
      <button type="button" className="quiet small" onClick={() => setAsking(false)} disabled={saving.busy !== ""}>
        Cancel
      </button>
      {saving.error && <span className="bad-text small">{saving.error}</span>}
    </form>
  );
}

// Composer is a chat's message box: Enter sends, Shift+Enter starts a new
// line, and Esc stops a working agent. It grows with its words, up to six
// lines, and takes none while the agent is still being set up. The
// microphone beside it sends what a person says as soon as it is heard,
// so a task can be given without the keyboard; with that switched off, or
// with words already in the box, what is said is added to the box, for
// the person to read first. With onSpeak, what is said at once goes as
// sound, which a live agent's model hears itself.
function Composer({
  working,
  disabled,
  onSend,
  onSpeak,
  onStop,
}: {
  working: boolean;
  disabled: boolean;
  onSend: (text: string) => Promise<boolean>;
  onSpeak?: (clip: string) => Promise<boolean>;
  onStop: () => void;
}) {
  const [text, setText] = useState("");
  const [sending, setSending] = useState(false);
  const [atOnce, setAtOnce] = useState(() => kept(speakKey) !== "off");

  // heard takes the words a person said: sent at once, or added to the
  // box. Words that could not be sent are left in the box.
  async function heard(words: string) {
    if (atOnce && text.trim() === "" && (await onSend(words))) {
      return;
    }
    setText((had) => (had.trim() ? had.trimEnd() + " " + words : words));
  }

  // send sends the words, and empties the box once they are sent.
  async function send() {
    const words = text.trim();
    if (!words || sending || disabled) {
      return;
    }
    setSending(true);
    if (await onSend(words)) {
      setText("");
    }
    setSending(false);
  }

  return (
    <form
      className="steer-tell chat-compose"
      onSubmit={(e) => {
        e.preventDefault();
        send();
      }}
    >
      <textarea
        value={text}
        rows={Math.min(6, Math.max(1, text.split("\n").length))}
        onChange={(e) => setText(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter" && !e.shiftKey) {
            e.preventDefault();
            send();
          } else if (e.key === "Escape" && working) {
            e.preventDefault();
            onStop();
          }
        }}
        placeholder={working ? "Steer the agent: it reads this before its next action" : "Message the agent: its next task"}
        aria-label="Message the agent"
        title="Enter sends, Shift+Enter starts a new line, Esc stops a working agent"
        maxLength={2000}
        disabled={disabled}
      />
      <Speak disabled={disabled} onWords={heard} onClip={atOnce && text.trim() === "" ? onSpeak : undefined} />
      <label className="faint small speak-at-once" title="Send what I say as soon as it is heard, without reading it first">
        <input
          type="checkbox"
          checked={atOnce}
          onChange={(e) => {
            setAtOnce(e.target.checked);
            keep(speakKey, e.target.checked ? "on" : "off");
          }}
        />
        send speech at once
      </label>
      <button type="submit" className="small" disabled={sending || disabled || text.trim() === ""} aria-label="Send to the agent">
        <Icon name="send" />
      </button>
    </form>
  );
}

// TellAgent is the box under a workflow run's steer bar where a person
// tells its agent something, such as which branch to pick; the agent reads
// it with its next tool's answer. The words are not kept in the audit log.
export function TellAgent({ placeholder, onTell }: { placeholder: string; onTell: (text: string) => Promise<boolean> }) {
  const [text, setText] = useState("");
  const [sending, setSending] = useState(false);

  // send sends the words, and empties the box once they are sent.
  async function send(e: FormEvent) {
    e.preventDefault();
    setSending(true);
    if (await onTell(text.trim())) {
      setText("");
    }
    setSending(false);
  }

  return (
    <form className="steer-tell" onSubmit={send}>
      <input value={text} onChange={(e) => setText(e.target.value)} placeholder={placeholder} aria-label="Tell the agent" maxLength={2000} required />
      <button type="submit" className="small" disabled={sending || text.trim() === ""} aria-label="Send to the agent">
        <Icon name="send" />
      </button>
    </form>
  );
}
