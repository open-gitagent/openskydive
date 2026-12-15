// The overview, the first screen: how the work is going at a glance. A
// greeting and three insight cards; today's runs and rows; the last 7
// days' success rate, runs with an agent and time per row; those days'
// rows as a chart; what is running now; the latest runs; and each
// computer's readiness. It reads again every 10 seconds while open.

import { useLayoutEffect, useRef, useState } from "react";
import type { Computer, Session } from "./api";
import { Mark } from "./Logo";
import { go } from "./route";
import { RowBar, useRuns } from "./Sessions";
import { agentWords, computerName, duration, outcomeState, outcomeWords, PageHead, runName, Stat, Status, systemNames, took, vaultNames, when } from "./ui";
import "./Overview.css";

// overviewRuns is how many of the newest runs the overview reads: as many
// as the Console gives, so the last 7 days' figures count them all unless
// that week ran more.
const overviewRuns = 1000;

// Overview is the screen.
export function Overview() {
  const { runs, computers, workflows, error } = useRuns(10000, overviewRuns);
  const now = new Date();
  const computerNames = new Map(computers.map((c) => [c.id, c.name]));
  const days = lastWeek(runs ?? [], now);

  return (
    <main>
      <div className="overview-hello">
        <Mark height={18} />
        <p className="overview-greeting">{greeting(now)}</p>
        <p className="quiet">How the work is going, today and the last 7 days, across every computer.</p>
      </div>
      <PageHead title="At a glance">
        <button className="quiet" onClick={() => go("/record/-")}>
          Record
        </button>
        <button className="quiet" onClick={() => go("/chat/-")}>
          Ask the agent
        </button>
        <button className="primary" onClick={() => go("/run/-")}>
          Run a workflow
        </button>
      </PageHead>
      {error && <p className="notice bad">{error}</p>}
      {runs && (
        <>
          {runs.length === overviewRuns && new Date(runs[runs.length - 1].started_at) >= days[0].start && (
            <p className="quiet small">
              More than {overviewRuns} runs started in the last 7 days: the figures count the newest {overviewRuns}.
            </p>
          )}
          <Insights runs={runs} computers={computers} since={days[0].start} today={days[6].start} />
          <div className="grid two">
            <section className="card" aria-label="Figures">
              <Figures runs={runs} computers={computers} since={days[0].start} today={days[6].start} />
            </section>
            <section className="card">
              <div className="card-head">
                <h2>Rows by day</h2>
                <span className="overview-legend label">
                  <span>
                    <span className="overview-key overview-done-key" aria-hidden="true" />
                    Done
                  </span>
                  <span>
                    <span className="overview-key overview-failed-key" aria-hidden="true" />
                    Failed
                  </span>
                </span>
              </div>
              <RowsChart days={days} />
            </section>
          </div>
          <div className="split">
            <div className="grid">
              <Running runs={runs} workflows={workflows} computers={computerNames} />
              <Recent runs={runs.slice(0, 6)} workflows={workflows} computers={computerNames} />
            </div>
            <aside className="overview-computers" aria-label="Computers">
              <div className="card-head">
                <h2>Computers</h2>
                <a className="quiet small" href="#/computers">
                  All computers
                </a>
              </div>
              {computers.length === 0 && (
                <div className="card empty">
                  <p>No computers yet.</p>
                  <a className="btn quiet small" href="#/computers">
                    Add a computer
                  </a>
                </div>
              )}
              {computers.map((c) => (
                <ComputerCard key={c.id} computer={c} />
              ))}
            </aside>
          </div>
        </>
      )}
    </main>
  );
}

// Day is one of the last 7 days: when it starts, its name on the chart,
// its date in words, and how many rows its runs had done and failed.
interface Day {
  start: Date;
  name: string;
  date: string;
  done: number;
  failed: number;
}

