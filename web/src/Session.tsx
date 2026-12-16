// A run's page, laid out as the old Console laid out a run: its head; its
// timeline, row by row as the events come, with the steer bar under it, or
// for a chat the conversation; and a side panel of its rows, its
// computer's screen live, its tool activity, its audit entries and its
// figures.

import { Fragment, useEffect, useMemo, useRef, useState, type CSSProperties, type RefObject } from "react";
import {
  answerApproval,
  chat,
  getRecording,
  getWorkflow,
  listAgents,
  listAudit,
  listComputers,
  modeOf,
  NeedsToken,
  steerSession,
  stopSession,
  type Approval,
  type AuditEntry,
  type Input,
  type Session,
  type SessionEvent,
  type WorkflowVersion,
} from "./api";
import { askedWords } from "./Activity";
import { AnswerRows } from "./Answer";
import { ChatView, permissionWords, TellAgent } from "./Chat";
import { actionsOf, isPaused, pausedBefore, useRun } from "./follow";
import { captionOf, inOrder, planOf, shownParts, StepsPane, timeline, type Caption, type Part, type Played, type Plan } from "./Steps";
import { SuggestedFixes } from "./Fixes";
import { Icon } from "./Icon";
import { runAgain } from "./Run";
import { Screen } from "./Screen";
import { clock, computerName, errorText, keep, kept, outcomeState, outcomeWords, Stat, Status, Tabs, took, usageWords, useAction, when } from "./ui";
import "./RunPage.css";

