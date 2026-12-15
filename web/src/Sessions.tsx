// The runs' screen: every run the Console keeps, newest first, in status
// tabs with their counts, narrowed by computer, workflow and mode or
// searched, each opening its live view. It also holds what the overview
// shares with it: the runs read again every few seconds, and a run's rows
// as words over a thin bar.

import { useEffect, useRef, useState, type ReactNode } from "react";
import {
  agentStepsIn,
  asRecorded,
  chat,
  listAgents,
  listComputers,
  listRecordings,
  listSessions,
  listWorkflows,
  modeOf,
  NeedsToken,
  type Computer,
  type Session,
} from "./api";
import { go } from "./route";
import { computerName, errorText, outcomeState, outcomeWords, PageHead, runName, type State, Status, Tabs, took, typing, when, workflowLabel } from "./ui";
import "./Runs.css";

// runsListed is how many runs the Runs screen lists, the newest: it reads
// them every few seconds, and each run read costs the Console a query.
export const runsListed = 200;

// useRuns reads the newest limit runs, newest first, the computers and
// each workflow's name and label (workflowLabel) by its id, and reads them again every `every`
// milliseconds while the screen is open. runs is null until the first
// answer. With trials, the trials of recordings' drafts are among the
// runs, and each recording's name is read by its id too.
//
// The next read starts only once the last one answered, so an older answer
// never hides a newer one. Reading stops when the Console asks for its
// access token: the frame asks the person and opens the screen afresh.
export function useRuns(every: number, limit: number, trials = false) {
  const [runs, setRuns] = useState<Session[] | null>(null);
  const [computers, setComputers] = useState<Computer[]>([]);
  const [workflows, setWorkflows] = useState(new Map<string, string>());
  const [labels, setLabels] = useState(new Map<string, string>());
  const [recordings, setRecordings] = useState(new Map<string, string>());
  const [error, setError] = useState("");

  useEffect(() => {
    let open = true;
    let timer = 0;

    // read reads them all once, then waits to read them again.
    async function read() {
      try {
        const [ss, cs, ws, rs] = await Promise.all([
          listSessions(limit, { trials }),
          listComputers(),
          listWorkflows(),
          trials ? listRecordings(1000) : Promise.resolve([]),
        ]);
        if (!open) {
          return;
        }
        setRuns(ss);
        setComputers(cs);
        setWorkflows(new Map(ws.map((w) => [w.id, w.name])));
        setLabels(new Map(ws.map((w) => [w.id, workflowLabel(w)])));
        setRecordings(new Map(rs.map((r) => [r.id, r.name])));
        setError("");
      } catch (err) {
        if (!open || err instanceof NeedsToken) {
          return;
        }
        setError(errorText(err));
      }
      if (open) {
        timer = window.setTimeout(read, every);
      }
    }

    read();
    return () => {
      open = false;
      clearTimeout(timer);
    };
  }, [every, limit, trials]);

  return { runs, computers, workflows, labels, recordings, error };
}

// RowBar is how far a run's rows are: how many are done of all and how
// many failed, in words, and over them a thin bar with the done in green,
// the failed in red and the rest still to play in a line's grey. A run
// that failed before its first row says so, as its counts are all 0.
export function RowBar({ run }: { run: Session }) {
  const total = run.rows_total;
  if (total === 0) {
    return <span className="faint small">none</span>;
  }
  if (run.failed_before_rows) {
    return <span className="problem small">failed before its first row</span>;
  }
  const done = run.rows_done;
  const failed = run.rows_failed;
  const rest = Math.max(0, total - done - failed);
  return (
    <span className="row-bar">
      <span className="small">
        {done} of {total}
        {failed > 0 && <span className="problem"> · {failed} failed</span>}
      </span>
      <span className="row-bar-track" aria-hidden="true">
        {done > 0 && <span className="row-bar-done" style={{ flexGrow: done }} />}
        {failed > 0 && <span className="row-bar-failed" style={{ flexGrow: failed }} />}
        {rest > 0 && <span style={{ flexGrow: rest }} />}
      </span>
    </span>
  );
}