// lastWeek is today and the 6 days before it, oldest first, each with the
// rows done and failed of the runs started on it. A row counts on the day
// its run started, as the list gives no time for each row.
function lastWeek(runs: Session[], now: Date): Day[] {
  const days: Day[] = [];
  for (let back = 6; back >= 0; back--) {
    const start = new Date(now.getFullYear(), now.getMonth(), now.getDate() - back);
    days.push({
      start,
      name: back === 0 ? "Today" : start.toLocaleDateString([], { weekday: "short" }),
      date: start.toLocaleDateString([], { weekday: "long", month: "short", day: "numeric" }),
      done: 0,
      failed: 0,
    });
  }
  const byDate = new Map(days.map((d) => [d.start.toDateString(), d]));
  for (const r of runs) {
    const day = byDate.get(new Date(r.started_at).toDateString());
    if (day) {
      day.done += r.rows_done;
      day.failed += r.rows_failed;
    }
  }
  return days;
}

// sum adds up what count gives for each run.
function sum(runs: Session[], count: (r: Session) => number): number {
  return runs.reduce((n, r) => n + count(r), 0);
}

// greeting is the hello for the hour of now: morning, afternoon or
// evening.
function greeting(now: Date): string {
  const h = now.getHours();
  return h < 12 ? "Good morning." : h < 18 ? "Good afternoon." : "Good evening.";
}

// Insights are the three things to look at first, each a card that opens
// where to act: the runs that failed in the last 7 days, the computers not
// ready, and the rows done today.
function Insights({ runs, computers, since, today }: { runs: Session[]; computers: Computer[]; since: Date; today: Date }) {
  const failed = runs.filter((r) => outcomeState(r.outcome) === "failed" && new Date(r.started_at) >= since).length;
  const notReady = computers.filter((c) => !c.last_health_check || c.last_health_check.problem !== "").length;
  const doneToday = runs.filter((r) => new Date(r.started_at) >= today).reduce((n, r) => n + r.rows_done, 0);
  return (
    <div className="overview-insights">
      <Insight tint="warm" to="/runs" words={failed === 1 ? "1 run failed" : `${failed} runs failed`} more="in the last 7 days. Open one to see why." />
      <Insight
        tint="cool"
        to="/computers"
        words={computers.length === 0 ? "No computer yet" : notReady === 0 ? "Every computer is ready" : notReady === 1 ? "1 computer is not ready" : `${notReady} computers are not ready`}
        more={computers.length === 0 ? "Add one to play workflows on it." : notReady === 0 ? "Their last health checks found nothing wrong." : "Check its health, or its vault."}
      />
      <Insight tint="sand" to="/runs" words={doneToday === 1 ? "1 row done today" : `${doneToday} rows done today`} more="Across every computer, with or without an agent." />
    </div>
  );
}

// Insight is one insight card: its words, a line more, and where it opens,
// over a soft tint.
function Insight({ tint, to, words, more }: { tint: "warm" | "cool" | "sand"; to: string; words: string; more: string }) {
  return (
    <a className={`overview-insight ${tint}`} href={`#${to}`}>
      <span className="overview-insight-words">{words}</span>
      <span className="quiet small">{more}</span>
      <span className="overview-insight-go" aria-hidden="true">
        →
      </span>
    </a>
  );
}

// Figures are the overview's numbers: today's runs and rows; then, over the
// runs started from since on, the share of ended rows that were done, the
// runs an agent could step in on, and the time a row took on average.
//
// The time per row counts only finished runs that ended a row, so a run
// that failed before its first row does not stretch it.
function Figures({ runs, computers, since, today }: { runs: Session[]; computers: Computer[]; since: Date; today: Date }) {
  const ofToday = runs.filter((r) => new Date(r.started_at) >= today);
  const ofWeek = runs.filter((r) => new Date(r.started_at) >= since);
  const ended = (r: Session) => r.rows_done + r.rows_failed;
  const rowsEnded = sum(ofWeek, ended);
  const timed = ofWeek.filter((r) => r.ended_at && ended(r) > 0);
  const seconds = sum(timed, (r) => (new Date(r.ended_at ?? r.started_at).getTime() - new Date(r.started_at).getTime()) / 1000);
  const ready = computers.filter((c) => c.last_health_check && c.last_health_check.problem === "");

  return (
    <div className="stats">
      <Stat label="Runs today">{ofToday.length}</Stat>
      <Stat label="Rows done today" of={sum(ofToday, (r) => r.rows_total)}>{sum(ofToday, (r) => r.rows_done)}</Stat>
      <Stat label="Success rate, 7 days">{rowsEnded ? `${Math.round((sum(ofWeek, (r) => r.rows_done) / rowsEnded) * 100)}%` : "—"}</Stat>
      <Stat label="Runs with an agent, 7 days" of={ofWeek.length}>{ofWeek.filter((r) => r.agent).length}</Stat>
      <Stat label="Time per row, 7 days">{timed.length ? duration(seconds / sum(timed, ended)) : "—"}</Stat>
      <Stat label="Computers ready" of={computers.length}>{ready.length}</Stat>
    </div>
  );
}

