// The row a person types while recording, shown beside the steps from the
// start to the review, each value to read or copy, a sealed one hidden.

import { useState } from "react";
import type { Recording } from "./api";

// Typed is what a recording's person types: the rows file's columns, by the
// names the Console gives them, the sample row by column, and the sealed
// columns, whose cells the page never keeps.
export interface Typed {
  columns: string[];
  sample: Record<string, string>;
  sealed: string[];
}

// typedOf keeps, for each recording started in this tab, what its person
// types, for a Console whose answer does not carry it.
export const typedOf = new Map<string, Typed>();

// sealedOf keeps, for each recording started in this tab, the sealed cells
// of the row its person typed, by column, in this tab's memory only: never
// in the browser's storage, never sent but with a trial of that
// recording, and gone when the tab closes. A trial's first row starts with
// them; a recording started in another tab has none here.
export const sealedOf = new Map<string, Record<string, string>>();

// typedFor is what recording rec's person types: as the Console answers it,
// or else as this tab started it, or else nothing.
export function typedFor(rec: Recording): Typed {
  if (rec.columns) {
    return { columns: rec.columns, sample: rec.sample ?? {}, sealed: rec.sealed ?? [] };
  }
  return typedOf.get(rec.id) ?? { columns: [], sample: {}, sealed: [] };
}

// SamplePanel is "Type these values": each column of the row the person
// types while recording, its value large, with Copy beside it, for a
// Console and a computer that share a clipboard. A sealed column's value is
// never shown: the person types the secret themselves. It folds away, and
// shows nothing for a recording with no rows file.
export function SamplePanel({ typed }: { typed: Typed }) {
  if (typed.columns.length === 0) {
    return null;
  }
  return (
    <details className="card sample-panel" open>
      <summary>
        <h2>Type these values</h2>
      </summary>
      <p className="quiet small">Type each where the task asks for it: the step that puts it there is then bound to its column.</p>
      <dl className="sample-values">
        {typed.columns.map((c) => (
          <SampleValue key={c} column={c} value={typed.sample[c] ?? ""} sealed={typed.sealed.includes(c)} />
        ))}
      </dl>
    </details>
  );
}

// SampleValue is one column of the sample row: its name, then its value
// with Copy, or for a sealed column a note to type the secret.
function SampleValue({ column, value, sealed }: { column: string; value: string; sealed: boolean }) {
  const [copied, setCopied] = useState(false);
  // The browser gives the page the clipboard only over https or on this
  // computer; elsewhere the value is typed by hand.
  const canCopy = !!navigator.clipboard && window.isSecureContext;

  // copy puts the value on the clipboard, and says so for two seconds.
  async function copy() {
    try {
      await navigator.clipboard.writeText(value);
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    } catch {
      setCopied(false);
    }
  }

  return (
    <>
      <dt>
        <span className="tag">{column}</span>
      </dt>
      <dd>
        {sealed ? (
          <>
            <span className="sample-value">••••</span>
            <span className="faint small">Sealed: type the secret yourself. The Console never holds it.</span>
          </>
        ) : value === "" ? (
          <span className="faint">empty: leave the field empty</span>
        ) : (
          <>
            <code className="sample-value">{value}</code>
            {canCopy && (
              <button type="button" className="small quiet" onClick={copy} aria-label={`Copy ${column}`}>
                {copied ? "Copied" : "Copy"}
              </button>
            )}
          </>
        )}
      </dd>
    </>
  );
}
