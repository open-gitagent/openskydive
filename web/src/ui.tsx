// What the screens share: a screen's head, a status, tabs, the computer
// picker, an action run one at a time, times in words, what the browser
// keeps, and a workflow's steps as an outline, nested in their for each and
// if.

import { useEffect, useId, useState, type KeyboardEvent, type ReactNode } from "react";
import { chat, listModels, modeOf, NeedsToken, type Agent, type Computer, type Health, type IfCondition, type Input, type InUse, type Offered, type Session, type Step, type Target, type Usage, type VaultTest, type WorkflowVersion } from "./api";

// PageHead is a screen's head: its title, a line on what it is for, and its
// actions on the right. The top bar names the section, so the head does
// not.
export function PageHead({ title, lead, children }: { title: ReactNode; lead?: ReactNode; children?: ReactNode }) {
  return (
    <header className="page-head">
      <div className="titles">
        <h1>{title}</h1>
        {lead && <p className="lead">{lead}</p>}
      </div>
      {children && <div className="actions">{children}</div>}
    </header>
  );
}

// Tabs is a row of tabs over the panel they choose, as a screen reader
// expects them: the panel names its tab, the chosen tab alone takes the
// Tab key, and the arrow keys, Home and End move to another and choose it.
export function Tabs<T extends string>({
  tabs,
  chosen,
  onChoose,
  label,
  panelClass,
  children,
}: {
  tabs: [T, ReactNode][];
  chosen: T;
  onChoose: (t: T) => void;
  label?: string;
  panelClass?: string;
  children: ReactNode;
}) {
  const id = useId();

  // moved chooses the tab a key moves to, and puts the focus on it.
  function moved(e: KeyboardEvent) {
    const at = tabs.findIndex(([t]) => t === chosen);
    const to: Record<string, number> = { ArrowRight: at + 1, ArrowLeft: at - 1, Home: 0, End: tabs.length - 1 };
    if (!(e.key in to)) {
      return;
    }
    e.preventDefault();
    const [next] = tabs[(to[e.key] + tabs.length) % tabs.length];
    onChoose(next);
    document.getElementById(`${id}-${next}`)?.focus();
  }

  return (
    <>
      <div className="tabs" role="tablist" aria-label={label} onKeyDown={moved}>
        {tabs.map(([t, words]) => (
          <button
            key={t}
            type="button"
            role="tab"
            id={`${id}-${t}`}
            aria-selected={t === chosen}
            aria-controls={`${id}-panel`}
            tabIndex={t === chosen ? 0 : -1}
            onClick={() => onChoose(t)}
          >
            {words}
          </button>
        ))}
      </div>
      <div role="tabpanel" id={`${id}-panel`} aria-labelledby={`${id}-${chosen}`} className={panelClass}>
        {children}
      </div>
    </>
  );
}

// ComputerSelect is the computer picker: the computers by name, after a
// blank choice that says they are still being read (computers null), that
// there are none (none, or the usual words), or to choose one.
export function ComputerSelect({
  computers,
  value,
  onChange,
  none = "No computers yet: add one first",
}: {
  computers: Computer[] | null;
  value: string;
  onChange: (id: string) => void;
  none?: string;
}) {
  return (
    <select value={value} onChange={(e) => onChange(e.target.value)} required>
      <option value="">{!computers ? "Reading the computers…" : computers.length === 0 ? none : "Choose a computer"}</option>
      {computers?.map((c) => (
        <option key={c.id} value={c.id}>
          {c.name}
        </option>
      ))}
    </select>
  );
}

// InputFields are the fields for a workflow's inputs but its rows, by
// name, each holding its value in values. A sealed one is typed hidden, as
// a password is, and kept from the browser's suggestions; a text with no
// default must be given, as an empty one would play as empty.
export function InputFields({ fields, values, onChange }: { fields: Input[]; values: Record<string, string>; onChange: (v: Record<string, string>) => void }) {
  return fields.map((i) => (
    <label key={i.Name} className="field">
      <span>
        {i.Name}
        {i.Type === "sealed" && " · sealed"}
      </span>
      <input
        type={i.Type === "sealed" ? "password" : "text"}
        value={values[i.Name] ?? ""}
        onChange={(e) => onChange({ ...values, [i.Name]: e.target.value })}
        required={i.Type === "text" && i.Default == null}
        autoComplete="off"
      />
    </label>
  ));
}

