// The review of a stopped recording: what to fix before its workflow is
// saved, what to consider, its steps to shape and its file to change, and
// saving it as a workflow.

import { useRef, useState } from "react";
import { go } from "./route";
import {
  acceptSuggestion,
  addWorkflow,
  NeedsToken,
  recordingControl,
  reviewRecording,
  type Recording,
  type Reviewed,
  type Step,
} from "./api";
import { SamplePanel, type Typed } from "./Sample";
import { changing, pick, pickedSet, Shape, type Picked } from "./Shape";
import { ValueForm } from "./Recording";
import { TryCard, triedWords, useTrial } from "./Trial";
import { errorText, Outline, PageHead, ModelSelect, Tabs, useModels, when, type Models } from "./ui";
import { AgentWrites } from "./Written";

// whatItDoes says, for each kind of suggestion, what taking it changes.
const whatItDoes: Record<string, string> = {
  find_first: "Taking it plays the steps after the search, to the end of the row's, only when the search shows no such record.",
  restart_each_row:
    "Taking it plays the steps that open the start page again before each row after the first, so every row starts where the first did.",
};

// Review shows a stopped recording's draft, lets the person shape it and
// change its file, and saves it as a workflow. onChange gets the
// recording as it is once a change made the draft again; typed is the row
// its person typed, shown beside the steps.
export function Review({ recording, typed, onChange }: { recording: Recording; typed: Typed; onChange: (r: Recording) => void }) {
  const [tab, setTab] = useState<"steps" | "file">("steps");
  const [picked, setPicked] = useState<Picked>(null);
  const [edited, setEdited] = useState<string | null>(null);
  const [error, setError] = useState("");
  const [saveError, setSaveError] = useState("");
  const [saving, setSaving] = useState(false);
  // valueOf is the step whose value is being changed, by its number; -1
  // for none.
  const [valueOf, setValueOf] = useState(-1);
  const draft = recording.draft;
  const problems = draft?.problems ?? [];
  const suggestions = draft?.suggestions ?? [];
  const text = edited ?? draft?.text ?? "";
  const changed = edited !== null && edited !== draft?.text;
  const at = new Map(recording.steps.map((s, i) => [s.id, i]));
  // A recording with no rows file, as one made from a chat, takes any
  // column a value is bound to, so the person names it rather than
  // choosing among those bound already.
  const rowColumns =
    (recording.columns ?? []).length === 0 ? [] : (recording.workflow?.Inputs?.find((i) => i.Type === "rows")?.Columns ?? typed.columns);
  // Each row's steps take the draft's columns as well: those bound with
  // Value, where no rows file named any.
  const eachColumns = rowColumns.length > 0 ? rowColumns : (recording.workflow?.Inputs?.find((i) => i.Type === "rows")?.Columns ?? []);
  // sending is true while a change is on its way to the Console.
  const sending = useRef(false);
  const tried = useTrial(recording, onChange);
  const models = useModels();
  const trial = triedWords(recording, changed);
  // savedAs is what a save makes: a recording saved once is saved again as
  // its workflow's next version.
  const savedAs = recording.saved_as ? "its workflow's next version" : "a new workflow";

  // named is a step as the list shows it, by its number and its words, or
  // by its id when the recording has no such step.
  function named(id: string): string {
    const n = at.get(id);
    return n === undefined ? id : `Step ${n + 1}, ${recording.steps[n].action}`;
  }

  // remake runs a change that makes the draft again: a delete, a wrap or a
  // suggestion taken. The new draft replaces any change to the file, so it
  // asks first when there is one. A change asked for while another is on its
  // way is not sent, as a double click on Delete would take the next step
  // too, and says so. It throws what the Console refused.
  async function remake(change: () => Promise<Recording>): Promise<boolean> {
    if (sending.current) {
      throw new Error(changing);
    }
    if (changed && !confirm("The new draft replaces your changes to the file. Go on?")) {
      return false;
    }
    sending.current = true;
    try {
      onChange(await change());
    } finally {
      sending.current = false;
    }
    setEdited(null);
    setPicked(null);
    return true;
  }

  // act runs a remake from the steps or the suggestions, its error shown
  // above them, and says whether the change was made.
  async function act(change: () => Promise<Recording>): Promise<boolean> {
    setError("");
    try {
      return await remake(change);
    } catch (err) {
      setError(err instanceof NeedsToken ? "" : errorText(err));
      return false;
    }
  }

  // save saves the file, as the person changed it, as a new workflow, or
  // as the next version of the one it was saved as, then shows it; the
  // Console refuses a file that breaks the format's rules, and a name
  // another workflow has.
  async function save() {
    setSaving(true);
    setSaveError("");
    try {
      const v = await addWorkflow(text, recording.id);
      go(`/workflows/${encodeURIComponent(v.id)}`);
    } catch (err) {
      setSaveError(err instanceof NeedsToken ? "" : errorText(err));
      setSaving(false);
    }
  }

  // failedNote is why a step failed in the trial shown, and in which rows,
  // under its words in the steps.
  function failedNote(s: Step) {
    const failed = tried.failed.get(s.ID);
    if (!failed) {
      return null;
    }
    const rows = failed.rows.filter((r) => r > 0);
    return (
      <span className="problem small">
        Failed in the trial{rows.length > 0 && `, row ${rows.join(", ")}`}: {failed.reason}
      </span>
    );
  }

  // side is what goes at a step's end: how many elements it matched, when
  // not one, and the button that deletes it.
  function side(s: Step) {
    const n = at.get(s.ID);
    if (n === undefined) {
      return null;
    }
    const matches = recording.steps[n].matches;
    return (
      <span className="actions">
        {matches !== 1 && (
          <span className="tag" title="Name it more exactly: by its container or its row">
            Matched {matches}
          </span>
        )}
        {recording.steps[n].step.Set && (
          <button className="small quiet" onClick={() => setValueOf(valueOf === n ? -1 : n)}>
            Value
          </button>
        )}
        <button className="link danger" onClick={() => act(() => recordingControl(recording.id, { kind: "delete", step: n }))}>
          Delete
        </button>
        {valueOf === n && (
          <ValueForm
            columns={rowColumns}
            onValue={async (value) => {
              if (await act(() => recordingControl(recording.id, { kind: "value", step: n, value }))) {
                setValueOf(-1);
              }
            }}
            onCancel={() => setValueOf(-1)}
          />
        )}
      </span>
    );
  }

  return (
    <main>
      <a className="back" href="#/recordings">
        ← Recordings
      </a>
      <PageHead title={recording.name} lead="Check each step, shape it, then save it as a workflow." />
      <p className="quiet small">
        {recording.from_chat ? (
          <>
            Made {recording.started_at && `${when(recording.started_at)} `}from what the agent did in{" "}
            <a href={`#/runs/${encodeURIComponent(recording.from_chat)}`}>a chat</a>.{" "}
          </>
        ) : (
          <>
            {recording.started_at ? `Recorded ${when(recording.started_at)}` : "Recorded"}
            {recording.stopped_at && `, stopped ${when(recording.stopped_at)}`}.{" "}
          </>
        )}
        {recording.saved_as ? (
          <>
            Saved as a workflow: <a href={`#/workflows/${encodeURIComponent(recording.saved_as)}`}>open it</a>. Saving again saves
            its next version.
          </>
        ) : (
          "Not saved as a workflow yet."
        )}
      </p>
      <div className="split">
        <div className="grid">
          {recording.ended && <p className="notice bad">The recording ended on its own: {recording.ended}</p>}
          {recording.steps.length === 0 && (
            <p className="notice bad">Nothing was recorded: the recording stopped before any step. Start a new recording to make a workflow.</p>
          )}
          {recording.problem && recording.steps.length > 0 && (
            <div className="notice bad">
              <p>The workflow could not be made:</p>
              <pre>{recording.problem}</pre>
              <p>Delete or change the step it names; the other steps can be deleted meanwhile.</p>
            </div>
          )}
          {problems.map((p) => (
            <p key={p.step + p.text} className="notice bad">
              {named(p.step)}: {p.text}
            </p>
          ))}
          {draft && problems.length === 0 && <p className="notice good">Every step names one element on its screen.</p>}
          {error && <p className="notice bad">{error}</p>}
          {(draft?.notes ?? []).map((n) => (
            <div key={n.kind + n.step} className="notice">
              <p>{n.text}</p>
              {n.kind === "restart_each_row" && (
                <div className="actions">
                  <button
                    className="small"
                    onClick={() => act(() => recordingControl(recording.id, { kind: "restart", value: "off" }))}
                  >
                    Turn it off
                  </button>
                </div>
              )}
              {n.kind === "each_rows_off" && (
                <div className="actions">
                  <button className="small" onClick={() => act(() => recordingControl(recording.id, { kind: "each_rows", value: "on" }))}>
                    Play for each row
                  </button>
                </div>
              )}
            </div>
          ))}
          {suggestions.length > 0 && (
            <section className="card">
              <div className="card-head">
                <h2>To consider</h2>
              </div>
              {suggestions.map((s) => (
                <div key={s.kind + s.step} className="grid" style={{ gap: 8 }}>
                  <p>{s.text}</p>
                  {whatItDoes[s.kind] && <p className="quiet small">{whatItDoes[s.kind]}</p>}
                  <p className="faint small">At {named(s.step).replace(/\.$/, "")}.</p>
                  <div className="actions">
                    <button className="small" onClick={() => act(() => acceptSuggestion(recording.id, s.kind))}>
                      Accept
                    </button>
                  </div>
                </div>
              ))}
            </section>
          )}
          {draft && <AgentWrites recording={recording} models={models} onRemake={remake} />}
          {draft && (
            <AgentReview
              recording={recording}
              models={models}
              named={named}
              onDelete={(at) => act(() => recordingControl(recording.id, { kind: "delete", step: at }))}
            />
          )}
          {recording.marks.some((m) => m.kind.endsWith("_start")) && (
            <section className="card">
              <div className="card-head">
                <h2>Blocks</h2>
              </div>
              {recording.marks.map(
                (m, k) =>
                  m.kind.endsWith("_start") && (
                    <div key={k} className="actions">
                      <span>{m.text}</span>
                      <button className="link danger" onClick={() => act(() => recordingControl(recording.id, { kind: "remove_mark", step: k }))}>
                        Remove
                      </button>
                    </div>
                  ),
              )}
              <p className="faint small">Removing a block keeps its steps: they then play once, not for each row, or always, not only when.</p>
            </section>
          )}
          <section className="card">
            <Tabs
              tabs={[
                ["steps", "Steps"],
                ["file", changed ? "File, changed" : "File"],
              ]}
              chosen={tab}
              onChoose={setTab}
              label="The draft"
            >
              {tab === "steps" ? (
                <>
                  {changed && (
                    <p className="notice">These are the draft's steps: your changes to the file are saved with it, but not shown here.</p>
                  )}
                  <Outline
                    steps={recording.workflow?.Steps ?? recording.steps.map((s) => s.step)}
                    pick={at}
                    picked={pickedSet(picked)}
                    onPick={(n) => setPicked(pick(picked, n))}
                    side={side}
                    note={failedNote}
                  />
                </>
              ) : (
                <textarea
                  className="code"
                  value={text}
                  onChange={(e) => setEdited(e.target.value)}
                  aria-label="The workflow file"
                  spellCheck={false}
                />
              )}
            </Tabs>
          </section>
        </div>
        <aside className="side-scrolls">
          <TryCard recording={recording} typed={typed} tried={tried} fileChanged={changed} named={named} onRemake={remake} />
          <section className="card">
            <p className={trial.good ? "notice good" : "notice"}>{trial.words}</p>
            {text && (
              <p className="quiet small">
                {problems.length > 0
                  ? "Saved as it is, a step named above may fail when it plays, or go to the agent."
                  : trial.good
                    ? `It is saved as ${savedAs}, ready to run.`
                    : `It can be saved as ${savedAs} untried; a trial shows first whether it plays.`}
              </p>
            )}
            <div className="actions">
              <button className="primary" onClick={save} disabled={saving || !text}>
                {saving ? "Saving…" : "Save as workflow"}
              </button>
            </div>
            {saveError && <p className="notice bad">{saveError}</p>}
          </section>
          <SamplePanel typed={typed} />
          <Shape
            live={false}
            steps={recording.steps}
            columns={eachColumns}
            picked={picked}
            onClear={() => setPicked(null)}
            onControl={async (c) => {
              await remake(() => recordingControl(recording.id, c));
            }}
          />
        </aside>
      </div>
    </main>
  );
}

