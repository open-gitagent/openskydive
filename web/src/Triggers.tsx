// A workflow's triggers: each with where its calls go and how its records
// stand, the form that makes one, and its secrets, shown once when made or
// rotated.

import { useEffect, useState, type FormEvent } from "react";
import {
  addTrigger,
  listAgents,
  listComputers,
  listTriggerRecords,
  listTriggers,
  NeedsToken,
  revokeTrigger,
  changeTriggerComputers,
  rotateTrigger,
  type Agent,
  type Computer,
  type NewTrigger,
  type Schedule,
  type Trigger,
  type TriggerMade,
  type TriggerRecord,
} from "./api";
import { computerName, ComputerSelect, errorText, FileProblem, Status, useAction, when } from "./ui";

// TriggersTab is workflow id's triggers, on computers of its system.
// columns are its rows input's, for the example call; a workflow with
// none is played by a trigger on a schedule alone.
export function TriggersTab({ id, system, columns }: { id: string; system: string; columns: string[] }) {
  const [list, setList] = useState<Trigger[] | null>(null);
  const [computers, setComputers] = useState<Computer[]>([]);
  const [agents, setAgents] = useState<Agent[]>([]);
  const [made, setMade] = useState<TriggerMade | null>(null);
  const { busy, error, setError, act } = useAction();

  // load reads the triggers again.
  async function load() {
    try {
      setList(await listTriggers(id));
      setError("");
    } catch (err) {
      setError(err instanceof NeedsToken ? "" : errorText(err));
    }
  }

  useEffect(() => {
    load();
    Promise.all([listComputers(), listAgents()]).then(
      ([cs, as]) => {
        // A computer of another system could only fail the sessions it is
        // given; one never checked is offered, as its system is not known.
        setComputers(cs.filter((c) => !c.last_health_check?.health?.system || c.last_health_check.health.system === system));
        setAgents(as);
      },
      (err) => setError(err instanceof NeedsToken ? "" : errorText(err)),
    );
  }, [id]);

  // change runs one of the tab's actions, then reads the triggers again.
  // Actions go one at a time: a second click on Make the trigger while the
  // first is on its way would make a second trigger, whose secrets would
  // replace the first's on the screen before they were kept.
  function change(name: string, f: () => Promise<unknown>): Promise<boolean> {
    return act(name, async () => {
      await f();
      await load();
    });
  }

  const names = new Map(computers.map((c) => [c.id, c.name]));
  const agentNames = new Map(agents.map((a) => [a.id, a.name]));
  const takesRows = columns.length > 0;
  return (
    <>
      <section className="card">
        {takesRows ? (
          <p className="quiet">
            Another system starts this workflow with no one here: it sends records, each a row, to the trigger's address, signed
            with its secret. They play on the trigger's computer when it is free, or with a schedule at its next time, and each
            record's end is sent back to the callback address, signed with the other secret.
          </p>
        ) : (
          <p className="quiet">
            This workflow takes no rows, so a trigger plays it on a schedule: at each of its times, on the trigger's computer, with
            no one here.
          </p>
        )}
      </section>
      {error && <FileProblem text={error} />}
      {made && <Secrets made={made} columns={columns} onClose={() => setMade(null)} />}
      {list?.map((t) => (
        <TriggerCard
          key={t.id}
          trigger={t}
          takesRows={takesRows}
          computer={[t.computer, ...(t.more_computers ?? [])].map((id) => computerName(names, id)).join(", ")}
          several={(t.more_computers ?? []).length > 0}
          agent={t.agent ? agentNames.get(t.agent) ?? t.agent : ""}
          computers={computers}
          onRotate={() => change("rotate", async () => setMade(await rotateTrigger(t.id)))}
          onChange={async (computer, more) => {
            await changeTriggerComputers(t.id, computer, more);
            await load();
          }}
          onRevoke={() => {
            if (confirm(`Revoke ${t.name}? It takes no call again and calls nothing back. This cannot be undone.`)) {
              change("revoke", () => revokeTrigger(t.id));
            }
          }}
        />
      ))}
      <AddTrigger
        computers={computers}
        agents={agents}
        takesRows={takesRows}
        adding={busy === "add"}
        onAdd={(t) =>
          change("add", async () => {
            const made = await addTrigger(id, t);
            setMade(takesRows ? made : null); // with no rows it takes no call: its secrets are of no use
          })
        }
      />
    </>
  );
}