// ModelChoice is one model a person can choose: ref is how it is named,
// "connector:name", and name what it is called there, with the model it
// answers with when it is an agent that stands in for one.
export interface ModelChoice {
  ref: string;
  connector: string;
  name: string;
}

// modelChoices are the models offered, each as a choice, in the order
// they came.
export function modelChoices(offered: Offered[]): ModelChoice[] {
  return offered.flatMap((o) =>
    o.models.map((m) => ({ ref: `${o.connector}:${m.id}`, connector: o.connector, name: m.model ? `${m.name} (${m.model})` : m.name })),
  );
}

// usualModel is the model chosen until a person chooses another, when the
// Console's services offer it.
export const usualModel = "openai:gpt-5.5";

// usualLiveModel is the model chosen with the live harness, which needs a
// real-time one.
export const usualLiveModel = "openai:gpt-realtime-2.1";

// Models are the models for a person to choose one of: the choices, the
// one chosen, "" for none, the way to choose another, and why they could
// not be listed, as on a Console with no key for a model service.
export interface Models {
  choices: ModelChoice[];
  chosen: string;
  choose: (ref: string) => void;
  error: string;
}

// useModels lists the models once: usualModel is chosen when it is among
// them, else the first, until the person chooses another.
export function useModels(): Models {
  const [choices, setChoices] = useState<ModelChoice[]>([]);
  const [chosen, choose] = useState("");
  const [error, setError] = useState("");

  useEffect(() => {
    listModels().then(
      (offered) => {
        const list = modelChoices(offered);
        setChoices(list);
        choose((c) => c || (list.find((m) => m.ref === usualModel) ?? list[0])?.ref || "");
        setError(offered.find((o) => o.problem)?.problem ?? "");
      },
      (err) => setError(err instanceof NeedsToken ? "" : errorText(err)),
    );
  }, []);

  return { choices, chosen, choose, error };
}

// ModelSelect is the choice of a model, by name, under its connector. It
// is as wide as its place makes a select: a field's width, or its words'
// beside a button (.actions).
export function ModelSelect({ models }: { models: Models }) {
  const connectors = [...new Set(models.choices.map((m) => m.connector))];
  return (
    <select aria-label="Model" value={models.chosen} onChange={(e) => models.choose(e.target.value)} required>
      {models.choices.length === 0 && <option value="">No models</option>}
      {connectors.map((connector) => (
        <optgroup key={connector} label={connector}>
          {models.choices
            .filter((m) => m.connector === connector)
            .map((m) => (
              <option key={m.ref} value={m.ref}>
                {m.name}
              </option>
            ))}
        </optgroup>
      ))}
    </select>
  );
}

// useAction runs a screen's actions one at a time. busy names the action on
// its way, "" for none, for its button to say so and every button to wait;
// error is the last one's failure in words, none when the Console asked for
// its access token, which the frame asks the person for. act says whether
// the action was done; one asked for while another is on its way is not.
export function useAction() {
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");

  // act runs f as the action named name.
  async function act(name: string, f: () => Promise<unknown>): Promise<boolean> {
    if (busy !== "") {
      return false;
    }
    setBusy(name);
    setError("");
    try {
      await f();
      return true;
    } catch (err) {
      setError(err instanceof NeedsToken ? "" : errorText(err));
      return false;
    } finally {
      setBusy("");
    }
  }

  return { busy, error, setError, act };
}

// The states a status shows: running in navy, done in green with a tick,
// failed in red, anything else quiet.
export type State = "running" | "done" | "failed" | "idle";

// Status is a state in words, after its mark.
export function Status({ state, children }: { state: State; children: ReactNode }) {
  return <span className={`status ${state}`}>{children}</span>;
}

// outcomeState is the state a session's or a row's outcome shows: running
// while it has none.
export function outcomeState(outcome: string | undefined): State {
  switch (outcome) {
    case undefined:
    case "":
      return "running";
    case "done":
      return "done";
    case "stopped":
    case "skipped":
      return "idle";
  }
  return "failed";
}

// monthNames are the months as when writes them.
const monthNames = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