// SessionScreen follows run id: its events as the Console streams them,
// resumed after the last one read when the stream breaks, and the run read
// again as a row or the run ends.
export function SessionScreen({ id }: { id: string }) {
  const [name, setName] = useState("");
  // actions are the workflow's steps' words, by id, to say which step a
  // paused run stopped before.
  const [actions, setActions] = useState<Map<string, string>>(new Map());
  // plan is the workflow's steps as the steps pane lists them, null while
  // they are not known.
  const [plan, setPlan] = useState<Plan | null>(null);
  // columns are the rows input's columns in the workflow's own order, for
  // showing a row's values as its file had them.
  const [columns, setColumns] = useState<string[]>([]);
  const [computer, setComputer] = useState("");
  const [agent, setAgent] = useState("");
  const [error, setError] = useState("");
  const { session, events } = useRun(id, setError);
  const [stopping, setStopping] = useState(false);
  // asked is a pause or a resume a person asked for that the run has not
  // shown yet; skipping is the row they asked to leave, from 1, until it
  // ends, 0 for none.
  const [asked, setAsked] = useState("");
  const [skipping, setSkipping] = useState(0);
  const [side, setSide] = useState(() => kept(sideKey) !== "folded");
  const [sideWidth, setSideWidth] = useState(keptWidth);
  const body = useRef<HTMLDivElement>(null);
  const [, setNow] = useState(0);
  const running = !!session && !session.ended_at;
  const parts = useMemo(() => timeline(events), [events]);
  const shown = useMemo(() => shownParts(plan, parts, session?.rows_total ?? 0), [plan, parts, session?.rows_total]);

  // The names of the run's workflow, computer and agent, read once the run
  // says which; a name that cannot be read leaves its id shown.
  useEffect(() => {
    if (!session) {
      return;
    }
    if (session.workflow) {
      getWorkflow(session.workflow, session.workflow_version).then((w) => {
        setName(w.name);
        setActions(actionsOf(w.workflow?.Steps));
        setPlan(planOf(w.workflow?.Steps));
        setColumns(rowsColumns(w.workflow?.Inputs));
      }, () => {});
    }
    if (session.trial_of) {
      // A trial's steps are its recording's draft's, while the Console
      // still holds the recording.
      getRecording(session.trial_of).then((r) => {
        setName(r.name);
        setActions(actionsOf(r.workflow?.Steps));
        setPlan(planOf(r.workflow?.Steps));
        setColumns(rowsColumns(r.workflow?.Inputs));
      }, () => {});
    }
    listComputers().then((cs) => setComputer(computerName(new Map(cs.map((c) => [c.id, c.name])), session.computer)), () => {});
    if (session.agent) {
      listAgents().then((as) => setAgent(as.find((a) => a.id === session.agent)?.name ?? ""), () => {});
    }
  }, [session?.id]);

  // While it runs, how long it took goes up each second.
  useEffect(() => {
    if (!running) {
      return;
    }
    const tick = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(tick);
  }, [running]);

  // A pause or a resume asked is shown as on its way until the run shows
  // it, and a skip until its row has ended, however it ended.
  useEffect(() => {
    const paused = isPaused(events);
    if ((asked === "pause" && paused) || (asked === "resume" && !paused)) {
      setAsked("");
    }
    if (skipping > 0 && events.some((e) => e.kind === "row_done" && e.row === skipping)) {
      setSkipping(0);
    }
  }, [events, asked, skipping]);

  // stopIt asks the computer to stop the run. Its end comes as an event,
  // and Stop waits for it rather than be sent twice.
  async function stopIt() {
    setError("");
    setStopping(true);
    try {
      await stopSession(id);
    } catch (err) {
      setError(errorText(err));
      setStopping(false);
    }
  }

  // steer sends a person's pause, resume or skip of the row playing to the
  // run's computer, which takes it before the next step. A skip names its
  // row, so one that comes as the row ends leaves no other, and asks first,
  // as the row's steps not yet played are left undone.
  async function steer(action: "pause" | "resume" | "step" | "skip_row") {
    const row = playing;
    if (action === "skip_row" && !confirm(`Leave row ${row}? Its steps not yet played are left undone, and the next row plays.`)) {
      return;
    }
    setError("");
    if (action === "skip_row") {
      setSkipping(row);
    } else if (action !== "step") {
      // One step pauses again at once, so nothing waits to be shown.
      setAsked(action);
    }
    try {
      await steerSession(id, action === "skip_row" ? { action, row } : { action });
    } catch (err) {
      setError(errorText(err));
      if (action === "skip_row") {
        setSkipping(0);
      } else {
        setAsked("");
      }
    }
  }

  // stopTask asks a chat's agent to stop the task it works on, at its next
  // action, and says whether the stop was sent; the chat stays open for the
  // next task.
  async function stopTask(): Promise<boolean> {
    setError("");
    try {
      await steerSession(id, { action: "stop_task" });
      return true;
    } catch (err) {
      setError(errorText(err));
      return false;
    }
  }

  // tell sends a person's words to the run's agent, which reads them with
  // its next tool's answer, and says whether they were sent.
  async function tell(text: string): Promise<boolean> {
    setError("");
    try {
      await steerSession(id, { action: "message", text });
      return true;
    } catch (err) {
      setError(errorText(err));
      return false;
    }
  }

  // speak sends what the person said as a clip, for a live agent's model
  // to hear itself. A clip the session does not take is no error here:
  // the words are then read from it and sent as typed ones are.
  async function speak(clip: string): Promise<boolean> {
    try {
      await steerSession(id, { action: "message", clip });
      return true;
    } catch {
      return false;
    }
  }

  // toggleSide folds the side panel away or brings it back, kept for the
  // next run's page.
  function toggleSide() {
    keep(sideKey, side ? "folded" : "shown");
    setSide(!side);
  }

  const back = (
    <a className="back" href="#/runs">
      ← Runs
    </a>
  );
  if (!session) {
    return (
      <main>
        {back}
        {error ? <p className="notice bad">{error}</p> : <p className="quiet">Reading the run…</p>}
      </main>
    );
  }

  const last = parts[parts.length - 1];
  const playing = running && last && last.row > 0 && !last.outcome ? last.row : 0;
  const paused = isPaused(events);
  const isChat = modeOf(session) === chat;
  // saved is whether the run plays a saved workflow, which has fixes to
  // suggest, rows to play again and a way to run it again; a chat and a
  // trial have none.
  const saved = !isChat && !session.trial_of;
  const toRecording = `#/recordings/${encodeURIComponent(session.trial_of ?? "")}`;
  const how = isChat
    ? `chat · ${permissionWords(session.permissions)}`
    : session.agent
      ? ["agent steps in", session.agent_name || agent || session.agent, harnessNames[session.harness ?? ""] ?? session.harness].filter(Boolean).join(" · ")
      : "as recorded";
  const length = session.ended_at ? `took ${took(session.started_at, session.ended_at)}` : `${took(session.started_at)} so far`;
  const ending = session.outcome === "done" ? "notice good" : session.outcome === "stopped" ? "notice" : "notice bad";
  const sideWords = side ? "Hide the side panel" : "Show the side panel";

  return (
    <main className="run-page">
      <header className="run-head">
        <a className="back" href="#/runs">
          ← Runs
        </a>
        <span className="run-head-sep" aria-hidden="true">
          /
        </span>
        <h1>
          {isChat ? (
            `Chat with ${agent || "the agent"}`
          ) : session.trial_of ? (
            `Trial of ${name || "a recording's draft"}`
          ) : (
            <>
              {name || session.workflow} <span className="faint">v{session.workflow_version}</span>
            </>
          )}
        </h1>
        <Status state={outcomeState(session.outcome)}>{outcomeWords(session.outcome)}</Status>
        <span className="run-head-meta">{`${computer || session.computer} · ${how} · started ${when(session.started_at)} · ${length}`}</span>
        <button className="icon-button" onClick={toggleSide} aria-expanded={side} title={sideWords} aria-label={sideWords}>
          <PanelIcon />
        </button>
      </header>
      {session.ended_at && session.reason && <p className={ending}>{session.reason}</p>}
      {session.trial_of && (
        <p className="notice">
          This is a trial of a recording's draft, not a run of a saved workflow: it really does the task on the computer.{" "}
          <a href={toRecording}>Back to the recording</a>, where a step that failed can be changed and tried again.
        </p>
      )}
      {session.ended_at && saved && !session.agent && session.outcome !== "done" && session.outcome !== "stopped" && (
        <p className="notice">
          Played as recorded, so no agent stepped in. On a computer with a vault holding the key of the agent's model, run it with{" "}
          <b>Agent steps in</b>: the agent takes over a step whose target is not found, then the workflow goes on.{" "}
          <button className="link" onClick={() => runAgain(session)}>
            run it again
          </button>
          .
        </p>
      )}
      {session.ended_at && saved && <RunFixes session={session} />}
      {session.ended_at && saved && session.rows_waiting > 0 && !session.trigger && <AnswerRows session={session} />}
      {session.ended_at && session.rows_waiting > 0 && session.trigger && (
        <p className="notice">
          This run's rows came from a trigger: its caller was told which wait for a person, and plays each again by sending its
          record again, corrected.
        </p>
      )}
      {error && <p className="notice bad">{error}</p>}
      {!session.ended_at && <Approvals id={id} events={events} />}
      <div className={`run-body${side ? "" : " no-side"}`} ref={body} style={{ "--run-side": `${sideWidth}px` } as CSSProperties}>
        <section className="card flush run-pane run-main" aria-label={isChat ? "Conversation" : "Timeline"}>
          {isChat ? (
            <ChatView
              session={session}
              events={events}
              stopping={stopping}
              onTell={tell}
              onSpeak={session.harness === "live" ? speak : undefined}
              onStopTask={stopTask}
              onEnd={stopIt}
            />
          ) : (
            <>
              <StepsPane shown={shown} session={session} columns={columns} />
              <SteerBar
                session={session}
                playing={playing}
                paused={paused}
                before={actions.get(pausedBefore(events)) ?? pausedBefore(events)}
                asked={asked}
                skipping={skipping}
                stopping={stopping}
                onStop={stopIt}
                onSteer={steer}
                onTell={tell}
              />
            </>
          )}
        </section>
        {side && <ResizeHandle body={body} width={sideWidth} onWidth={setSideWidth} />}
        {side && (
          <SidePanel
            session={session}
            columns={columns}
            events={events}
            parts={parts}
            playing={playing}
            caption={captionOf(session, shown, events, waitingApprovals(events)[0]?.text ?? "")}
          />
        )}
      </div>
    </main>
  );
}

