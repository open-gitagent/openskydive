// A computer's screen, live: video straight from its Comm Head while it
// is on view, or each change of it as a picture where video cannot be
// had, a line under it saying what is happening, and full screen on
// request.

import { useEffect, useRef, useState } from "react";
import { watchScreen, watchVideo } from "./api";
import type { Caption } from "./Steps";
import { errorText } from "./ui";

// Screen shows computer's screen while it is on the page and live, as a
// run plays there; a run that has ended keeps its last picture, and a
// person may look at the screen as it is now.
//
// It asks first for video, over a connection straight to the computer.
// Where that gives none, as on a computer with no encoder or a network
// that lets no such connection through, the pictures come over one answer
// that stays open, a new one whenever the screen changes. When either
// ends or is refused, whose words it shows, as screenshots turned off on
// the computer, it asks again five seconds later. It watches nothing
// while the browser's tab is hidden. caption, when given, says
// under the picture what is happening.
export function Screen({ computer, live = true, caption }: { computer: string; live?: boolean; caption?: Caption }) {
  const [url, setUrl] = useState("");
  const [problem, setProblem] = useState("");
  // video is the screen as video, when the computer gives it.
  const [video, setVideo] = useState<MediaStream | null>(null);
  const player = useRef<HTMLVideoElement>(null);
  useEffect(() => {
    if (player.current) {
      player.current.srcObject = video;
    }
  }, [video]);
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
    // noVideo is set once video was asked for and did not come, so the
    // pictures are asked for from then on.
    let noVideo = false;
    // watch follows the video or the stream to its end, then asks again.
    async function watch() {
      if (!noVideo) {
        try {
          await watchVideo(computer, stop.signal, (v) => {
            setVideo(v);
            setProblem("");
          });
        } catch {
          noVideo = true;
        }
        if (stop.signal.aborted) {
          return;
        }
        setVideo(null);
        if (noVideo) {
          watch();
          return;
        }
        timer = window.setTimeout(watch, 5000);
        return;
      }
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
      {video ? (
        <video ref={player} autoPlay muted playsInline aria-label="The computer's screen, as it is now" />
      ) : url ? (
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
          {watching
            ? `${video ? "Live video, straight from the computer." : "Live, as the screen changes."} Nothing is kept; watching is in the audit log.` : url ? "The last picture of the run." : ""}
        </span>
        <span className="actions">
          {!live && (
            <button className="small quiet" onClick={() => setLooking(!looking)}>
              {looking ? "Stop watching" : "Watch the screen now"}
            </button>
          )}
          <button className="small quiet" onClick={() => box.current?.requestFullscreen()} disabled={!url && !video}>
            Full screen
          </button>
        </span>
      </div>
    </div>
  );
}
