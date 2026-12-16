// The microphone beside a chat's message box: a person says a message
// in place of typing it. A live agent's model hears the recording
// itself; for any other the words are read from it first.

import { useEffect, useRef, useState } from "react";
import { hearSpeech } from "./api";
import { talkKeyPressed } from "./follow";
import { Icon } from "./Icon";
import { errorText } from "./ui";

// canRecord is whether this browser can record the microphone here. A
// browser gives none to a page loaded over http from another computer.
const canRecord = typeof MediaRecorder !== "undefined" && !!navigator.mediaDevices?.getUserMedia;

// clipRate is how many samples a second a clip holds, and clipSeconds the
// longest clip a session takes.
const clipRate = 24000;
const clipSeconds = 30;

// How the microphone tells speech from the room, looking at its loudness
// (0 to 1) ten times a second.
//
// The room's own noise is followed all the time: at once when it falls,
// slowly when it rises, so a fan that starts stops counting as speech in
// some seconds, and a voice, which comes and goes, does not. Speech
// begins above startOver times the room, and goes on while above
// keepOver times it, as a voice dips between its words; leastStart and
// leastKeep are the least either may be, for a room with no noise at all.
const startOver = 3;
const keepOver = 1.8;
const leastStart = 0.008;
const leastKeep = 0.005;

// A sound is speech once it was loud for this many looks: a key, a click
// or a cough is shorter. While the agent works it takes more, as what is
// sent then stops what the agent is doing. quietFor milliseconds of quiet
// end what the person was saying, and longestSaid seconds end it in any
// case, so a room that never falls quiet is still heard.
const looksForSpeech = 2;
const looksToInterrupt = 4;
const quietFor = 800;
const longestSaid = 15;

// Hearing is what the microphone is doing: off, waiting for speech,
// hearing it, or turning what was said into words.
export type Hearing = "idle" | "listening" | "hearing" | "sending";

// pcmOf is what was said in a recording as plain samples: one channel of
// 16-bit samples, clipRate a second, the low byte first. Only its last
// seconds are kept, in which the person spoke: a speech service given
// half a minute of the room before the words makes words up. They are
// counted from the end, as a recording may hold less than the time it
// ran for.
async function pcmOf(recording: Blob, last: number): Promise<Uint8Array<ArrayBuffer>> {
  const audio = new AudioContext();
  try {
    const heard = await audio.decodeAudioData(await recording.arrayBuffer());
    const from = Math.max(0, Math.min(heard.duration - last, heard.duration - 0.1));
    const again = new OfflineAudioContext(1, Math.max(1, Math.ceil((heard.duration - from) * clipRate)), clipRate);
    const source = again.createBufferSource();
    source.buffer = heard;
    source.connect(again.destination);
    source.start(0, from);
    const samples = (await again.startRendering()).getChannelData(0);
    const bytes = new Uint8Array(new ArrayBuffer(samples.length * 2));
    const view = new DataView(bytes.buffer);
    samples.forEach((v, i) => view.setInt16(i * 2, Math.round(Math.max(-1, Math.min(1, v)) * 32767), true));
    return bytes;
  } finally {
    audio.close();
  }
}

// clipOf turns a recording into the clip a live agent's model hears: the
// samples of pcmOf in base64. It gives "" for a recording longer than a
// session takes.
async function clipOf(recording: Blob, last: number): Promise<string> {
  const bytes = await pcmOf(recording, last);
  if (bytes.length > clipSeconds * clipRate * 2) {
    return "";
  }
  let text = "";
  for (let i = 0; i < bytes.length; i += 0x8000) {
    text += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  }
  return btoa(text);
}