// sideKey is where this browser keeps whether the side panel is folded.
const sideKey = "osd-run-side";

// widthKey is where this browser keeps the side panel's width; sideMin
// and sideFirst are its least and its first width, mainMin the room the
// timeline or the chat always keeps beside it, and barWidth the bar's
// between them, as RunPage.css draws it.
const widthKey = "osd-run-side-width";
const sideMin = 280;
const sideFirst = 520;
const mainMin = 360;
const barWidth = 16;

// keptWidth is the side panel's width as this browser last left it, or its
// first width. A width kept from a wider window is narrowed by RunPage.css
// to what this one leaves.
function keptWidth(): number {
  const w = Number(kept(widthKey));
  return w >= sideMin ? w : sideFirst;
}

// ResizeHandle is the bar between the run's pane and its side panel: drag
// it, or press the arrows with it focused, to make the side panel, and the
// screen in it, wider or narrower; Home and End take it to its least and
// most, and a double click back to its first width. The width is kept for
// the next run's page.
function ResizeHandle({ body, width, onWidth }: { body: RefObject<HTMLDivElement | null>; width: number; onWidth: (w: number) => void }) {
  // grab is how far right of the side panel's edge the bar was taken, so
  // it moves with the pointer, not to it; last is the width a drag set.
  const grab = useRef(0);
  const last = useRef(width);
  const [most, setMost] = useState(widest);

  // widest is the most the side panel may take of the run's body now.
  function widest(): number {
    return Math.max(sideMin, (body.current?.getBoundingClientRect().width ?? 0) - mainMin - barWidth);
  }

  // The most is measured once the body is drawn and again as the window
  // changes, for screen readers, and the width shown narrowed to it.
  useEffect(() => {
    // measure takes the most the body leaves now.
    function measure() {
      setMost(widest());
    }
    measure();
    window.addEventListener("resize", measure);
    return () => window.removeEventListener("resize", measure);
  }, []);

  // set sets the width within its bounds, and keeps it when done.
  function set(w: number, done: boolean) {
    const fitted = Math.min(widest(), Math.max(sideMin, w));
    last.current = fitted;
    onWidth(fitted);
    if (done) {
      keep(widthKey, String(Math.round(fitted)));
    }
  }

  // from is the width the pointer at x gives, the bar held where taken.
  function from(x: number): number {
    return (body.current?.getBoundingClientRect().right ?? 0) - x - grab.current;
  }

  return (
    <div
      className="run-resize"
      role="separator"
      aria-orientation="vertical"
      aria-label="Side panel width: drag, or use the arrow keys"
      aria-valuemin={sideMin}
      aria-valuemax={Math.round(most)}
      aria-valuenow={Math.round(Math.min(width, most))}
      tabIndex={0}
      title="Drag to make the side panel wider or narrower; double click for its first width"
      onPointerDown={(e) => {
        if (e.button !== 0) {
          return;
        }
        e.preventDefault(); // no text is chosen as the bar moves
        grab.current = (body.current?.getBoundingClientRect().right ?? 0) - e.clientX - Math.min(width, widest());
        e.currentTarget.setPointerCapture(e.pointerId);
      }}
      onPointerMove={(e) => {
        if (e.currentTarget.hasPointerCapture(e.pointerId)) {
          set(from(e.clientX), false);
        }
      }}
      onPointerUp={(e) => {
        if (e.currentTarget.hasPointerCapture(e.pointerId)) {
          e.currentTarget.releasePointerCapture(e.pointerId);
          set(from(e.clientX), true);
        }
      }}
      onPointerCancel={() => keep(widthKey, String(Math.round(last.current)))}
      onDoubleClick={() => set(sideFirst, true)}
      onKeyDown={(e) => {
        const to: Record<string, number> = { ArrowLeft: width + 40, ArrowRight: width - 40, Home: sideMin, End: widest() };
        if (e.key in to && !e.altKey && !e.metaKey && !e.ctrlKey) {
          e.preventDefault();
          set(to[e.key], true);
        }
      }}
    />
  );
}