// modeTags are the words each way a run plays shows in the list.
const modeTags: Record<string, string> = { [asRecorded]: "No agent", [agentStepsIn]: "Agent", [chat]: "Chat" };

// Filter is how the list is narrowed: by status, "" for every run; by
// computer, workflow and mode, "" for any; and by words found in the
// workflow's name or the run's id.
interface Filter {
  status: State | "";
  computer: string;
  workflow: string;
  mode: string;
  search: string;
}

// everyRun is the filter that lets every run through.
const everyRun: Filter = { status: "", computer: "", workflow: "", mode: "", search: "" };

// statusTabs are the status tabs in order, each with its name. A stopped
// run shows as idle.
const statusTabs: [State | "", string][] = [
  ["", "All"],
  ["running", "Running"],
  ["done", "Done"],
  ["failed", "Failed"],
  ["idle", "Stopped"],
];

// emptyTab is what a status tab with no run says, when nothing else
// narrows the list.
const emptyTab: Record<string, string> = {
  running: "Nothing is running now.",
  done: "No run has ended done yet.",
  failed: "No run has failed.",
  idle: "No run was stopped.",
};

// matches is whether a run passes every part of the filter but its
// status, which the tabs count apart. name is its workflow's name.
function matches(run: Session, f: Filter, name: string): boolean {
  if (f.computer && run.computer !== f.computer) return false;
  if (f.workflow && run.workflow !== f.workflow) return false;
  if (f.mode && modeOf(run) !== f.mode) return false;
  const words = f.search.trim().toLowerCase();
  return !words || name.toLowerCase().includes(words) || run.id.toLowerCase().includes(words);
}


