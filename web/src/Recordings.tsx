// The recordings' screen: every recording the Console keeps, newest first,
// each opening its live panel or its review, and the way to delete one.

import { useEffect, useState } from "react";
import { deleteRecording, listComputers, listRecordings, listWorkflows, NeedsToken, type RecordingListed } from "./api";
import { go } from "./route";
import { computerName, errorText, PageHead, Status, useAction, when } from "./ui";

// recordingsListed is how many recordings the screen lists, the newest.
const recordingsListed = 200;

// Recordings is the screen: each recording with its computer, when it
// started, its steps, whether it records now, its trials and whether the
// newest played the draft with every row done, the workflow it was saved
// as, and, for one made from a chat, a mark that leads to the chat. It reads them again every 5 seconds, so one recording now
// shows its steps as they come.
export function Recordings() {
  const [recordings, setRecordings] = useState<RecordingListed[] | null>(null);
  const [computers, setComputers] = useState(new Map<string, string>());
  const [workflows, setWorkflows] = useState(new Map<string, string>());
  const [error, setError] = useState("");
  const [reads, setReads] = useState(0);
  const removing = useAction();

  useEffect(() => {
    let open = true;
    let timer = 0;

    // read reads the recordings and the names they name, then waits to
    // read them again.
    async function read() {
      try {
        const [rs, cs, ws] = await Promise.all([listRecordings(recordingsListed), listComputers(), listWorkflows()]);
        if (!open) {
          return;
        }
        setRecordings(rs);
        setComputers(new Map(cs.map((c) => [c.id, c.name])));
        setWorkflows(new Map(ws.map((w) => [w.id, w.name])));
        setError("");
      } catch (err) {
        if (!open || err instanceof NeedsToken) {
          return;
        }
        setError(errorText(err));
      }
      if (open) {
        timer = window.setTimeout(read, 5000);
      }
    }

    read();
    return () => {
      open = false;
      clearTimeout(timer);
    };
  }, [reads]);

  // remove deletes recording r once the person says so, then reads the
  // list again.
  function remove(r: RecordingListed) {
    if (!confirm(`Delete the recording ${r.name}? Its steps and draft go; its trials stay among the runs${r.workflow ? ", and so does the workflow saved from it" : ""}.`)) {
      return;
    }
    removing.act(r.id, async () => {
      await deleteRecording(r.id);
      setReads((n) => n + 1);
    });
  }

  return (
    <main>
      <PageHead title="Recordings" lead="Each task recorded on a computer, newest first. Open one to follow it while it records, or to review, try and save its draft.">
        <button className="primary" onClick={() => go("/record/-")}>
          Record a workflow
        </button>
      </PageHead>
      {error && <p className="notice bad">{error}</p>}
      {removing.error && <p className="notice bad">{removing.error}</p>}
      {recordings && recordings.length === 0 && (
        <div className="card empty">
          <p>No recordings yet. Record a task once on a computer, and its recording is kept here until you delete it.</p>
          <button onClick={() => go("/record/-")}>Record a workflow</button>
        </div>
      )}
      {recordings?.length === recordingsListed && (
        <p className="quiet small">The newest {recordingsListed} recordings are listed here.</p>
      )}
      {recordings && recordings.length > 0 && (
        <div className="card flush">
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>Name</th>
                  <th>State</th>
                  <th>Computer</th>
                  <th>Started</th>
                  <th>Steps</th>
                  <th>Trials</th>
                  <th>Saved as</th>
                  <th aria-label="Delete" />
                </tr>
              </thead>
              <tbody>
                {recordings.map((r) => {
                  const path = `/recordings/${encodeURIComponent(r.id)}`;
                  return (
                    <tr key={r.id}>
                      <td>
                        <a href={`#${path}`}>{r.name}</a>
                        {r.from_chat && (
                          <>
                            {" "}
                            <a className="tag" href={`#/runs/${encodeURIComponent(r.from_chat)}`} title="Made from what the agent did in this chat">
                              from a chat
                            </a>
                          </>
                        )}
                      </td>
                      <td>{r.stopped ? <Status state="idle">Stopped</Status> : <Status state="running">Recording now</Status>}</td>
                      <td>{computerName(computers, r.computer)}</td>
                      <td className="quiet">{when(r.started_at)}</td>
                      <td>{r.steps}</td>
                      <td>
                        {r.trials === 0 ? (
                          <span className="faint">Not tried</span>
                        ) : r.tried ? (
                          <Status state="done">{r.trials === 1 ? "1 · every row done" : `${r.trials} · every row done`}</Status>
                        ) : (
                          <span>{r.trials === 1 ? "1 · not every row done" : `${r.trials} · not every row done`}</span>
                        )}
                      </td>
                      <td>
                        {r.workflow ? (
                          <a href={`#/workflows/${encodeURIComponent(r.workflow)}`}>{workflows.get(r.workflow) ?? r.workflow}</a>
                        ) : (
                          <span className="faint">Not saved</span>
                        )}
                      </td>
                      <td>
                        <button
                          className="link danger"
                          onClick={() => remove(r)}
                          disabled={!r.stopped || removing.busy !== ""}
                          title={r.stopped ? "Delete this recording" : "Stop it first: a recording is deleted once it has stopped"}
                        >
                          {removing.busy === r.id ? "Deleting…" : "Delete"}
                        </button>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </div>
      )}
    </main>
  );
}