// when is a time as people read it, the same on every screen: its day and
// time, as "26 Nov, 15:01", with the year when it is not this year, as
// "26 Nov 2025, 15:01". Today's has its day too, as a time alone is read
// as any day's.
export function when(at: string | undefined): string {
  if (!at) {
    return "";
  }
  const d = new Date(at);
  const year = d.getFullYear() === new Date().getFullYear() ? "" : ` ${d.getFullYear()}`;
  const two = (n: number) => String(n).padStart(2, "0");
  return `${d.getDate()} ${monthNames[d.getMonth()]}${year}, ${two(d.getHours())}:${two(d.getMinutes())}`;
}

// clock is a time to the second, such as "14:02:37", for events that
// come seconds apart within one run or chat, whose day its head gives
// (when).
export function clock(at: string): string {
  return new Date(at).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" });
}

// took is how long from start to end, or to now while running, such as
// "2m 47s".
export function took(start: string, end?: string): string {
  return duration(((end ? new Date(end) : new Date()).getTime() - new Date(start).getTime()) / 1000);
}

// duration is a number of seconds in words, such as "2m 47s" or "12s".
export function duration(seconds: number): string {
  const s = Math.max(0, Math.round(seconds));
  const m = Math.floor(s / 60);
  return m > 0 ? `${m}m ${s % 60}s` : `${s}s`;
}

// Stat is one figure over its label, with the whole it is part of when
// there is one, such as "34 of 40".
export function Stat({ label, of, children }: { label: string; of?: number; children: ReactNode }) {
  return (
    <div className="stat">
      <span className="figure">
        {children}
        {of !== undefined && <span className="stat-of"> of {of}</span>}
      </span>
      <span className="label">{label}</span>
    </div>
  );
}

// kept reads a choice this browser keeps for the page, "" when it keeps
// none or keeps no storage, as in a private window, where reading it
// throws.
export function kept(key: string): string {
  try {
    return localStorage.getItem(key) ?? "";
  } catch {
    return "";
  }
}

// keep keeps a choice for the page in this browser, when it can; a browser
// that keeps nothing keeps it for this page only.
export function keep(key: string, value: string): void {
  try {
    localStorage.setItem(key, value);
  } catch {
    // Nothing to do: the page works on without it.
  }
}

// usageWords is what an agent used of its model in words, such as
// "1,280 tokens · $0.0031", or "1,280 tokens" when its cost is not known;
// "—" when it used nothing.
export function usageWords(u: Usage | undefined): string {
  if (!u) return "—";
  const tokens = `${(u.input_tokens + u.output_tokens).toLocaleString()} tokens`;
  return u.cost_usd ? `${tokens} · $${u.cost_usd.toFixed(4)}` : tokens;
}

// outcomeWords is a session's or a row's outcome in words: running while
// it has none.
export function outcomeWords(outcome: string | undefined): string {
  switch (outcome) {
    case undefined:
    case "":
      return "Running";
    case "done":
      return "Done";
    case "failed":
      return "Failed";
    case "stopped":
      return "Stopped";
    case "skipped":
      return "Skipped";
    case "needs_person":
      return "Needs a person";
  }
  return outcome;
}

// runName is what a run is called in a list: its workflow's name, its id
// when the name is not known, "Chat with the agent" for a chat, which
// plays no workflow, or "Trial of" its recording, by its name in
// recordings when known.
export function runName(run: Session, workflows: Map<string, string>, recordings = new Map<string, string>()): string {
  if (run.trial_of) {
    return `Trial of ${recordings.get(run.trial_of) ?? "a recording"}`;
  }
  return modeOf(run) === chat ? "Chat with the agent" : workflows.get(run.workflow) ?? run.workflow;
}

// inUseWords says which session holds a computer and since when, with a
// link to open it, where a person can end it.
export function inUseWords(s: InUse): ReactNode {
  return (
    <>
      {s.chat ? "A chat" : s.trial_of ? "A trial of a recording" : "A run"} since {when(s.started_at)} holds this computer: <a href={`#/runs/${encodeURIComponent(s.id)}`}>open it</a>.
    </>
  );
}

