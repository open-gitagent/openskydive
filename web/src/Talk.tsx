// The Talk screen, where the page opens: an orb to speak to, a line to
// type on, and what the agent says and does, all on one screen.

import { useEffect, useRef, useState, type FormEvent } from "react";
import { createPortal } from "react-dom";
import {
  checkHealth,
  ConsoleError,
  getSetup,
  listComputers,
  startChat,
  steerSession,
  stopSession,
  type Agent,
  type Computer,
  type SessionEvent,
  type Setup,
  type Steer,
} from "./api";
import { chatListens, chatWaits, useRun } from "./follow";
import { go } from "./route";
import { Approvals } from "./Session";
import { fitAgent, talkPermissions, talkThinks, usualAgent } from "./Setup";
import { Speak, type Hearing } from "./Speak";
import { Activity, stepWords } from "./Activity";
import { errorText, whyNoAgent } from "./ui";

// spoken is what a chat shows in place of the words of a clip, until the
// words heard in it follow.
const spoken = "Spoke to the agent.";

// lastOf is the newest of events that is of kind and that keep takes.
function lastOf(events: SessionEvent[], kind: string, keep: (e: SessionEvent) => boolean = () => true): SessionEvent | undefined {
  for (let i = events.length - 1; i >= 0; i--) {
    if (events[i].kind === kind && keep(events[i])) {
      return events[i];
    }
  }
  return undefined;
}

// onTop is the browser's way to keep a small window above every other
// program's, which only some browsers have.
const onTop = (window as { documentPictureInPicture?: { requestWindow(size: { width: number; height: number }): Promise<Window> } })
  .documentPictureInPicture;

// app is the program whose window shows this page, when the page is in
// the product's own app and not in a browser: it is asked for the island,
// a small panel kept above the other programs, or for the whole window.
const app = (window as { webkit?: { messageHandlers?: { osd?: { postMessage(show: "island" | "window" | "yield" | "tall" | "short"): void } } } }).webkit
  ?.messageHandlers?.osd;