// PanelIcon is a window with its side panel on the right, drawn as Icon
// draws: on a 24 grid with a 1.6 stroke.
function PanelIcon() {
  return (
    <svg className="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={1.6} strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M3.5 4.5h17v15h-17zM14.5 4.5v15" />
    </svg>
  );
}

// SteerBar is the bar under the timeline: while the run plays, the
// controls that steer it (pause or resume, leave the row playing, stop, and
// for a run with an agent, a box to tell it something), what the run is
// doing and what was asked of it; once it has ended, how it ended and the
// way to run it again. A pause, a resume or a skip is taken before the next
// step, so until then it says it is on its way. While paused, it says the
// step the run stopped before, and Next step plays that one alone.
function SteerBar({
  session,
  playing,
  paused,
  before,
  asked,
  skipping,
  stopping,
  onStop,
  onSteer,
  onTell,
}: {
  session: Session;
  playing: number;
  paused: boolean;
  before: string;
  asked: string;
  skipping: number;
  stopping: boolean;
  onStop: () => void;
  onSteer: (action: "pause" | "resume" | "step" | "skip_row") => void;
  onTell: (text: string) => Promise<boolean>;
}) {
  if (!session.ended_at) {
    const where = playing > 0 ? `Playing row ${playing} of ${session.rows_total}` : "Playing";
    const said = [paused ? (before ? `Paused before: ${before}` : "Paused before its next step") : where];
    if (stopping) said[0] = "Stopping at the step it is on";
    else if (asked === "pause" && !paused) said[0] = "Pausing before the next step…";
    else if (asked === "resume" && paused) said[0] = "Resuming…";
    if (skipping > 0 && !stopping) said.push(`leaving row ${skipping} before its next step…`);
    const now = said.join(" · ");
    return (
      <div className="steer">
        <span className="quiet small">{now}</span>
        <div className="steer-controls">
          {paused ? (
            <>
              <button className="quiet small" onClick={() => onSteer("resume")} disabled={stopping || asked === "resume"}>
                <Icon name="play" />
                Resume
              </button>
              <button
                className="quiet small"
                onClick={() => onSteer("step")}
                disabled={stopping || asked === "resume"}
                title="Play this one step, then pause again before the next"
              >
                <Icon name="skip" />
                Next step
              </button>
            </>
          ) : (
            <button className="quiet small" onClick={() => onSteer("pause")} disabled={stopping || asked === "pause"}>
              <Icon name="pause" />
              Pause
            </button>
          )}
          {playing > 0 && (
            <button className="quiet small" onClick={() => onSteer("skip_row")} disabled={stopping || skipping === playing}>
              <Icon name="skip" />
              Skip row
            </button>
          )}
          <button className="quiet small danger" onClick={onStop} disabled={stopping}>
            <Icon name="stop" />
            {stopping ? "Stopping…" : "Stop"}
          </button>
        </div>
        {session.agent && <TellAgent placeholder="Tell the agent: it reads this before its next action" onTell={onTell} />}
      </div>
    );
  }
  // A trial is tried again from its recording's review, where its draft
  // is; a run again with its rows.
  return (
    <div className="steer">
      <span className="steer-end">
        <Status state={outcomeState(session.outcome)}>{outcomeWords(session.outcome)}</Status>
        <span className="quiet small">{endWords(session)}</span>
      </span>
      <div className="steer-controls">
        {session.trial_of ? (
          <a className="btn primary small" href={`#/recordings/${encodeURIComponent(session.trial_of)}`}>
            Back to the recording
          </a>
        ) : (
          <button className="primary small" onClick={() => runAgain(session)}>
            Run again
          </button>
        )}
      </div>
    </div>
  );
}