// Secrets shows a trigger's two secrets, once, with how to sign a call and
// an example one with the workflow's columns.
function Secrets({ made, columns, onClose }: { made: TriggerMade; columns: string[]; onClose: () => void }) {
  const example = JSON.stringify({ records: [{ id: "your-record-id", fields: Object.fromEntries(columns.map((c) => [c, "…"])), context: "yours, sent back" }] });
  return (
    <section className="card">
      <div className="card-head">
        <h2>{made.name}: its secrets, shown this once</h2>
        <button className="link" onClick={onClose}>
          I have kept them
        </button>
      </div>
      <dl className="facts">
        <dt>Calls go to</dt>
        <dd>
          <code>POST {location.origin + made.call_path}</code>
        </dd>
        <dt>Call secret</dt>
        <dd>
          <code>{made.secret}</code>
        </dd>
        <dt>Callback secret</dt>
        <dd>
          <code>{made.callback_secret}</code>
        </dd>
      </dl>
      <p className="quiet small">
        Sign each call with the call secret: <code>X-Trigger-Timestamp</code> is the time in unix seconds, and{" "}
        <code>X-Trigger-Signature</code> is <code>sha256=</code> and the hex of HMAC-SHA256 over the timestamp, a dot, and the body. A
        call more than five minutes off is refused. Callbacks are signed the same way with the callback secret.
      </p>
      <p className="quiet small">A call's body, one record or up to 100, each id once:</p>
      <pre className="code">{example}</pre>
    </section>
  );
}