// wavOf turns a recording into a WAV file of what was said, for the
// speech service: the samples of pcmOf under a WAV's 44-byte header.
async function wavOf(recording: Blob, last: number): Promise<Blob> {
  const bytes = await pcmOf(recording, last);
  const head = new DataView(new ArrayBuffer(44));
  const put = (at: number, word: string) => [...word].forEach((c, i) => head.setUint8(at + i, c.charCodeAt(0)));
  put(0, "RIFF");
  head.setUint32(4, 36 + bytes.length, true);
  put(8, "WAVEfmt ");
  head.setUint32(16, 16, true);
  head.setUint16(20, 1, true); // plain samples
  head.setUint16(22, 1, true); // one channel
  head.setUint32(24, clipRate, true);
  head.setUint32(28, clipRate * 2, true);
  head.setUint16(32, 2, true);
  head.setUint16(34, 16, true);
  put(36, "data");
  head.setUint32(40, bytes.length, true);
  return new Blob([head, bytes], { type: "audio/wav" });
}

// note tells the product's own app what the microphone did, which the app
// writes to a file, so a microphone that stopped hearing can be looked
// into afterwards. It never carries what was said. A browser has no such
// app, and nothing is noted there.
function note(what: string) {
  (window as { webkit?: { messageHandlers?: { osd?: { postMessage(m: string): void } } } }).webkit?.messageHandlers?.osd?.postMessage(`mic: ${what}`);
}

// beep sounds a short tone, so a person who starts or stops listening
// with the computer's talk key hears it without seeing the page.
function beep(pitch: number) {
  const audio = new AudioContext();
  const tone = audio.createOscillator();
  const gain = audio.createGain();
  tone.frequency.value = pitch;
  gain.gain.value = 0.08;
  tone.connect(gain).connect(audio.destination);
  tone.onended = () => audio.close();
  tone.start();
  tone.stop(audio.currentTime + 0.12);
}