// endWords says how long an ended run took and how far its rows got, such
// as "after 2m 47s · 8 of 10 rows done, 1 failed, 1 waiting for a person",
// or that it failed before its first row.
function endWords(s: Session): string {
  const said = [`after ${took(s.started_at, s.ended_at)}`];
  if (s.failed_before_rows) {
    said.push(`failed before its first row, ${s.rows_total === 1 ? "the row" : `all ${s.rows_total} rows`} not played`);
  } else if (s.rows_total > 0) {
    const failed = s.rows_failed ? `, ${s.rows_failed} failed` : "";
    const waiting = s.rows_waiting ? `, ${s.rows_waiting} waiting for a person` : "";
    said.push(`${s.rows_done} of ${s.rows_total} rows done${failed}${waiting}`);
  }
  return said.join(" · ");
}

// waitingApprovals are the approvals a run asked a person for that no
// answer has come for yet, in the order asked: each its id and question.
function waitingApprovals(events: SessionEvent[]): { id: string; text: string }[] {
  const answered = new Set(events.filter((e) => e.kind === "approval_answered").map((e) => e.approval));
  return events
    .filter((e) => e.kind === "approval_asked" && e.approval && !answered.has(e.approval))
    .map((e) => ({ id: e.approval ?? "", text: e.text ?? "" }));
}