// ComputerState says whether the chosen computer can take a session, from
// the session running there and its last health check: whether an agent
// can step in, and whether the agent may take screenshots there.
export function ComputerState({ computer }: { computer: Computer }) {
  const last = computer.last_health_check;
  const screenshots = last?.health?.screenshots;
  const shots = screenshots && (
    <span className="quiet small">
      Screenshots {screenshots}: <a href="#/computers">change</a>
    </span>
  );
  if (computer.in_use) {
    return (
      <div className="actions">
        <Status state="running">In use</Status>
        <span className="small">{inUseWords(computer.in_use)} Start once it ends.</span>
      </div>
    );
  }
  if (!last) {
    return (
      <div className="actions">
        <Status state="idle">Not checked</Status>
        <span className="quiet small">Check its health on Computers to see whether it is ready.</span>
        {shots}
      </div>
    );
  }
  return (
    <div className="actions">
      {last.problem ? <Status state="failed">Not ready</Status> : <Status state="done">Ready</Status>}
      <span className="quiet small">
        {agentWords(last.health)}
      </span>
      {shots}
      {last.problem && <span className="problem small">{last.problem}</span>}
    </div>
  );
}

// agentWords says whether the agent can work on a computer whose health is
// health, and in which harness: the same words on every screen.
export function agentWords(health: Health | undefined): string {
  if (!health) {
    return "—";
  }
  if (!health.vault) {
    return "No vault holds the key of the agent's model: it plays as recorded only.";
  }
  return health.gitagent ? "The agent can step in, in gitagent or Comm Head's own loop." : "The agent can step in, in Comm Head's own loop: gitagent is not installed.";
}

// harnessOn is the harness agent runs in on computer: live when the agent
// asks for it, Comm Head's own loop when the agent asks for that or the
// computer has no gitagent, else gitagent, as Comm Head chooses.
export function harnessOn(agent: Agent, computer: Computer | undefined): string {
  if (agent.harness === "live") {
    return "live";
  }
  return agent.harness === "own" || !computer?.last_health_check?.health?.gitagent ? "Comm Head's own loop" : "gitagent";
}

// whyNoAgent is why no agent can work on computer, stepping in or in a
// chat, or null when one can: a vault there must hold the key the agent
// calls its model with, and an agent must be defined on the Agents
// screen. gitagent is not needed: without it, the agent runs in Comm
// Head's own loop.
//
// The reason is the real one: a computer never checked, or whose Comm Head
// did not answer its last check, is said to be so, not to have no vault,
// as whether it has one is not known.
export function whyNoAgent(computer: Computer | undefined, agents: Agent[]): ReactNode {
  if (!computer) {
    return "Choose a computer first.";
  }
  const last = computer.last_health_check;
  if (!last) {
    return (
      <>
        This computer has not been checked yet, so whether the agent can work there is not known: check its health on{" "}
        <a href="#/computers">Computers</a>.
      </>
    );
  }
  if (!last.health) {
    return (
      <>
        This computer's Comm Head did not answer its last health check ({last.problem}), so whether the agent can work
        there is not known: check its health again on <a href="#/computers">Computers</a>.
      </>
    );
  }
  if (!last.health.vault) {
    return (
      <>
        This computer has no vault, so the agent has no key for its model: set one on the <a href="#/vault">Vault</a> page.
      </>
    );
  }
  if (agents.length === 0) {
    return (
      <>
        No agents yet: <a href="#/agents">add one</a>.
      </>
    );
  }
  return null;
}

// typing is whether a key went to a field the person types in, where "n"
// and "/" are letters, not shortcuts.
export function typing(target: EventTarget | null): boolean {
  return target instanceof HTMLElement && (target.isContentEditable || ["INPUT", "SELECT", "TEXTAREA"].includes(target.tagName));
}

// vaultNames are the kinds of vault as people know them.
export const vaultNames: Record<string, string> = { azure: "Azure Key Vault", aws: "AWS Secrets Manager", env: "Development vault (Comm Head's environment)" };

// signInWords is how Comm Head signs in to its vault, as its health check
// names it, in words, the same on the computer's card and on Vault:
// "managed identity" is "Signs in as the machine's managed identity".
export function signInWords(signIn: string): string {
  const words: Record<string, string> = {
    "managed identity": "Signs in as the machine's managed identity",
    "app credentials": "Signs in with an app registration's credentials, set on the computer",
    "instance role": "Signs in as the machine's instance role",
    "access key": "Signs in with an access key, set on the computer",
    none: "Needs no sign-in: it reads Comm Head's own environment",
  };
  return words[signIn] ?? `Signs in with ${signIn}`;
}