// Sessions is the runs' screen. It reads the runs again every 5 seconds.
// The filter lives in the screen, not the address: the frame reads the
// whole hash as the route, so a query there would name another screen.
export function Sessions() {
  const [trials, setTrials] = useState(false);
  // agentNames are the agents' names by id, for a run with an agent.
  const [agentNames, setAgentNames] = useState(new Map<string, string>());
  useEffect(() => {
    listAgents().then((as) => setAgentNames(new Map(as.map((a) => [a.id, a.name]))), () => {});
  }, []);
  const { runs, computers, workflows, labels, recordings, error } = useRuns(5000, runsListed, trials);
  const [filter, setFilter] = useState<Filter>(everyRun);
  const search = useRef<HTMLInputElement>(null);

  useEffect(() => {
    // pressed starts a new run on "n" and goes to the search on "/",
    // unless the person is typing in a field or holds a modifier.
    function pressed(e: KeyboardEvent) {
      if (e.metaKey || e.ctrlKey || e.altKey || typing(e.target)) {
        return;
      }
      if (e.key === "n") {
        e.preventDefault();
        go("/chat/-");
      } else if (e.key === "/") {
        e.preventDefault();
        search.current?.focus();
      }
    }
    window.addEventListener("keydown", pressed);
    return () => window.removeEventListener("keydown", pressed);
  }, []);

  const computerNames = new Map(computers.map((c) => [c.id, c.name]));
  const narrowed = (runs ?? []).filter((r) => matches(r, filter, runName(r, workflows, recordings)));
  const inStatus = (status: State | "") => (status ? narrowed.filter((r) => outcomeState(r.outcome) === status) : narrowed);
  const shown = inStatus(filter.status);
  const filtered = !!(filter.computer || filter.workflow || filter.mode || filter.search.trim());

  // change sets one part of the filter or more, keeping the rest.
  function change(part: Partial<Filter>) {
    setFilter({ ...filter, ...part });
  }

  return (
    <main>
      <PageHead title="Runs" lead="Each workflow played on a computer, and each chat with the agent, newest first. Open one to follow it.">
        <button className="primary" onClick={() => go("/chat/-")} title="New run (N)" aria-keyshortcuts="n">
          New run
        </button>
      </PageHead>
      {error && <p className="notice bad">{error}</p>}
      {runs?.length === runsListed && (
        <p className="quiet small">The newest {runsListed} runs are listed here; older ones are kept, and open from their links.</p>
      )}
      {runs && runs.length === 0 && (
        <div className="card empty">
          <p>No runs yet. Run a workflow on a computer and it shows here as it plays.</p>
          <button onClick={() => go("/chat/-")}>New run</button>
        </div>
      )}
      {runs && runs.length > 0 && (
        <>
          <Tabs
            tabs={statusTabs.map(([status, name]): [State | "", ReactNode] => [
              status,
              <>
                {name}
                <span className="runs-count">{inStatus(status).length}</span>
              </>,
            ])}
            chosen={filter.status}
            onChoose={(status) => change({ status })}
            label="Status"
            panelClass="tab-panel"
          >
            <div className="runs-filters">
              <input
                ref={search}
                type="search"
                value={filter.search}
                onChange={(e) => change({ search: e.target.value })}
                placeholder="Search a workflow or run id  ( / )"
                aria-label="Search runs by workflow or run id"
                aria-keyshortcuts="/"
              />
              <select value={filter.computer} onChange={(e) => change({ computer: e.target.value })} aria-label="Computer">
                <option value="">All computers</option>
                {computers.map((c) => (
                  <option key={c.id} value={c.id}>
                    {c.name}
                  </option>
                ))}
              </select>
              <select value={filter.workflow} onChange={(e) => change({ workflow: e.target.value })} aria-label="Workflow">
                <option value="">All workflows</option>
                {[...labels].map(([id, label]) => (
                  <option key={id} value={id}>
                    {label}
                  </option>
                ))}
              </select>
              <select value={filter.mode} onChange={(e) => change({ mode: e.target.value })} aria-label="Mode">
                <option value="">Any mode</option>
                <option value={asRecorded}>As recorded</option>
                <option value={agentStepsIn}>Agent steps in</option>
                <option value={chat}>Chat</option>
              </select>
              <label className="check">
                <input type="checkbox" checked={trials} onChange={(e) => setTrials(e.target.checked)} />
                Show trials
              </label>
            </div>
            {shown.length === 0 ? (
              <div className="card empty">
                <p>{filtered ? "No run matches these filters." : emptyTab[filter.status]}</p>
                {filtered && (
                  <button className="quiet" onClick={() => change({ computer: "", workflow: "", mode: "", search: "" })}>
                    Clear the filters
                  </button>
                )}
              </div>
            ) : (
              <div className="card flush">
                <div className="table-wrap">
                  <table>
                    <thead>
                      <tr>
                        <th>Status</th>
                        <th>Workflow</th>
                        <th>Computer</th>
                        <th>Mode</th>
                        <th>Started</th>
                        <th>Took</th>
                        <th>Rows</th>
                      </tr>
                    </thead>
                    <tbody>
                      {shown.map((r) => (
                        <tr key={r.id} className="link" onClick={() => go(`/runs/${encodeURIComponent(r.id)}`)}>
                          <td>
                            <Status state={outcomeState(r.outcome)}>{outcomeWords(r.outcome)}</Status>
                          </td>
                          <td>
                            <a href={`#/runs/${encodeURIComponent(r.id)}`}>{runName(r, workflows, recordings)}</a>
                            {r.trial_of && (
                              <span className="faint small">
                                {" "}
                                · <a href={`#/recordings/${encodeURIComponent(r.trial_of)}`}>its recording</a>
                              </span>
                            )}
                            {r.workflow && <span className="faint small"> v{r.workflow_version}</span>}
                          </td>
                          <td>{computerName(computerNames, r.computer)}</td>
                          <td>
                            <span className={modeOf(r) === asRecorded ? "tag" : "tag agent"}>{modeTags[modeOf(r)]}</span>
                            {r.agent && <span className="quiet small"> {r.agent_name || agentNames.get(r.agent) || ""}</span>}
                          </td>
                          <td className="quiet runs-when">{when(r.started_at)}</td>
                          <td className="quiet runs-when">{took(r.started_at, r.ended_at)}</td>
                          <td>
                            <RowBar run={r} />
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </div>
            )}
          </Tabs>
        </>
      )}
    </main>
  );
}