// Talk is one chat with the agent on the first computer, which on a
// person's own computer is this one. The chat starts with the first thing
// said or typed, with the agent the keys can run, which is given the
// screen as it works; what is said is sent to it as words. What is said
// while it works changes its task. A Console with no key yet shows the
// Setup screen first, and a chat already going is taken up, not started
// twice.
//
// In the product's own app the screen moves into the island when the
// agent starts to work, so its window is not in the agent's way, and
// stays there when the agent asks the person to approve something, which
// is answered in the island. In a browser that can, Keep on top moves the screen
// into a small window that stays above the other programs.
export function Talk() {
  const [setup, setSetup] = useState<Setup | null>(null);
  const [computers, setComputers] = useState<Computer[] | null>(null);
  const [agents, setAgents] = useState<Agent[] | null>(null);
  const [text, setText] = useState("");
  const [error, setError] = useState("");
  const [run, setRun] = useState("");
  const [above, setAbove] = useState<Window | null>(null);
  // What the microphone is doing, and what was just said, shown before
  // the chat has it.
  const [hearing, setHearing] = useState<Hearing>("idle");
  const [heard, setHeard] = useState("");
  // Why the microphone heard nothing in what was last said.
  const [unheard, setUnheard] = useState("");
  // The chat's id as soon as it is known, and its start while under way,
  // so two things said together start one chat.
  const chat = useRef("");
  const starting = useRef<Promise<string> | null>(null);
  const { session, events } = useRun(run, setError);

  useEffect(() => {
    const failed = (err: unknown) => setError(errorText(err));
    getSetup()
      .then((s) => {
        if (s.enter && !Object.values(s.keys).some(Boolean)) {
          go("/setup");
        }
        setSetup(s);
        return fitAgent(s.keys);
      })
      .then(setAgents, failed);
    // Whether the agent can work on the computer is known from its health,
    // which a computer just added was never asked for.
    listComputers()
      .then(async (all) => {
        if (all[0]) {
          await checkHealth(all[0].id).catch(() => undefined); // what is wrong is said below, from the computer
        }
        return listComputers();
      })
      .then((all) => {
        setComputers(all);
        if (all[0]?.in_use?.chat) {
          chat.current = all[0].in_use.id;
          setRun(all[0].in_use.id);
        }
      }, failed);
  }, []);

  // A chat that ended is left: the next thing said starts a new one.
  const ended = session?.id === run && !!session.ended_at;
  useEffect(() => {
    if (ended) {
      chat.current = "";
      setRun("");
    }
  }, [ended]);

  // The window kept on top goes when this screen does.
  useEffect(() => () => above?.close(), [above]);

  const listens = chatListens(events);
  const working = !!run && !ended && listens && !chatWaits(events);
  const asked = events.filter((e) => e.kind === "approval_asked").length > events.filter((e) => e.kind === "approval_answered").length;
  useEffect(() => {
    if (working) {
      app?.postMessage("island");
    }
  }, [working]);
  // The island is a small pill; an approval needs the room of a taller one.
  useEffect(() => {
    app?.postMessage(asked ? "tall" : "short");
  }, [asked]);
  // A click on the island, on its orb or on Approve, leaves the keyboard
  // with the island, and the agent's next step then waits in vain for the
  // window it works in. The app is asked to give the keyboard back as
  // each step begins, and when the orb was clicked.
  const step = lastOf(events, "tool_call")?.id;
  useEffect(() => {
    if (working) {
      app?.postMessage("yield");
    }
  }, [working, step, hearing]);

  if (!setup || !computers || !agents) {
    return <p className="notice">{error || "Getting ready…"}</p>;
  }
  const computer = computers[0];
  const agent = agents.find((a) => a.name === usualAgent) ?? agents[0];
  const live = agent?.harness === "live";
  const blocked = !computer
    ? "No computer is added yet: add this one under Advanced, Computers."
    : !agent
      ? "No agent is added yet: add one under Advanced, Agents."
      : whyNoAgent(computer, agents);

  // The model is given the screen as pictures unless the computer's
  // screenshots are turned off, on the Setup screen.
  const watches = (live || agent?.harness === "own") && computer?.last_health_check?.health?.screenshots !== "off";

  // begun gives the id of the chat to speak to, starting one when none
  // runs.
  function begun(): Promise<string> {
    if (chat.current) {
      return Promise.resolve(chat.current);
    }
    starting.current ??= startChat(computer.id, agent.id, "", talkPermissions(), watches, talkThinks())
      .then((s) => {
        chat.current = s.id;
        setRun(s.id);
        return s.id;
      })
      .finally(() => {
        starting.current = null;
      });
    return starting.current;
  }

  // tell gives the agent words or a clip. An agent still being set up
  // refuses a message, so it is given again for some seconds.
  async function tell(st: Steer): Promise<boolean> {
    setError("");
    try {
      const id = await begun();
      for (let tries = 0; ; tries++) {
        try {
          await steerSession(id, st);
          return true;
        } catch (err) {
          if (!(err instanceof ConsoleError && err.status === 409) || tries >= 20) {
            throw err;
          }
          await new Promise((r) => setTimeout(r, 500));
        }
      }
    } catch (err) {
      setError(errorText(err));
      return false;
    }
  }

  // send gives the agent what was typed.
  async function send(e: FormEvent) {
    e.preventDefault();
    const words = text.trim();
    if (words && (await tell({ action: "message", text: words }))) {
      setText("");
    }
  }

  // float moves the screen into a small window kept on top, with the
  // page's styles; closing that window brings it back.
  async function float() {
    if (!onTop) {
      return;
    }
    const w = await onTop.requestWindow({ width: 420, height: 300 });
    document.querySelectorAll('link[rel="stylesheet"], style').forEach((s) => w.document.head.append(s.cloneNode(true)));
    w.document.documentElement.dataset.theme = document.documentElement.dataset.theme ?? "";
    w.document.title = "OpenSkydive";
    w.addEventListener("pagehide", () => setAbove(null));
    setAbove(w);
  }

  const stopped = events.at(-1)?.kind === "agent_waiting" ? lastOf(events.slice(-4), "task_stopped") : undefined;
  const doing = lastOf(events, "tool_call");
  const answered = lastOf(events, "tool_result");
  const now = blocked
    ? ""
    : hearing === "hearing"
      ? "Hearing you…"
      : hearing === "sending"
        ? "Got it. Writing down what you said…"
        : asked
          ? "The agent asks before it goes on:"
          : run && !listens
            ? "Starting the agent…"
          : working
            ? doing && (!answered || doing.id > answered.id) && doing.decision !== "refuse"
              ? `${stepWords(doing.tool ?? "", doing.input)}…`
              : "Working out the next step…"
            : hearing === "listening"
              ? unheard
                ? "I did not catch that. Say it again."
                : "Listening. Say what to do."
              : stopped
                ? "Stopped. Say or type what to do next."
                : setup.keys.openai
                  ? "Click the orb or tap Fn twice, then say what to do."
                  : "Type what the agent should do. Voice needs an OpenAI key.";

  // The island has room for two short lines. While the agent works: what it
  // does now, and under it what it said or the step it just took. Once it
  // waits: what it said last, and under it what to do next.
  const asking = lastOf(events, "person_message")?.id ?? 0;
  const said = lastOf(events, "message", (e) => e.id > asking)?.text ?? "";
  const took = doing && answered && answered.id > doing.id && doing.id > asking ? `${stepWords(doing.tool ?? "", doing.input)}: done` : "";
  const [islandTop, islandUnder] = working || asked || !said ? [now, said || took] : [said, now];

  // say sends what was heard, shown at once so the person sees they were
  // heard while the chat takes it.
  async function say(words: string) {
    setHeard(words);
    await tell({ action: "message", text: words });
    setHeard("");
  }

  const screen = (
    <div className={`talk ${above ? "on-top" : ""} ${working ? "at-work" : ""} ${asked ? "asked" : ""}`}>
      <div className="talk-head">
        <Speak
          orb
          busy={working}
          disabled={!!blocked}
          onWords={say}
          onClip={live ? (clip) => tell({ action: "message", clip }) : undefined}
          onHearing={setHearing}
          onProblem={setUnheard}
        />
        <p className={`talk-now ${hearing}`} role="status">
          {now}
        </p>
        <div className="island-lines">
          <p className="island-top">{islandTop}</p>
          {islandUnder && <p className="island-under">{islandUnder}</p>}
        </div>
      </div>
      <Activity events={events} spoken={spoken} working={working} heard={heard} />
      {run && <Approvals id={run} events={events} />}
      <form className="talk-type" onSubmit={send}>
        <input
          value={text}
          onChange={(e) => setText(e.target.value)}
          placeholder="Type a task, or click the orb and say it"
          maxLength={2000}
          disabled={!!blocked}
          autoFocus
        />
        <button type="submit" className="primary small" disabled={!!blocked || !text.trim()}>
          Send
        </button>
      </form>
      <div className="actions talk-controls">
        {working && (
          <button className="small" onClick={() => tell({ action: "stop_task" })}>
            Stop
          </button>
        )}
        {run && (
          <button className="quiet small window-only" onClick={() => stopSession(run).catch((err) => setError(errorText(err)))}>
            End chat
          </button>
        )}
        {run && !above && (
          <a className="small window-only" href={`#/runs/${encodeURIComponent(run)}`}>
            Details
          </a>
        )}
        {onTop && !above && (
          <button className="quiet small window-only" onClick={float} title="Show this in a small window that stays above other programs">
            Keep on top
          </button>
        )}
        {app && (
          <>
            <button className="quiet small window-only" onClick={() => app.postMessage("island")} title="Show this as a small panel above other programs">
              Island
            </button>
            <button className="quiet small island-only" onClick={() => app.postMessage("window")} title="Show the whole window">
              Open
            </button>
          </>
        )}
      </div>
      {blocked && <p className="notice">{blocked}</p>}
      {error && <p className="notice bad">{error}</p>}
    </div>
  );

  if (above) {
    return (
      <>
        <p className="notice">Shown in the small window on top. Close that window to bring it back here.</p>
        {createPortal(screen, above.document.body)}
      </>
    );
  }
  return (
    <>
      {screen}
      <p className="talk-foot quiet small">
        {agent && `${agent.name} runs on ${agent.model.replace(":", ", ")}. `}
        It asks before it sends, submits, saves or closes, and never deletes. <a href="#/setup">Setup</a> holds your key and the
        permissions.
      </p>
    </>
  );
}