// Approvals asks the person watching run id for each approval it waits
// for: the question, and Approve or Refuse, sent to its computer. An answer
// sent shows as on its way until the run says it was taken; one that
// could not be sent shows why, and can be sent again.
export function Approvals({ id, events }: { id: string; events: SessionEvent[] }) {
  const { busy, error, act } = useAction();
  const [sent, setSent] = useState<Set<string>>(new Set());
  const waiting = waitingApprovals(events);
  if (waiting.length === 0) {
    return null;
  }

  // answer sends the decision on approval a.
  function answer(a: string, decision: Approval["decision"]) {
    act(a, async () => {
      await answerApproval(id, { id: a, decision });
      setSent((s) => new Set(s).add(a));
    });
  }

  return (
    <section className="card approvals" aria-label="Approvals asked" aria-live="polite">
      {waiting.map((a) => (
        <div key={a.id} className="approval">
          <p>
            <strong>A person is asked:</strong> {askedWords(a.text ?? "") || "may the run go on with its next action?"}
          </p>
          {sent.has(a.id) ? (
            <p className="quiet small">Answer sent: waiting for the run to take it.</p>
          ) : (
            <div className="actions">
              <button className="primary small" onClick={() => answer(a.id, "approve")} disabled={busy !== ""}>
                {busy === a.id ? "Sending…" : "Approve"}
              </button>
              <button className="small danger" onClick={() => answer(a.id, "refuse")} disabled={busy !== ""}>
                Refuse
              </button>
            </div>
          )}
        </div>
      ))}
      {error && <p className="notice bad">{error}</p>}
    </section>
  );
}

// RunFixes offers the fixes a run's agent suggests to its workflow's newest
// version, and once one is accepted says which version holds it.
function RunFixes({ session }: { session: Session }) {
  const [newest, setNewest] = useState(0);
  const [saved, setSaved] = useState<WorkflowVersion | null>(null);
  useEffect(() => {
    getWorkflow(session.workflow).then(
      (w) => setNewest(w.version),
      () => undefined,
    );
  }, [session.workflow]);
  if (saved) {
    return (
      <p className="notice good">
        Saved as version {saved.version} of the workflow: <a href={`#/workflows/${encodeURIComponent(session.workflow)}`}>open it</a>.
      </p>
    );
  }
  return newest ? <SuggestedFixes workflow={session.workflow} newest={newest} session={session.id} onSaved={setSaved} /> : null;
}

// harnessNames are the harnesses an agent runs in, in words.
const harnessNames: Record<string, string> = { gitagent: "gitagent", own: "Comm Head's own loop", live: "live" };

// The side panel's tabs, and what each is called.
type Tab = "rows" | "screen" | "activity" | "audit" | "stats";
const tabs: [Tab, string][] = [
  ["screen", "Screen"],
  ["rows", "Rows"],
  ["activity", "Activity"],
  ["audit", "Audit"],
  ["stats", "Stats"],
];

// chatTabs are the side panel's tabs for a chat, which has no rows.
const chatTabs = tabs.filter(([t]) => t !== "rows" && t !== "stats");

// SidePanel is the run's side panel: its computer's screen, live while it
// plays, with caption under it saying what is happening, which it opens
// on; its rows; its tool activity; its entries in the audit log; and its
// figures, one tab at a time. A chat's has no rows or figures.
function SidePanel({ session, columns, events, parts, playing, caption }: { session: Session; columns: string[]; events: SessionEvent[]; parts: Part[]; playing: number; caption: Caption }) {
  const isChat = modeOf(session) === chat;
  const [tab, setTab] = useState<Tab>("screen");
  return (
    <aside className="card flush run-pane run-side" aria-label="The run's details">
      <Tabs tabs={isChat ? chatTabs : tabs} chosen={tab} onChoose={setTab} label="The run's details" panelClass="run-side-body">
        {tab === "rows" && <RowsTable session={session} columns={columns} playing={playing} />}
        {tab === "screen" && <Screen computer={session.computer} live={!session.ended_at} caption={caption} />}
        {tab === "activity" && <Activity events={events} />}
        {tab === "audit" && <AuditEntries id={session.id} ended={session.ended_at ?? ""} />}
        {tab === "stats" && <Figures session={session} parts={parts} />}
      </Tabs>
    </aside>
  );
}

