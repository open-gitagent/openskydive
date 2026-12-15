// A computer's screen, live: a picture from its Comm Head about every
// second while it is on view, a line under it saying what is happening,
// and full screen on request.

import { useEffect, useRef, useState } from "react";
import { screenOf } from "./api";
import type { Caption } from "./Steps";
import { errorText } from "./ui";

// Screen shows computer's screen while it is on the page and live, as a
// run plays there; a run that has ended keeps its last picture, and a
// person may look at the screen as it is now. It asks for the next picture
// a second after the last one came, so a slow computer is never asked
// twice at once, and five seconds after a refusal, whose words it shows,
// as screenshots turned off on the computer. It asks nothing while the
// browser's tab is hidden. caption, when given, says under the picture
// what is happening.
export function Screen({ computer, live = true, caption }: { computer: string; live?: boolean; caption?: Caption }) {
  const [url, setUrl] = useState("");
  const [problem, setProblem] = useState("");
  // looking is a person's ask to watch a computer no run plays on now.
  const [looking, setLooking] = useState(false);
  const watching = live || looking;
  const box = useRef<HTMLDivElement>(null);

  // The picture shown is let go of when the screen leaves the page.
  const shown = useRef("");
  useEffect(
    () => () => {
      if (shown.current) {
        URL.revokeObjectURL(shown.current);
      }
    },
    [],
  );

  useEffect(() => {
    if (!watching) {
      return;
    }
    const stop = new AbortController();
    let timer = 0;
    // next asks for one picture, shows it, and sets the next ask.
    async function next() {
      let wait = 1000;
      if (!document.hidden) {
        try {
          const u = URL.createObjectURL(await screenOf(computer, stop.signal));
          if (stop.signal.aborted) {
            URL.revokeObjectURL(u); // came after the screen stopped watching
            return;
          }
          setUrl(u);
          if (shown.current) {
            URL.revokeObjectURL(shown.current);
          }
          shown.current = u;
          setProblem("");
        } catch (err) {
          if (stop.signal.aborted) {
            return;
          }
          setProblem(errorText(err));
          wait = 5000;
        }
      }
      if (!stop.signal.aborted) {
        timer = window.setTimeout(next, wait);
      }
    }
    next();
    return () => {
      stop.abort();
      clearTimeout(timer);
    };
  }, [computer, watching]);

  return (
    <div className="screen" ref={box}>
      {problem && <p className="notice bad">{problem}</p>}
      {url ? (
        <img src={url} alt={watching ? "The computer's screen, as it is now" : "The computer's screen when the run ended"} />
      ) : (
        !problem && <p className="quiet">{watching ? "Asking the computer for its screen…" : "The run has ended."}</p>
      )}
      {caption && (
        <p className={`screen-caption ${caption.tone}`} aria-live="polite">
          {caption.text}
        </p>
      )}
      <div className="screen-foot">
        <span className="faint small">
          {watching ? "Live, a picture a second. Nothing is kept; watching is in the audit log." : url ? "The last picture of the run." : ""}
        </span>
        <span className="actions">
          {!live && (
            <button className="small quiet" onClick={() => setLooking(!looking)}>
              {looking ? "Stop watching" : "Watch the screen now"}
            </button>
          )}
          <button className="small quiet" onClick={() => box.current?.requestFullscreen()} disabled={!url}>
            Full screen
          </button>
        </span>
      </div>
    </div>
  );
}