// tickStep is the step between the chart's lines: 1, 2 or 5 times a power
// of ten, so that two steps reach most. Rows are whole, so is the step.
function tickStep(most: number): number {
  const want = Math.max(1, most / 2);
  const power = 10 ** Math.floor(Math.log10(want));
  return [1, 2, 5, 10].map((m) => m * power).find((s) => s >= want) ?? 10 * power;
}

// column is the path of a bar from top down to bottom, x to x + w. Its top
// corners are rounded when round is set; its bottom stays square, as a bar
// stands on the baseline.
function column(x: number, w: number, top: number, bottom: number, round: boolean): string {
  const r = round ? Math.min(4, w / 2, bottom - top) : 0;
  const left = r ? `A${r},${r} 0 0 1 ${x + r},${top}` : "";
  const right = r ? `A${r},${r} 0 0 1 ${x + w},${top + r}` : "";
  return `M${x},${bottom}V${top + r}${left}H${x + w - r}${right}V${bottom}Z`;
}

// The chart's sizes, in pixels: the room for the numbers on the left, the
// top and bottom of the bars, and the whole height with the days' names.
const axis = 28;
const plotTop = 8;
const plotBottom = 148;
const chartHeight = 172;

// RowsChart draws the rows done and failed on each day as a column: done
// in green, failed in red stacked on it, a 2px gap between. Hovering a
// day names its counts.
//
// It is drawn to its box's width, so its words keep their size on a phone.
// The width is read once before the first paint, as the observer answers
// only after a frame, and again whenever the box changes size. A screen
// reader gets a summary and the counts as a table.
function RowsChart({ days }: { days: Day[] }) {
  const box = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(0);

  useLayoutEffect(() => {
    const el = box.current!;
    setWidth(el.clientWidth);
    const sized = new ResizeObserver(([entry]) => setWidth(entry.contentRect.width));
    sized.observe(el);
    return () => sized.disconnect();
  }, []);

  const done = days.reduce((n, d) => n + d.done, 0);
  const failed = days.reduce((n, d) => n + d.failed, 0);
  const most = Math.max(...days.map((d) => d.done + d.failed));
  const step = tickStep(most);
  const y = (n: number) => plotBottom - ((plotBottom - plotTop) * n) / (step * 2);
  const band = Math.max(0, width - axis) / days.length;
  const bar = Math.min(24, band / 2);
  const summary = `Rows done and failed on each of the last 7 days: ${done} done and ${failed} failed in all, ${most} at most in a day.`;

  return (
    <div>
      <div ref={box} className="overview-chart">
        {width > 0 && (
          <svg width={width} height={chartHeight} role="img" aria-label={summary}>
            {[0, step, step * 2].map((t) => (
              <g key={t}>
                <line className={t ? "overview-grid" : "overview-base"} x1={axis} x2={width} y1={y(t)} y2={y(t)} />
                <text x={axis - 8} y={y(t) + 4} textAnchor="end">
                  {t}
                </text>
              </g>
            ))}
            {days.map((d, i) => {
              const x = axis + band * i + (band - bar) / 2;
              const doneTop = y(d.done);
              const failedBottom = d.done ? doneTop - 2 : plotBottom;
              const failedTop = failedBottom - (plotBottom - y(d.failed));
              return (
                <g key={d.date} className="overview-day">
                  <title>{`${d.date}: ${d.done} done, ${d.failed} failed`}</title>
                  <rect className="overview-band" x={axis + band * i} y={0} width={band} height={plotBottom} />
                  {d.done > 0 && <path className="overview-done" d={column(x, bar, doneTop, plotBottom, d.failed === 0)} />}
                  {d.failed > 0 && <path className="overview-failed" d={column(x, bar, failedTop, failedBottom, true)} />}
                  <text x={axis + band * (i + 0.5)} y={chartHeight - 4} textAnchor="middle">
                    {d.name}
                  </text>
                </g>
              );
            })}
          </svg>
        )}
      </div>
      <table className="overview-unseen">
        <caption>Rows done and failed on each of the last 7 days</caption>
        <thead>
          <tr>
            <th scope="col">Day</th>
            <th scope="col">Done</th>
            <th scope="col">Failed</th>
          </tr>
        </thead>
        <tbody>
          {days.map((d) => (
            <tr key={d.date}>
              <th scope="row">{d.date}</th>
              <td>{d.done}</td>
              <td>{d.failed}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

// Running is each run still playing, with its workflow, its computer and
// its rows so far, each opening the run; or a line saying none is.
function Running({ runs, workflows, computers }: { runs: Session[]; workflows: Map<string, string>; computers: Map<string, string> }) {
  const running = runs.filter((r) => !r.ended_at);
  return (
    <section className="card">
      <div className="card-head">
        <h2>Running now</h2>
        {running.length > 0 && <span className="label">{running.length} running</span>}
      </div>
      {running.length === 0 ? (
        <p className="quiet">Nothing is running now.</p>
      ) : (
        <ul className="overview-running">
          {running.map((r) => (
            <li key={r.id}>
              <a href={`#/runs/${encodeURIComponent(r.id)}`}>
                <Status state="running">Running</Status>
                <span className="overview-what">
                  <span>{runName(r, workflows)}</span>
                  <span className="faint small">
                    on {computerName(computers, r.computer)} · for {took(r.started_at)}
                  </span>
                </span>
                <RowBar run={r} />
              </a>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

// Recent is the latest runs in a compact table, each row opening its run.
function Recent({ runs, workflows, computers }: { runs: Session[]; workflows: Map<string, string>; computers: Map<string, string> }) {
  return (
    <section className="card flush">
      <div className="card-head overview-head">
        <h2>Recent runs</h2>
        <a className="quiet small" href="#/runs">
          All runs
        </a>
      </div>
      {runs.length === 0 ? (
        <div className="empty">
          <p>No runs yet. Run a workflow on a computer and it shows here as it plays.</p>
        </div>
      ) : (
        <div className="table-wrap">
          <table className="overview-table">
            <thead>
              <tr>
                <th>Status</th>
                <th>Workflow</th>
                <th>Computer</th>
                <th>Started</th>
                <th>Took</th>
                <th>Rows</th>
              </tr>
            </thead>
            <tbody>
              {runs.map((r) => (
                <tr key={r.id} className="link" onClick={() => go(`/runs/${encodeURIComponent(r.id)}`)}>
                  <td>
                    <Status state={outcomeState(r.outcome)}>{outcomeWords(r.outcome)}</Status>
                  </td>
                  <td>
                    <a href={`#/runs/${encodeURIComponent(r.id)}`}>{runName(r, workflows)}</a>
                    {r.workflow && <span className="faint small"> v{r.workflow_version}</span>}
                  </td>
                  <td>{computerName(computers, r.computer)}</td>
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
      )}
    </section>
  );
}

// ComputerCard is one computer at a glance: its system, whether it is
// ready, whether an agent can step in on it, and its vault, as set from
// the Console or else as its last health check found it. It opens the
// computers' screen.
function ComputerCard({ computer }: { computer: Computer }) {
  const last = computer.last_health_check;
  const health = last?.health;
  const vault = computer.vault?.kind || health?.vault?.kind || "";
  return (
    <a className="card overview-computer" href="#/computers">
      <div className="card-head">
        <h3>{computer.name}</h3>
        {!last ? <Status state="idle">Not checked</Status> : last.problem ? <Status state="failed">Not ready</Status> : <Status state="done">Ready</Status>}
      </div>
      <dl className="facts">
        <dt>System</dt>
        <dd>{health ? systemNames[health.system] ?? health.system : "—"}</dd>
        <dt>Agent</dt>
        <dd>{agentWords(health)}</dd>
        <dt>Vault</dt>
        <dd>{vault ? vaultNames[vault] ?? vault : "None"}</dd>
      </dl>
    </a>
  );
}