// RowsTable is each row of the run: its number, every cell in the
// workflow's column order (a sealed one as ••••), its outcome, and why it
// ended as it did. The table scrolls sideways when the panel is narrow,
// and the reason takes a line of its own under its row.
function RowsTable({ session, columns: order, playing }: { session: Session; columns: string[]; playing: number }) {
  const rows = session.rows ?? [];
  if (rows.length === 0) {
    return <p className="empty">This run plays no rows.</p>;
  }
  const outcomes = new Map((session.row_outcomes ?? []).map((o) => [o.row, o]));
  const columns = inOrder(Object.keys(rows[0]), order);
  return (
    <div className="table-wrap">
      <table>
        <thead>
          <tr>
            <th>#</th>
            {columns.map((c) => (
              <th key={c}>{c}</th>
            ))}
            <th>Outcome</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((row, i) => {
            const o = outcomes.get(i + 1);
            return (
              <Fragment key={i}>
                <tr className={o?.text ? "run-has-why" : undefined}>
                  <td className="faint">{i + 1}</td>
                  {columns.map((c) => (
                    <td key={c} className="nowrap">
                      {row[c]}
                    </td>
                  ))}
                  <td>
                    {o ? (
                      <Status state={outcomeState(o.outcome)}>{outcomeWords(o.outcome)}</Status>
                    ) : i + 1 === playing ? (
                      <Status state="running">Playing</Status>
                    ) : (
                      <Status state="idle">{session.ended_at ? "Not played" : "Waiting"}</Status>
                    )}
                  </td>
                </tr>
                {o?.text && (
                  <tr className="run-why">
                    <td />
                    <td colSpan={columns.length + 1} className={outcomeState(o.outcome) === "failed" ? "problem small" : "quiet small"}>
                      {o.text}
                    </td>
                  </tr>
                )}
              </Fragment>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

// activityKinds are the events the Activity tab lists: the guard's tool
// calls, their results, and the approvals asked and answered.
const activityKinds = new Set(["tool_call", "tool_result", "approval_asked", "approval_answered"]);

// activityLine is what the Activity tab shows of an event: the tool, the
// decision, any words on it, and whether it went badly. A result whose
// call failed starts "failed: ", as the guard writes it.
function activityLine(e: SessionEvent): { tool: string; decision: string; text: string; bad: boolean } {
  switch (e.kind) {
    case "tool_result": {
      const failed = (e.text ?? "").startsWith("failed: ");
      return { tool: e.tool ?? "", decision: failed ? "failed" : "result", text: failed ? (e.text ?? "").slice(8) : "", bad: failed };
    }
    case "approval_asked":
      return { tool: "approval", decision: "asked", text: e.text ?? "", bad: false };
    case "approval_answered":
      return { tool: "approval", decision: e.decision ?? "", text: e.text ?? "", bad: e.decision !== "approve" };
  }
  return { tool: e.tool ?? "", decision: e.decision ?? "", text: e.text ?? "", bad: e.decision === "refuse" };
}

// Activity is every tool call, result and approval of the run, in order:
// when, the tool, and the decision.
function Activity({ events }: { events: SessionEvent[] }) {
  const shown = events.filter((e) => activityKinds.has(e.kind));
  if (shown.length === 0) {
    return <p className="empty">No tool calls yet.</p>;
  }
  return (
    <div className="table-wrap">
      <table>
        <thead>
          <tr>
            <th>Time</th>
            <th>Tool</th>
            <th>Decision</th>
          </tr>
        </thead>
        <tbody>
          {shown.map((e) => {
            const line = activityLine(e);
            return (
              <tr key={e.id}>
                <td className="run-time">{clock(e.at)}</td>
                <td>
                  <code>{line.tool}</code>
                  {line.text && <span className={line.bad ? "run-cut problem small" : "run-cut quiet small"}>{line.text}</span>}
                </td>
                <td className={line.bad ? "problem small" : "quiet small"}>{line.decision}</td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

// AuditEntries is the audit log's entries on this run, newest first: when,
// who, what and in words. They are read again once the run ends, which a
// stop adds to.
function AuditEntries({ id, ended }: { id: string; ended: string }) {
  const [entries, setEntries] = useState<AuditEntry[] | null>(null);
  const [error, setError] = useState("");

  useEffect(() => {
    listAudit().then(
      (all) => {
        setEntries(all.filter((a) => a.subject === id));
        setError("");
      },
      (err) => setError(err instanceof NeedsToken ? "" : errorText(err)),
    );
  }, [id, ended]);

  if (error) {
    return <p className="notice bad">{error}</p>;
  }
  if (!entries) {
    return <p className="quiet">Reading the audit log…</p>;
  }
  if (entries.length === 0) {
    return <p className="empty">The audit log's newest entries hold nothing on this run.</p>;
  }
  return (
    <ol className="run-entries">
      {entries.map((a, i) => (
        <li key={i}>
          <span className="run-entry-top">
            <code>{a.action}</code>
            <time className="faint small" dateTime={a.at}>
              {when(a.at)}
            </time>
          </span>
          <span className="quiet small">{a.actor}</span>
          {a.detail && <span className="small">{a.detail}</span>}
        </li>
      ))}
    </ol>
  );
}

// Figures is the run in numbers: its rows done and failed, how long it
// took and took a row, the steps the runner played and those handed to
// the agent, what the agent used of its model, and the steps that failed
// most.
function Figures({ session, parts }: { session: Session; parts: Part[] }) {
  const steps = parts.flatMap((p) => p.steps);
  const handed = steps.filter((s) => s.agent).length;
  const spans = parts.filter((p) => p.row && p.ended).map((p) => Date.parse(p.ended) - Date.parse(p.at));
  // took writes the average as a span from time 0, in its own form.
  const mean = spans.reduce((a, b) => a + b, 0) / spans.length;
  const average = spans.length ? took(new Date(0).toISOString(), new Date(mean).toISOString()) : "—";
  const failed = mostFailed(steps);
  return (
    <>
      <div className="stats">
        <Stat label="Rows done" of={session.rows_total > 0 ? session.rows_total : undefined}>
          {session.rows_total > 0 ? session.rows_done : "—"}
        </Stat>
        <Stat label="Rows failed">{session.rows_failed}</Stat>
        <Stat label="Rows waiting for a person">{session.rows_waiting}</Stat>
        <Stat label="Took">{took(session.started_at, session.ended_at)}</Stat>
        <Stat label="Average per row">{average}</Stat>
        <Stat label="Steps the runner played">{steps.length - handed}</Stat>
        <Stat label="Steps handed to the agent">{handed}</Stat>
        <Stat label="The agent's model use">{usageWords(session.usage)}</Stat>
      </div>
      <div className="run-failed-most">
        <span className="label">Steps that failed most</span>
        {failed.length === 0 ? (
          <p className="quiet small">No step failed.</p>
        ) : (
          <div className="table-wrap">
            <table>
              <tbody>
                {failed.map((f) => (
                  <tr key={f.step}>
                    <td>
                      <code>{f.step}</code>
                    </td>
                    <td className="small">{f.words}</td>
                    <td className="problem">{f.times}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>
    </>
  );
}

// mostFailed is the five steps that failed most often, by step id, with
// their words and how many times. A step that holds the rows fails with
// a row, so it is left out.
function mostFailed(steps: Played[]): { step: string; words: string; times: number }[] {
  const byStep = new Map<string, { step: string; words: string; times: number }>();
  for (const s of steps) {
    if (s.state !== "failed" || s.holdsRows) {
      continue;
    }
    const f = byStep.get(s.step) ?? { step: s.step, words: s.words, times: 0 };
    f.times++;
    byStep.set(s.step, f);
  }
  return [...byStep.values()].sort((a, b) => b.times - a.times).slice(0, 5);
}

// rowsColumns is the columns of the rows input among inputs, in order;
// none when the workflow takes no rows.
function rowsColumns(inputs: Input[] | null | undefined): string[] {
  return inputs?.find((i) => i.Type === "rows")?.Columns ?? [];
}