// vaultTestWords is what a test of a computer's vault found, the same on
// the computer's card and on Vault.
export function vaultTestWords(t: VaultTest): string {
  return t.connected ? "Connected: Comm Head signed in to the vault it uses, and may read from it." : t.problem ?? "";
}

// systemNames are the systems as people know them.
export const systemNames: Record<string, string> = { windows: "Windows", darwin: "macOS", linux: "Linux" };

// FileProblem is the Console's words on a file it refused, each broken
// rule on a line of its own, such as "line 12: steps[3] (s4): ...".
export function FileProblem({ text }: { text: string }) {
  return (
    <div className="notice bad">
      {text.split("\n").map((line, i) => (
        <p key={i}>{line}</p>
      ))}
    </div>
  );
}

// readable is a text with each ${{ row.x }} as "the row's x" and each
// ${{ inputs.x }} as "input x", as a person would read it.
function readable(text: string): string {
  return text
    .replace(/\$\{\{\s*row\.([\w-]+)\s*\}\}/g, "the row's $1")
    .replace(/\$\{\{\s*inputs\.([\w-]+)\s*\}\}/g, "input $1");
}

// workflowLabel is a workflow as a picker or the jump list names it: its
// name, then its newest version and when that was saved, as "Bank
// accounts · v3, saved 26 Nov, 15:01", so two of one name can be told
// apart.
export function workflowLabel(w: WorkflowVersion): string {
  return `${w.name} · v${w.version}, saved ${when(w.saved_at)}`;
}

// computerName is the name of the computer with id, from names, or "a
// removed computer" for one the Console no longer has: a run keeps only its
// computer's id, which means nothing to a person, and a computer added
// again is given a new one.
export function computerName(names: Map<string, string>, id: string): string {
  return names.get(id) ?? "a removed computer";
}

// errorText is an error's words for the screen.
export function errorText(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}

// stepKind is the kind of action a step takes, in a word.
export function stepKind(s: Step): string {
  if (s.Open) return "Open";
  if (s.Find) return "Find";
  if (s.Set) return s.Set.Role === "combobox" ? "Choose" : "Set";
  if (s.Click) return "Click";
  if (s.Press) return "Press";
  if (s.WaitFor) return "Wait";
  if (s.Hover) return "Point";
  if (s.ForEach) return "Each row";
  if (s.If) return "If";
  return "";
}

// stepTarget is the element a step acts on, if it acts on one.
export function stepTarget(s: Step): Target | undefined {
  return s.Set ?? s.Click ?? s.Press ?? s.Find ?? s.WaitFor ?? s.Hover ?? undefined;
}

// targetText is where an element is, as a person would say it: its
// window, the containers it is in, and its row.
export function targetText(t: Target | undefined): string {
  if (!t) {
    return "";
  }
  const parts: string[] = [];
  if (t.Window) parts.push(`window "${t.Window}"`);
  else if (t.App) parts.push(`app ${t.App}`);
  for (const c of t.In ?? []) {
    parts.push(c.Name ? `${c.Role ?? ""} "${c.Name}"`.trim() : c.Role ?? "");
  }
  if (t.Row && t.Row.length > 0) parts.push(`row ${t.Row.map((r) => `"${r}"`).join(", ")}`);
  return readable(parts.join(" › "));
}

// otherWays says the other ways a step finds its element when its role and
// name find none or several, such as `Also found by its label "Date of
// Birth"`; "" when it has none.
export function otherWays(t: Target | undefined): string {
  const ways = [t?.Label && `its label "${t.Label}"`, t?.Placeholder && `its hint "${t.Placeholder}"`].filter(Boolean);
  return ways.length > 0 ? `Also found by ${ways.join(", or ")}` : "";
}