// TriggerCard is one trigger: where and when it plays, where its calls
// and callbacks go, how its newest records stand, and its records on
// request.
function TriggerCard({
  trigger,
  takesRows,
  computer,
  several,
  agent,
  computers,
  onRotate,
  onRevoke,
  onChange,
}: {
  trigger: Trigger;
  takesRows: boolean;
  computer: string;
  several: boolean;
  agent: string;
  computers: Computer[];
  onRotate: () => void;
  onRevoke: () => void;
  onChange: (computer: string, more: string[]) => Promise<void>;
}) {
  const [records, setRecords] = useState<TriggerRecord[] | null>(null);
  const [error, setError] = useState("");
  const [changing, setChanging] = useState(false);
  const [first, setFirst] = useState(trigger.computer);
  const [more, setMore] = useState<string[]>(trigger.more_computers ?? []);

  // change saves the computers chosen, and closes the form.
  async function change(e: FormEvent) {
    e.preventDefault();
    setError("");
    try {
      await onChange(first, more.filter((id) => id !== first));
      setChanging(false);
    } catch (err) {
      setError(errorText(err));
    }
  }
  const counts = Object.entries(trigger.records ?? {});

  // showRecords reads the trigger's records, or hides them.
  async function showRecords() {
    setError("");
    if (records) {
      setRecords(null);
      return;
    }
    try {
      setRecords(await listTriggerRecords(trigger.id));
    } catch (err) {
      setError(errorText(err));
    }
  }
  return (
    <article className="card">
      <div className="card-head">
        <h2>{trigger.name}</h2>
        {trigger.revoked ? (
          <Status state="idle">Revoked</Status>
        ) : (
          <Status state="done">{takesRows ? "Taking calls" : "On its schedule"}</Status>
        )}
      </div>
      <dl className="facts">
        <dt>Plays on</dt>
        <dd>
          {computer}, {agent ? `with ${agent} stepping in` : "as recorded"}
        </dd>
        <dt>When</dt>
        <dd>
          {trigger.schedule
            ? scheduleWords(trigger.schedule)
            : several
              ? "As its records come, on whichever of its computers is free"
              : "As its records come, once the computer is free"}
          {trigger.next_at && !trigger.revoked && <span className="faint"> · next {when(trigger.next_at)}</span>}
        </dd>
        {takesRows && (
          <>
            <dt>Calls go to</dt>
            <dd>
              <code>{location.origin + trigger.call_path}</code>
            </dd>
            <dt>Callbacks go to</dt>
            <dd>
              <code>{trigger.callback_url}</code>
            </dd>
            <dt>Records</dt>
            <dd>{counts.length === 0 ? "None yet" : counts.map(([status, n]) => `${n} ${status}`).join(", ")}</dd>
          </>
        )}
        <dt>Made</dt>
        <dd>{when(trigger.created_at)}</dd>
      </dl>
      <div className="actions">
        {takesRows && (
          <button className="quiet" onClick={showRecords}>
            {records ? "Hide records" : "Records"}
          </button>
        )}
        {!trigger.revoked && (
          <>
            {takesRows && (
              <button className="quiet" onClick={onRotate}>
                New secrets
              </button>
            )}
            <button className="quiet" onClick={() => setChanging(!changing)}>
              {changing ? "Keep the computers" : "Change computers"}
            </button>
            <button className="link danger" onClick={onRevoke}>
              Revoke
            </button>
          </>
        )}
      </div>
      {changing && (
        <form className="form" onSubmit={change}>
          <ComputerPicker computers={computers} computer={first} more={more} onComputer={setFirst} onMore={setMore} />
          <p className="faint small">Records still queued go to the computers saved here; those playing end where they play.</p>
          <div className="actions">
            <button type="submit" disabled={!first}>
              Save the computers
            </button>
          </div>
        </form>
      )}
      {error && <p className="notice bad">{error}</p>}
      {records && (
        <div className="table-wrap">
          <table>
            <thead>
              <tr>
                <th>Record</th>
                <th>Status</th>
                <th>Why</th>
                <th>Run</th>
                <th>Callback</th>
              </tr>
            </thead>
            <tbody>
              {records.map((r) => (
                <tr key={r.id}>
                  <td>
                    <code>{r.id}</code>
                  </td>
                  <td>{r.status}</td>
                  <td className="small">{r.message}</td>
                  <td>{r.session && <a href={`#/runs/${encodeURIComponent(r.session)}`}>row {r.row}</a>}</td>
                  <td className="small">
                    {r.callback_attempts === 0 ? "—" : r.callback_error ? `not heard (${r.callback_attempts} tries): ${r.callback_error}` : "heard"}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          {records.length === 0 && <p className="quiet small">No records yet.</p>}
        </div>
      )}
    </article>
  );
}

// dayNames are the days a schedule names, Monday first, with their words.
const dayNames: [string, string][] = [
  ["mon", "Mon"],
  ["tue", "Tue"],
  ["wed", "Wed"],
  ["thu", "Thu"],
  ["fri", "Fri"],
  ["sat", "Sat"],
  ["sun", "Sun"],
];

// scheduleWords is a schedule in words, such as "At 09:00 and 17:30, Mon,
// Tue, Wed (Asia/Kolkata)".
function scheduleWords(s: Schedule): string {
  const times = s.times.length > 1 ? `${s.times.slice(0, -1).join(", ")} and ${s.times[s.times.length - 1]}` : s.times[0];
  const days = s.days?.length ? dayNames.filter(([d]) => s.days?.includes(d)).map(([, w]) => w).join(", ") : "every day";
  return `At ${times}, ${days} (${s.zone || "UTC"})`;
}

// localZone is this browser's time zone, which a new schedule starts in.
function localZone(): string {
  return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
}

// ComputerPicker is where a trigger plays: its computer, and the others
// its records may play on too, whichever is free.
function ComputerPicker({
  computers,
  computer,
  more,
  onComputer,
  onMore,
}: {
  computers: Computer[];
  computer: string;
  more: string[];
  onComputer: (id: string) => void;
  onMore: (ids: string[]) => void;
}) {
  return (
    <>
      <label className="field">
        <span>Plays on</span>
        <ComputerSelect computers={computers} value={computer} onChange={onComputer} none="No computer of this workflow's system" />
      </label>
      {computer && computers.length > 1 && (
        <div className="field">
          <span>Also on</span>
          {computers
            .filter((c) => c.id !== computer)
            .map((c) => (
              <label key={c.id} className="check small">
                <input
                  type="checkbox"
                  checked={more.includes(c.id)}
                  onChange={() => onMore(more.includes(c.id) ? more.filter((id) => id !== c.id) : [...more, c.id])}
                />
                {c.name}
              </label>
            ))}
          <span className="faint small">With more than one, its records play on whichever is free.</span>
        </div>
      )}
    </>
  );
}

// AddTrigger is the form that makes a trigger: its name, the computer it
// plays on, as recorded or with an agent, where its callbacks go, and,
// if it has one, its schedule, which a workflow with no rows needs and
// which then has no callbacks.
function AddTrigger({
  computers,
  agents,
  takesRows,
  adding,
  onAdd,
}: {
  computers: Computer[];
  agents: Agent[];
  takesRows: boolean;
  adding: boolean;
  onAdd: (t: NewTrigger) => Promise<boolean>;
}) {
  const [name, setName] = useState("");
  const [computer, setComputer] = useState("");
  const [more, setMore] = useState<string[]>([]);
  const [agent, setAgent] = useState("");
  const [callback, setCallback] = useState("");
  const [scheduled, setScheduled] = useState(!takesRows);
  const [days, setDays] = useState<string[]>([]);
  const [times, setTimes] = useState("");
  const [zone, setZone] = useState(localZone);
  const onSchedule = scheduled || !takesRows;

  // add sends the form, and once the trigger is made empties its name, so
  // pressing again does not make a second one by mistake.
  async function add(e: FormEvent) {
    e.preventDefault();
    const also = more.filter((id) => id !== computer);
    const t: NewTrigger = { name: name.trim(), computer, agent, more_computers: also.length > 0 ? also : undefined };
    if (takesRows) {
      t.callback_url = callback.trim();
    }
    if (onSchedule) {
      t.schedule = { days, times: times.split(",").map((x) => x.trim()).filter(Boolean), zone: zone.trim() };
    }
    if (await onAdd(t)) {
      setName("");
    }
  }

  return (
    <form className="card form" onSubmit={add}>
      <div className="card-head">
        <h2>Add a trigger</h2>
      </div>
      <div className="row">
        <label className="field">
          <span>Name</span>
          <input value={name} onChange={(e) => setName(e.target.value)} placeholder="Bank account requests" required />
        </label>
        <ComputerPicker computers={computers} computer={computer} more={more} onComputer={setComputer} onMore={setMore} />
        <label className="field">
          <span>Agent</span>
          <select value={agent} onChange={(e) => setAgent(e.target.value)}>
            <option value="">None: as recorded</option>
            {agents.map((a) => (
              <option key={a.id} value={a.id}>
                {a.name} steps in
              </option>
            ))}
          </select>
        </label>
      </div>
      {takesRows && (
        <label className="field">
          <span>Callback address</span>
          <input value={callback} onChange={(e) => setCallback(e.target.value)} placeholder="https://requests.example.com/bank-callbacks" required />
          <span className="hint">Each record's end is sent here, signed. It must be https and not a private address.</span>
        </label>
      )}
      {takesRows && (
        <label className="check">
          <input type="checkbox" checked={scheduled} onChange={(e) => setScheduled(e.target.checked)} />
          Play its records on a schedule, not as they come
        </label>
      )}
      {onSchedule && (
        <div className="row">
          <label className="field">
            <span>At</span>
            <input value={times} onChange={(e) => setTimes(e.target.value)} placeholder="09:00, 17:30" required />
            <span className="hint">
              {takesRows ? "The records that came before each time play then." : "The workflow plays at each time."} Hours and
              minutes, 24-hour.
            </span>
          </label>
          <fieldset className="field">
            <span>On</span>
            <div className="days">
              {dayNames.map(([d, w]) => (
                <label key={d} className="check">
                  <input
                    type="checkbox"
                    checked={days.includes(d)}
                    onChange={(e) => setDays((old) => (e.target.checked ? [...old, d] : old.filter((x) => x !== d)))}
                  />
                  {w}
                </label>
              ))}
            </div>
            <span className="hint">None ticked is every day.</span>
          </fieldset>
          <label className="field">
            <span>Time zone</span>
            <input value={zone} onChange={(e) => setZone(e.target.value)} placeholder="Asia/Kolkata" />
          </label>
        </div>
      )}
      <div className="actions">
        <button type="submit" disabled={adding}>
          {adding ? "Making it…" : "Make the trigger"}
        </button>
      </div>
    </form>
  );
}
