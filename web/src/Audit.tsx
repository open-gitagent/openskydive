// The audit log: every change made through the Console, who made it and when.

import { useEffect, useState } from "react";
import { listAudit, NeedsToken, type AuditEntry } from "./api";
import { errorText, PageHead, when } from "./ui";
import "./Admin.css";

// refreshEvery is how often the log is read again while it is open, in
// milliseconds.
const refreshEvery = 15_000;

// actionNames are the actions as people say them, every one the Console
// keeps.
const actionNames: Record<string, string> = {
  "computer.add": "Computer added",
  "computer.change": "Computer changed",
  "computer.remove": "Computer removed",
  "computer.settings": "Computer's settings changed",
  "computer.confirm": "Computer's new address or certificate confirmed",
  "computer.watch": "Screen watched",
  "vault.change": "Vault changed",
  "workflow.save": "Workflow saved",
  "workflow.fix": "Suggested fix accepted",
  "agent.save": "Agent saved",
  "run.start": "Run started",
  "run.stop": "Run stopped",
  "run.steer": "Run steered",
  "run.answer": "Waiting rows played again",
  "run.approve": "Approval answered",
  "recording.start": "Recording started",
  "recording.pause": "Recording paused",
  "recording.resume": "Recording resumed",
  "recording.reset": "Recording started again",
  "recording.stop": "Recording stopped",
  "recording.remove": "Recording deleted",
  "recording.write": "Recording's draft improved by an agent",
  "recording.undo": "Agent's change to a draft undone",
  "recording.fix": "Trial's fix added to a draft",
  "recording.try": "Recording's draft tried",
  "recording.from_chat": "Chat saved as a recording",
  "trigger.create": "Trigger made",
  "trigger.change": "Trigger's computers changed",
  "trigger.rotate": "Trigger's secrets made anew",
  "trigger.revoke": "Trigger revoked",
  "trigger.call": "Trigger called",
  "trigger.run": "Trigger ran",
  "trigger.callback": "Trigger's caller told of a record",
};

// actionWords is an action as people say it, such as "Run started" for
// run.start; an action not named here is shown as it is.
function actionWords(action: string): string {
  return actionNames[action] ?? action;
}

// subjectPath is the screen a subject opens, by its id's prefix, such as
// "/workflows/w_1" for a workflow; "" for an id of no known kind. A
// computer or an agent has no screen of its own, so it opens their list. A
// trigger opens none: it is on its workflow's page, and its id does not
// say which workflow.
function subjectPath(id: string): string {
  const at = encodeURIComponent(id);
  if (id.startsWith("rec_")) return `/recordings/${at}`;
  if (id.startsWith("c_")) return "/computers";
  if (id.startsWith("w_")) return `/workflows/${at}`;
  if (id.startsWith("s_")) return `/runs/${at}`;
  if (id.startsWith("a_")) return "/agents";
  return "";
}

// Subject is what a change was made to: its id, linked to its screen.
function Subject({ id }: { id: string }) {
  if (!id) {
    return <span className="faint">—</span>;
  }
  const path = subjectPath(id);
  return path ? (
    <a href={`#${path}`}>
      <code>{id}</code>
    </a>
  ) : (
    <code>{id}</code>
  );
}

// Audit is the screen: the log's newest entries, filtered by action and by
// words, read again every 15 seconds while it is open. When the Console
// asks for its access token, the page's frame asks the person for it.
export function Audit() {
  const [entries, setEntries] = useState<AuditEntry[] | null>(null);
  const [error, setError] = useState("");
  const [action, setAction] = useState("");
  const [search, setSearch] = useState("");

  useEffect(() => {
    let asked = 0;
    let shown = 0;

    // read reads the log. A slow answer that lands after a newer one is
    // dropped, so it never hides the newer.
    function read() {
      const n = ++asked;
      listAudit().then(
        (e) => {
          if (n > shown) {
            shown = n;
            setEntries(e);
            setError("");
          }
        },
        (err) => setError(err instanceof NeedsToken ? "" : errorText(err)),
      );
    }

    read();
    const timer = setInterval(read, refreshEvery);
    return () => clearInterval(timer);
  }, []);

  const actions = [...new Set((entries ?? []).map((e) => e.action))].sort();
  const words = search.trim().toLowerCase();
  const shown = (entries ?? []).filter(
    (e) =>
      (!action || e.action === action) && (!words || [e.subject, e.detail, e.actor].some((t) => t.toLowerCase().includes(words))),
  );
  const filtered = action !== "" || words !== "";

  return (
    <main>
      <PageHead
        title="Every change, who made it and when"
        lead="Each change made through the Console is kept here, the newest first."
      />
      {error && <p className="notice bad">{error}</p>}
      {entries && entries.length === 0 && (
        <div className="card empty">
          <p>
            No changes yet. A computer added, a workflow saved, a run started: each change made through the Console shows here.
          </p>
        </div>
      )}
      {entries && entries.length > 0 && (
        <>
          <div className="audit-filters">
            <select aria-label="Action" value={action} onChange={(e) => setAction(e.target.value)}>
              <option value="">All actions</option>
              {actions.map((a) => (
                <option key={a} value={a}>
                  {actionWords(a)}
                </option>
              ))}
            </select>
            <input
              type="search"
              aria-label="Search"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder="Search the subject, the detail or who"
            />
            <span className="faint small">
              {filtered ? `${shown.length} of ${entries.length}` : entries.length} {entries.length === 1 ? "change" : "changes"}
            </span>
          </div>
          {shown.length === 0 ? (
            <div className="card empty">
              <p>No change matches.</p>
              <button
                className="quiet"
                onClick={() => {
                  setAction("");
                  setSearch("");
                }}
              >
                Show every change
              </button>
            </div>
          ) : (
            <div className="card flush">
              <div className="table-wrap">
                <table className="audit">
                  <thead>
                    <tr>
                      <th>Time</th>
                      <th>Actor</th>
                      <th>Action</th>
                      <th>Subject</th>
                      <th>Detail</th>
                    </tr>
                  </thead>
                  <tbody>
                    {shown.map((e, i) => (
                      <tr key={`${i} ${e.at}`}>
                        <td className="audit-at">
                          <time dateTime={e.at} title={new Date(e.at).toLocaleString()}>
                            {when(e.at)}
                          </time>
                        </td>
                        <td className="audit-actor quiet">{e.actor}</td>
                        <td className="audit-action">
                          <span className="tag">{actionWords(e.action)}</span>
                        </td>
                        <td className="audit-subject">
                          <Subject id={e.subject} />
                        </td>
                        <td className="audit-detail">{e.detail || <span className="faint">—</span>}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </div>
          )}
        </>
      )}
    </main>
  );
}