// conditionText is an if's condition in words.
export function conditionText(c: IfCondition): string {
  if (c.When) {
    return `when ${c.When.replace(/^\$\{\{\s*|\s*\}\}$/g, "").replace(/\brow\.([\w-]+)/g, "the row's $1")}`;
  }
  if (c.Shows) {
    const name = c.Shows.Name ?? c.Shows.Role ?? "it";
    const what = name.startsWith("${{") ? readable(name) : `"${name}"`;
    const where = c.Shows.Window ? ` in "${c.Shows.Window}"` : "";
    return c.Shows.Gone ? `when ${what} is not shown${where}` : `when ${what} shows${where}`;
  }
  return "";
}

// acting counts the steps that act among steps, those inside a for each
// or an if too.
function acting(steps: Step[] | null | undefined): number {
  return (steps ?? []).reduce((sum, s) => sum + (s.ForEach || s.If ? acting(s.ForEach?.Steps) + acting(s.If?.Then) + acting(s.If?.Else) : 1), 0);
}

// Outline is a workflow's steps, numbered in order, each for each and if
// holding its own, with how many steps it holds and a line where it ends,
// so a long block's steps are told from those after it. A step whose id is in pick can be ticked, by its number
// there, for a wrap; side draws what goes at a step's end, and after the
// words of a for each or an if; note draws a line under a step's words,
// as why it failed in a trial.
export function Outline({
  steps,
  pick,
  picked,
  onPick,
  side,
  note,
}: {
  steps: Step[] | null | undefined;
  pick?: Map<string, number>;
  picked?: Set<number>;
  onPick?: (n: number) => void;
  side?: (s: Step) => ReactNode;
  note?: (s: Step) => ReactNode;
}) {
  let n = 0;

  // list draws steps, numbering each step that acts.
  function list(items: Step[] | null | undefined): ReactNode {
    return (items ?? []).map((s) => {
      if (s.ForEach || s.If) {
        const inside = acting(s.ForEach ? s.ForEach.Steps : s.If?.Then);
        const first = n + 1;
        const steps = inside === 1 ? `step ${String(first).padStart(2, "0")}` : `steps ${String(first).padStart(2, "0")}–${String(first + inside - 1).padStart(2, "0")}`;
        return (
          <div key={s.ID}>
            <div className="block-head">
              <span className="tag violet">{s.ForEach ? "For each row" : "Only when"}</span>
              <span className="quiet small">
                {s.If ? conditionText(s.If) : "once for each row of the rows file"}
                {s.ForEach?.Restart === "each_row" && " · each row starts from the start page"}
                {inside > 0 && <span className="faint"> · {steps}</span>}
              </span>
              {side?.(s)}
            </div>
            <div className="block">
              {list(s.ForEach ? s.ForEach.Steps : s.If?.Then)}
              {s.If?.Else && s.If.Else.length > 0 && (
                <>
                  <div className="block-head">
                    <span className="tag">Otherwise</span>
                  </div>
                  {list(s.If.Else)}
                </>
              )}
              <div className="block-end faint small">{s.ForEach ? "End of each row: the next row starts again from step " + String(first).padStart(2, "0") : "End of only when"}</div>
            </div>
          </div>
        );
      }
      n++;
      const at = pick?.get(s.ID);
      const chosen = at !== undefined && picked?.has(at);
      return (
        <div key={s.ID} className={`step${chosen ? " selected" : ""}`}>
          <span className="n">
            {at !== undefined && onPick ? (
              <label className="check" title="Choose this step">
                <input type="checkbox" checked={!!chosen} onChange={() => onPick(at)} aria-label={`Choose step ${n}`} />
                {String(n).padStart(2, "0")}
              </label>
            ) : (
              String(n).padStart(2, "0")
            )}
          </span>
          <span className="kind">{stepKind(s)}</span>
          <span className="what">
            <span>{s.Action}</span>
            {stepTarget(s) && <span className="target">{targetText(stepTarget(s))}</span>}
            {otherWays(stepTarget(s)) && <span className="faint small">{otherWays(stepTarget(s))}</span>}
            {s.Guide && <span className="faint small">{s.Guide}</span>}
            {note?.(s)}
          </span>
          <span className="side">{side?.(s)}</span>
        </div>
      );
    });
  }

  if (!steps || steps.length === 0) {
    return <p className="empty">No steps yet.</p>;
  }
  return <div className="outline">{list(steps)}</div>;
}
