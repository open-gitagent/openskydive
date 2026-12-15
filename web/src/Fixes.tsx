// The fixes runs suggest to a workflow: what the agent did when it stepped
// in for a step, for a person to make the workflow's or leave.

import { useEffect, useState } from "react";
import { acceptFix, ConsoleError, listFixes, NeedsToken, type Fix, type WorkflowVersion } from "./api";
import { errorText, keep, kept } from "./ui";

// dismissedKey is where this browser keeps the fixes a person left, so they
// do not come back on each visit; a fix is known by its step and change.
const dismissedKey = "osd-fixes-dismissed";

// fixKey names fix f of workflow, as dismissed fixes are kept.
function fixKey(workflow: string, f: Fix): string {
  return [workflow, f.step, ...f.added, ...(f.literal ?? []), ...(f.renamed ? [f.renamed] : [])].join("|");
}

// dismissed reads the fixes this browser left: none when it keeps none, or
// when what it keeps is not a list of names, as after a hand edit.
function dismissed(): string[] {
  try {
    const list: unknown = JSON.parse(kept(dismissedKey) || "[]");
    return Array.isArray(list) ? list.filter((k): k is string => typeof k === "string") : [];
  } catch {
    return [];
  }
}

// SuggestedFixes shows the fixes workflow's runs suggest to its newest
// version (or those session suggests): the steps the agent did before a
// step, to be added there. Accept saves the workflow's next version with
// them, through onSaved; Dismiss leaves the workflow as it is.
export function SuggestedFixes({
  workflow,
  newest,
  session,
  onSaved,
}: {
  workflow: string;
  newest: number;
  session?: string;
  onSaved: (v: WorkflowVersion) => void;
}) {
  const [fixes, setFixes] = useState<Fix[]>([]);
  const [left, setLeft] = useState<string[]>(dismissed);
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");

  useEffect(() => {
    listFixes(workflow, session).then(setFixes, (err) => setError(err instanceof NeedsToken ? "" : errorText(err)));
  }, [workflow, session, newest]);

  // accept saves fix f as the next version.
  async function accept(f: Fix) {
    setBusy(fixKey(workflow, f));
    setError("");
    try {
      onSaved(await acceptFix(workflow, f.session, f.event, newest));
    } catch (err) {
      setError(
        err instanceof ConsoleError && err.status === 409
          ? "Someone saved a newer version meanwhile: open the newest and accept the fix there."
          : errorText(err),
      );
    } finally {
      setBusy("");
    }
  }

  // dismiss leaves fix f, in this browser.
  function dismiss(f: Fix) {
    const next = [...left, fixKey(workflow, f)];
    setLeft(next);
    keep(dismissedKey, JSON.stringify(next.slice(-200)));
  }

  const shown = fixes.filter((f) => !left.includes(fixKey(workflow, f)));
  if (shown.length === 0 && !error) {
    return null;
  }
  return (
    <section className="card">
      <div className="card-head">
        <h2>Suggested fixes</h2>
      </div>
      <p className="quiet small">
        Where a step could not play as recorded and the agent stepped in, the steps it did first can become the workflow's; where
        a step's element was found another way, as by its label, the step can name it so. Accept saves the next version; the
        steps you recorded are never removed, and older versions stay.
      </p>
      {shown.map((f) => (
        <div key={fixKey(workflow, f)} className="grid" style={{ gap: 8 }}>
          {f.renamed ? (
            <p>
              At step <code>{f.step}</code>, {f.runs === 1 ? "a run" : `${f.runs} runs`} found the element another way than the step
              names it. {f.renamed.charAt(0).toUpperCase() + f.renamed.slice(1)}.
            </p>
          ) : (
            <p>
              At step <code>{f.step}</code>, the agent stepped in {f.runs === 1 ? "once" : `in ${f.runs} runs`}.
            </p>
          )}
          {f.added.length > 0 && (
            <div>
              <span className="quiet small">Adds before the step:</span>
              <ol className="plain">
                {f.added.map((a, i) => (
                  <li key={i}>{a}</li>
                ))}
              </ol>
            </div>
          )}
          {(f.literal ?? []).length > 0 && (
            <p className="notice small">
              Puts {f.literal!.map((v) => `"${v}"`).join(", ")} for every row, as the agent did for one: check it holds for all.
            </p>
          )}
          <div className="actions">
            <button className="small" disabled={busy !== ""} onClick={() => accept(f)}>
              {busy === fixKey(workflow, f) ? "Saving…" : "Accept"}
            </button>
            <button className="small link" onClick={() => dismiss(f)}>
              Dismiss
            </button>
          </div>
        </div>
      ))}
      {error && <p className="notice bad">{error}</p>}
    </section>
  );
}