// Speak is the microphone button: one click starts listening, the next
// stops, and the words said are given to onWords, which sends them or
// shows them in the message box. While it listens, each thing said goes
// as soon as the person pauses, so nobody waits for a click to be heard. With onClip, the recording is first
// offered as a clip, for an agent whose model hears it itself; the words
// are read from it only when onClip does not take it. Ctrl+Shift+Space
// does what the click does, from anywhere on the page, so a task is said
// without the mouse; and the computer's talk key, tapped twice, starts
// listening from any program, until its next press stops it. It shows
// nothing in a browser that cannot record.
//
// With orb it is drawn as the Talk screen's orb, a large round button
// that shows listening, or the agent working (busy), by how it moves.
export function Speak({
  disabled,
  onWords,
  onClip,
  orb,
  busy,
  onHearing,
  onProblem,
}: {
  disabled: boolean;
  onWords: (words: string) => void;
  onClip?: (clip: string) => Promise<boolean>;
  orb?: boolean;
  busy?: boolean;
  onHearing?: (now: Hearing) => void;
  onProblem?: (words: string) => void;
}) {
  const [state, setHearing] = useState<Hearing>("idle");
  // The orb, which swells with the voice: a person sees at once that the
  // microphone hears them.
  const button = useRef<HTMLButtonElement>(null);
  // setState keeps what the microphone is doing, and tells the page.
  const setState = (now: Hearing) => {
    setHearing(now);
    given.current.onHearing?.(now);
  };
  const [problem, setShown] = useState("");
  // setProblem keeps why nothing was heard, and tells the page.
  const setProblem = (words: string) => {
    setShown(words);
    given.current.onProblem?.(words);
  };
  // hush ends the listening under way; null while not listening.
  const hush = useRef<(() => void) | null>(null);
  // sending counts the things said that are being turned into words.
  const sending = useRef(0);
  // The newest of what the page gave, for a recording that ends later.
  const given = useRef({ onWords, onClip, busy, onHearing, onProblem });
  given.current = { onWords, onClip, busy, onHearing, onProblem };

  // A person who leaves the chat while speaking is no longer heard, and
  // what they said last goes nowhere.
  useEffect(() => () => hush.current?.(), []);

  // said sends one thing the person said: as a clip when the agent's
  // model hears it itself, else as the words read from it. A recording
  // the browser cannot turn into a clip is read as words too.
  async function said(recording: Blob, last: number) {
    const { onWords, onClip } = given.current;
    if (onClip) {
      const clip = await clipOf(recording, last).catch(() => "");
      if (clip && (await onClip(clip))) {
        return;
      }
    }
    sending.current++;
    setState("sending");
    try {
      const words = await hearSpeech(await wavOf(recording, last).catch(() => recording));
      note(`${last.toFixed(1)} s sent, ${words ? words.split(/\s+/).length : 0} words came back`);
      if (words) {
        setProblem("");
        onWords(words);
      } else {
        setProblem("No words were heard");
      }
    } catch (err) {
      note(`sending failed: ${errorText(err)}`);
      setProblem(errorText(err));
    }
    if (--sending.current === 0) {
      setState(hush.current ? "listening" : "idle");
    }
  }

  // listen asks the browser for the microphone and listens until
  // stopped. Each thing said is sent when the person has been quiet for
  // quietFor after it, and the microphone goes on listening for the next.
  // A recording in which nobody spoke is dropped, and begun again every
  // clipSeconds, between sounds, so that none grows long.
  async function listen() {
    setProblem("");
    let stream: MediaStream;
    try {
      stream = await navigator.mediaDevices.getUserMedia({ audio: true });
    } catch (err) {
      note(`no microphone: ${errorText(err)}`);
      setProblem("The browser gave no microphone: allow it for this page, then try again");
      return;
    }
    const audio = new AudioContext();
    audio.onstatechange = () => note(`audio ${audio.state}`);
    // A microphone the system took away is asked for again, so the page
    // goes on hearing without a click.
    const track = stream.getAudioTracks()[0];
    track.onmute = () => note("microphone muted");
    track.onunmute = () => note("microphone heard again");
    track.onended = () => {
      note("microphone ended, asking again");
      if (hush.current) {
        hush.current();
        listen();
      }
    };
    // A browser may hold a new one still until the page is used, and a
    // still one hears nothing.
    audio.resume().catch(() => undefined);
    const meter = audio.createAnalyser();
    audio.createMediaStreamSource(stream).connect(meter);
    const samples = new Float32Array(meter.fftSize);
    let rec: MediaRecorder;
    let spoke = false;
    let loudLooks = 0;
    let room = 0;
    let began = 0;
    let first = 0;
    let quietSince = 0;
    let stopped = 0;
    let over = false;
    // release gives the microphone back: the browser shows it as in use
    // until its tracks stop.
    const release = () => {
      stream.getTracks().forEach((t) => t.stop());
      audio.close();
    };

    // record begins the next recording on the open microphone.
    const record = () => {
      const parts: Blob[] = [];
      const mine = new MediaRecorder(stream);
      mine.ondataavailable = (e) => parts.push(e.data);
      mine.onstop = () => {
        // What was said starts a little before it was first loud.
        const heard = spoke;
        const last = (stopped - first + 400) / 1000;
        if (over) {
          release();
        } else {
          record();
          setState(sending.current > 0 ? "sending" : "listening");
        }
        if (heard) {
          said(new Blob(parts, { type: mine.mimeType }), last);
        }
      };
      spoke = false;
      loudLooks = 0;
      began = Date.now();
      rec = mine;
      try {
        mine.start();
      } catch (err) {
        note(`recording did not start: ${errorText(err)}`);
        setProblem("The microphone stopped: click the orb twice to start it again");
      }
    };
    const look = window.setInterval(() => {
      // A browser may put the sound to sleep, as when another program
      // takes the sound for a moment: it is woken, or nothing is heard.
      if (audio.state !== "running") {
        audio.resume().catch(() => undefined);
      }
      meter.getFloatTimeDomainData(samples);
      const now = Date.now();
      const level = Math.sqrt(samples.reduce((sum, v) => sum + v * v, 0) / samples.length);
      const isLoud = level > (loudLooks > 0 ? Math.max(leastKeep, room * keepOver) : Math.max(leastStart, room * startOver));
      const rise = isLoud ? 0.005 : 0.05;
      room = level < room ? room * 0.8 + level * 0.2 : room * (1 - rise) + level * rise;
      button.current?.style.setProperty("--voice", String(Math.min(1, level * 12)));
      if (isLoud) {
        if (loudLooks === 0) {
          first = now;
        }
        loudLooks++;
        quietSince = now;
        if (!spoke && loudLooks >= (given.current.busy ? looksToInterrupt : looksForSpeech)) {
          spoke = true;
          note(`hearing, level ${level.toFixed(3)} over a room of ${room.toFixed(3)}`);
          setState("hearing");
        }
      } else if (!spoke && now - quietSince > quietFor) {
        // A short sound followed by quiet was no speech.
        loudLooks = 0;
      }
      const ended = spoke
        ? now - quietSince > quietFor || now - first > longestSaid * 1000
        : loudLooks === 0 && now - began > clipSeconds * 1000;
      if (ended && rec.state === "recording") {
        stopped = now;
        rec.stop();
      }
    }, 100);
    hush.current = () => {
      over = true;
      hush.current = null;
      window.clearInterval(look);
      // A recording that has stopped already releases the microphone
      // when its end is handled.
      if (rec.state === "recording") {
        stopped = Date.now();
        rec.stop();
      }
      note("stopped listening");
      setState("idle");
    };
    record();
    note("listening");
    setState("listening");
  }

  // toggle starts listening, or stops it; what was being said when it
  // stops is still sent.
  function toggle() {
    if (disabled) {
      return;
    }
    if (hush.current) {
      hush.current();
    } else {
      listen();
    }
  }
  // The key calls the newest toggle, which knows whether it listens.
  const press = useRef(toggle);
  press.current = toggle;
  useEffect(() => {
    if (!canRecord) {
      return;
    }
    const pressed = (e: KeyboardEvent) => {
      if (e.code === "Space" && e.ctrlKey && e.shiftKey && !e.repeat) {
        e.preventDefault();
        press.current();
      }
    };
    window.addEventListener("keydown", pressed);
    return () => window.removeEventListener("keydown", pressed);
  }, []);

  // The computer's talk key starts listening and stops it, each with a
  // tone; a start while listening, or a stop while not, does nothing.
  const listens = useRef(false);
  listens.current = state !== "idle";
  useEffect(() => {
    if (!canRecord) {
      return;
    }
    // The app and Comm Head may both tell the same press: the second, a
    // moment later, is the same press and not a new one.
    let last = { detail: "", at: 0 };
    const pressed = (e: Event) => {
      const detail = (e as CustomEvent<string>).detail;
      const start = detail === "start";
      const again = detail === last.detail && Date.now() - last.at < 1500;
      last = { detail, at: Date.now() };
      if (!again && start !== listens.current) {
        beep(start ? 880 : 440);
        press.current();
      }
    };
    window.addEventListener(talkKeyPressed, pressed);
    return () => window.removeEventListener(talkKeyPressed, pressed);
  }, []);

  if (!canRecord) {
    return null;
  }
  return (
    <>
      <button
        ref={button}
        type="button"
        className={orb ? `orb ${state === "idle" ? (busy ? "working" : "") : `${state}${busy ? " working" : ""}`}` : state !== "idle" ? "small primary" : "small quiet"}
        onClick={toggle}
        disabled={disabled}
        aria-pressed={state !== "idle"}
        aria-label={state !== "idle" ? "Stop listening" : "Speak a message"}
        title={
          state !== "idle"
            ? "Listening: what you say is sent when you pause. Click or press Ctrl+Shift+Space to stop"
            : "Speak a message (Ctrl+Shift+Space)"
        }
      >
        <Icon name="mic" />
      </button>
      {problem && !orb && (
        <span className="speak-problem bad-text small" role="status">
          {problem}
        </span>
      )}
    </>
  );
}