// AgentReview has a model read the draft before it is saved, and
// shows what it suggests: a step to delete, which Accept deletes, or a note
// for the person to act on; Dismiss leaves either. The agent never changes
// a value, and nothing changes without the person.
function AgentReview({
  recording,
  models,
  named,
  onDelete,
}: {
  recording: Recording;
  models: Models;
  named: (id: string) => string;
  onDelete: (at: number) => Promise<boolean>;
}) {
  const [found, setFound] = useState<Reviewed[] | null>(null);
  const [reviewing, setReviewing] = useState(false);
  const [error, setError] = useState("");

  // review asks the agent to read the draft as it is now.
  async function review() {
    setReviewing(true);
    setError("");
    try {
      setFound((await reviewRecording(recording.id, models.chosen)).suggestions);
    } catch (err) {
      setError(err instanceof NeedsToken ? "" : errorText(err));
    } finally {
      setReviewing(false);
    }
  }

  // leave takes suggestion s off the list.
  function leave(s: Reviewed) {
    setFound((list) => (list ?? []).filter((o) => o !== s));
  }

  // accept deletes the step suggestion s names, found by its id among the
  // steps as they are now, as an earlier delete moves the steps after it;
  // the suggestion stays when the delete was not made.
  async function accept(s: Reviewed) {
    const at = recording.steps.findIndex((st) => st.id === s.step);
    if (at < 0 || (await onDelete(at))) {
      leave(s);
    }
  }

  return (
    <section className="card">
      <div className="card-head">
        <h2>Review with an agent</h2>
      </div>
      <p className="quiet small">
        A model reads the draft, with the values you typed (sealed ones only as their names), and points out steps that
        would fail or do wrong when played. It suggests deletes and notes only, never a value; you accept or dismiss each.
      </p>
      <div className="actions">
        <ModelSelect models={models} />
        <button className="small" disabled={!models.chosen || reviewing} onClick={review}>
          {reviewing ? "Reading the draft…" : "Review the draft"}
        </button>
      </div>
      {found && found.length === 0 && <p className="notice good">The agent found nothing to change.</p>}
      {found?.map((s) => (
        <div key={s.kind + s.step + s.at} className="grid" style={{ gap: 6 }}>
          <p>
            <span className="tag">{s.kind === "delete" ? "Delete" : "Note"}</span> {named(s.step)}
          </p>
          <p className="quiet small">{s.why}</p>
          <div className="actions">
            {s.kind === "delete" && (
              <button className="small" onClick={() => accept(s)}>
                Accept
              </button>
            )}
            <button className="small link" onClick={() => leave(s)}>
              Dismiss
            </button>
          </div>
        </div>
      ))}
      {error && <p className="notice bad">{error}</p>}
    </section>
  );
}
