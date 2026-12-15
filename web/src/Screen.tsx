// A computer's screen, live: each change of it from its Comm Head while
// it is on view, a line under it saying what is happening, and full
// screen on request.

import { useEffect, useRef, useState } from "react";
import { watchScreen } from "./api";
import type { Caption } from "./Steps";
import { errorText } from "./ui";

// Screen shows computer's screen while it is on the page and live, as a
// run plays there; a run that has ended keeps its last picture, and a
// person may look at the screen as it is now. The pictures come over one
// answer that stays open, a new one whenever the screen changes; when
// that ends or is refused, whose words it shows, as screenshots turned
// off on the computer, it asks again five seconds later. It watches
// nothing while the browser's tab is hidden. caption, when given, says
// under the picture what is happening.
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

  // hidden is whether the browser's tab is out of view.
  const [hidden, setHidden] = useState(document.hidden);
  useEffect(() => {
    const seen = () => setHidden(document.hidden);
    document.addEventListener("visibilitychange", seen);
    return () => document.removeEventListener("visibilitychange", seen);
  }, []);

  useEffect(() => {
    if (!watching || hidden) {
      return;
    }
    const stop = new AbortController();
    let timer = 0;
    // show puts one picture on view and lets go of the one before.
    function show(picture: Blob) {
      const u = URL.createObjectURL(picture);
      setUrl(u);
      if (shown.current) {
        URL.revokeObjectURL(shown.current);
      }
      shown.current = u;
      setProblem("");
    }
    // watch follows the stream to its end, then asks for it again.
    async function watch() {
      try {
        await watchScreen(computer, stop.signal, show);
      } catch (err) {
        if (stop.signal.aborted) {
          return;
        }
        setProblem(errorText(err));
      }
      if (!stop.signal.aborted) {
        timer = window.setTimeout(watch, 5000);
      }
    }
    watch();
    return () => {
      stop.abort();
      clearTimeout(timer);
    };
  }, [computer, watching, hidden]);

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
          {watching ? "Live, as the screen changes. Nothing is kept; watching is in the audit log." : url ? "The last picture of the run." : ""}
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
