// The Console's API as the page calls it: computers, workflows, recordings,
// sessions and agents, with the Console's access token when the person
// gave one in this tab.

// Vault is the vault a computer reads its secrets from, as its health
// check shows it: never a credential.
export interface Vault {
  kind: string;
  address: string;
  sign_in: string;
}

// Health is what a computer's Comm Head answered to a health check.
export interface Health {
  build: string;
  system: string;
  // driver is its state; why a stopped driver stopped is in the health
  // check's problem.
  driver: string;
  // gitagent is whether the agent's program sits beside Comm Head:
  // "stopped" when it does, "" when it is not installed.
  gitagent?: string;
  vault?: Vault;
  // screenshots is the computer's setting, kept by its Comm Head; absent
  // from a Comm Head too old to have it.
  screenshots?: Settings["screenshots"];
  // browsers names each browser whose extension is connected to the
  // driver, as "chrome" or "edge"; absent when none is.
  browsers?: string[];
}

// HealthCheck is a computer's last health check: problem is "" when the
// computer can take a session.
export interface HealthCheck {
  at: string;
  health?: Health;
  problem: string;
}

// Computer is a computer as the Console answers it: whether it has an
// access token, never the token.
export interface Computer {
  id: string;
  name: string;
  address: string;
  has_access_token: boolean;
  last_health_check?: HealthCheck;
  // vault is how its Comm Head reaches its vault, as set from the Console.
  vault?: VaultSettings;
  // in_use is the session running on it, if one is: a computer takes one
  // session at a time.
  in_use?: InUse;
  // cert_sha256 is the fingerprint of the certificate the Console holds
  // its Comm Head to: lower-case hex SHA-256, 64 characters, as
  // `commhead fingerprint` prints it there; "" for an http address on this
  // computer.
  cert_sha256: string;
  // triggers_paused is whether its triggers wait for a person to confirm a
  // new address or certificate, which confirmComputer does.
  triggers_paused: boolean;
}

// InUse is the session running on a computer: which, whether it is a
// chat, the recording it tries when it is a trial, and since when.
export interface InUse {
  id: string;
  chat: boolean;
  trial_of?: string;
  started_at: string;
}

// Settings are how a computer works for its sessions, kept by its Comm Head
// and changed only between sessions; its health shows them. screenshots
// "off" means no picture of its screen is taken for the agent, which works
// from the screen's text; a person watching it live still sees it.
export interface Settings {
  screenshots: "on" | "off";
}

// VaultSettings are how a computer's Comm Head reaches its vault: nothing
// secret. kind "" means none. sign_in is "identity" (the machine's managed
// identity or instance role) or "key" (a key set on the computer itself).
export interface VaultSettings {
  kind: "" | "azure" | "aws";
  address?: string;
  region?: string;
  tenant_id?: string;
  client_id?: string;
  sign_in: "identity" | "key";
}

// AuditEntry is one change made through the Console: when, who, what, to
// what, and in words.
export interface AuditEntry {
  at: string;
  actor: string;
  action: string;
  subject: string;
  detail: string;
}

// VaultTest is whether a computer's Comm Head signed in to its vault and
// may read from it, and when not, why.
export interface VaultTest {
  connected: boolean;
  problem?: string;
}

// WorkflowVersion is one saved version of a workflow; file is there when
// one workflow is asked for, not in the list.
export interface WorkflowVersion {
  id: string;
  version: number;
  name: string;
  description: string;
  saved_at: string;
  file?: string;
  // workflow is the file as the format reads it, with the file.
  workflow?: Workflow;
}

// Workflow is a workflow file as the Console reads it, in the format's own
// field names.
export interface Workflow {
  Name: string;
  Description?: string;
  System: string;
  Inputs?: Input[] | null;
  Steps: Step[] | null;
}

// Input is one of a workflow's inputs: a text, or rows with columns, some
// of them sealed.
export interface Input {
  Name: string;
  Type: string;
  Default?: string | null;
  Columns?: string[] | null;
  SealedColumns?: string[] | null;
}

// Target is an element as a step names it: its window or app, the
// containers it sits in, its role and name, and the texts of its row.
export interface Target {
  Window?: string;
  App?: string;
  In?: { Role?: string; Name?: string }[] | null;
  Role?: string;
  Name?: string;
  Row?: string[] | null;
  // Label and Placeholder are other ways a step finds its element when its
  // role and name find none or several: the words of the label beside it,
  // and the hint it shows while empty.
  Label?: string;
  Placeholder?: string;
}

// IfCondition is an if's condition: When, on a row's values, or Shows, an
// element on the screen, or with Gone, its absence.
export interface IfCondition {
  When?: string;
  Shows?: Target & { Gone?: boolean };
}

// Step is one step of a workflow; exactly one of its actions is set.
export interface Step {
  ID: string;
  Action: string;
  Guide?: string;
  Open?: { App?: string; Path?: string; URLs?: string[] | null } | null;
  Find?: (Target & { Capture?: string }) | null;
  Set?: (Target & { Value: string; By?: string }) | null;
  Click?: (Target & { Button?: string; Count?: number }) | null;
  Press?: (Target & { Keys: string }) | null;
  WaitFor?: (Target & { Gone?: boolean }) | null;
  // Hover points the pointer at an element and leaves it there, as a menu
  // that opens under the pointer needs.
  Hover?: Target | null;
  // ForEach's Restart is "each_row" when every row starts where the first
  // did, the workflow's open steps played again before it.
  ForEach?: { Rows: string; Restart?: string; Steps: Step[] | null } | null;
  If?: (IfCondition & { Then?: Step[] | null; Else?: Step[] | null }) | null;
  Expect?: (Target & { Value?: string })[] | null;
  Timeout?: string;
  Retry?: { Times: number; Every?: string } | null;
}

// Agent is an agent definition's newest version, with the model that runs
// it.
export interface Agent {
  id: string;
  version: number;
  name: string;
  label: string;
  description: string;
  // model is what runs it, as "connector:name": "openai:gpt-5.5".
  model: string;
  // harness is what runs it on a computer: "gitagent", "own" for the
  // loop Comm Head runs itself, or "live" for that loop on one open
  // connection to a real-time model.
  harness: string;
  saved_at: string;
  // files are the definition's files, by name, when one agent is asked
  // for.
  files?: Record<string, string>;
}

// Listed is one thing a model service offers to run an agent: a model, or
// on some services an agent that stands in for one, when model is the
// model it answers with.
export interface Listed {
  id: string;
  name: string;
  description: string;
  model: string;
}

// Offered is what one connector's service offers, or problem saying why it
// could not be listed.
export interface Offered {
  connector: string;
  models: Listed[];
  problem?: string;
}

// RowOutcome is how one row of a session ended.
export interface RowOutcome {
  row: number;
  outcome: string;
  text?: string;
  // step is the step a row that waits for a person stopped at; text is
  // then the question.
  step?: string;
}

// RowResult is how one row of a run or a trial ended, as its run's page
// and a trial's card show it: its outcome, the step it ended at ("" for
// none), why, and the fields a submit found emptied and put again.
export interface RowResult {
  row: number;
  outcome: string;
  step: string;
  reason: string;
  repaired?: string[] | null;
}

// Session is a session as the Console answers it; one session alone has
// its rows' plain cells and their outcomes.
export interface Session {
  id: string;
  computer: string;
  workflow: string;
  workflow_version: number;
  agent?: string;
  agent_version?: number;
  started_at: string;
  ended_at?: string;
  outcome?: string;
  reason?: string;
  // trigger is the trigger that started the session, when one did.
  trigger?: string;
  // trial_of is the recording whose draft the session played as a trial;
  // "" or absent for a run.
  trial_of?: string;
  rows?: Record<string, string>[];
  row_outcomes?: RowOutcome[];
  // row_results are how each row ended, with the fields put again; rows,
  // above, have a sealed column's cells as "••••".
  row_results?: RowResult[] | null;
  // mode is how one session alone played, left out for a chat, with its
  // agent's name and harness.
  mode?: typeof asRecorded | typeof agentStepsIn;
  agent_name?: string;
  harness?: string;
  // rows_total is how many rows it plays; rows_done and rows_failed how
  // many have ended each way so far.
  rows_total: number;
  rows_done: number;
  rows_failed: number;
  // rows_waiting is how many rows wait for a person's answer.
  rows_waiting: number;
  // failed_before_rows says it failed before its first row, in a step
  // before the rows, so no row ended either way.
  failed_before_rows?: boolean;
  // usage is what the session's agent used of its model, when it used any.
  usage?: Usage;
  // permissions is a chat's permission mode: "ask" has the person approve
  // each action of the agent's that may send, submit, save or close;
  // "auto" lets those go without asking.
  permissions?: Permissions;
}

// Permissions are a chat's permission modes.
export type Permissions = "ask" | "auto";

// Usage is what an agent used of its model; cost_usd is missing when its
// harness does not know the model's price.
export interface Usage {
  input_tokens: number;
  output_tokens: number;
  requests: number;
  cost_usd?: number;
}

// SessionEvent is one event of a session, as Comm Head wrote it.
export interface SessionEvent {
  id: number;
  at: string;
  kind: string;
  row?: number;
  step?: string;
  text?: string;
  outcome?: string;
  // tool and decision are a tool call's: what the agent called, and the
  // guard's allow or refuse; input is what it called it with.
  tool?: string;
  decision?: string;
  input?: Record<string, unknown>;
  // seen is what the front window showed when a step failed, an element
  // a line.
  seen?: string;
  // approval is the id of the approval an approval_asked event asks a
  // person for, and an approval_answered event answers.
  approval?: string;
}

// The ways a session plays: the workflow alone, with the agent taking a
// step whose screen changed, or a chat, the agent's alone, of no workflow.
export const asRecorded = "as_recorded";
export const agentStepsIn = "agent_steps_in";
export const chat = "chat";

// modeOf is the way run plays. A chat is the run of no workflow that is no
// trial either: a trial plays a recording's draft, which is no saved
// workflow.
export function modeOf(run: Session): string {
  return !run.workflow && !run.trial_of ? chat : run.agent ? agentStepsIn : asRecorded;
}

// StartSession is what starting a session sends.
// A run takes its rows as CSV text or as a list; answers, one for each
// row, are a person's answers to the rows session answering stopped at.
export interface StartSession {
  computer: string;
  workflow: string;
  version: number;
  inputs: Record<string, string>;
  rows_csv?: string;
  rows?: Record<string, string>[];
  mode: string;
  agent?: string;
  agent_version?: number;
  answers?: string[];
  answering?: string;
  // from is the id of the step the session starts at, the steps before
  // it left out; pause_at the ids of the steps it pauses before. Both are
  // for trying a workflow out.
  from?: string;
  pause_at?: string[];
}

// RecordingStep is one step a recording captured: its words, how many
// elements its target matched when captured (1 is the only good answer),
// and the step as the workflow file holds it, in the format's own names.
export interface RecordingStep {
  id: string;
  action: string;
  guide?: string;
  matches: number;
  step: Step;
}

// Draft is a stopped recording's workflow: its file, what to fix before
// saving it, and what to consider.
export interface Draft {
  text: string;
  problems: { step: string; text: string }[] | null;
  suggestions: { kind: string; step: string; text: string }[] | null;
  // notes are what the draft decided by itself and a person may undo, as
  // starting each row from the start page (kind restart_each_row).
  notes?: { kind: string; step: string; text: string }[] | null;
}

// Recording is a recording as the Console answers it.
export interface Recording {
  id: string;
  computer: string;
  name: string;
  // started_at is when it started, stopped_at when it stopped, absent
  // while it records; saved_as is the workflow it was saved as, "" or
  // absent while it is none. (Its workflow is its draft as the format
  // reads it, so the saved workflow's id cannot take that name.)
  // from_chat is the chat it was made from, absent for one a person
  // recorded.
  started_at?: string;
  stopped_at?: string;
  saved_as?: string;
  from_chat?: string;
  // browsers are those whose extension was connected as it started, null
  // when that is not known.
  browsers?: string[] | null;
  paused: boolean;
  stopped: boolean;
  steps: RecordingStep[];
  // marks are the each-row and if marks, each after the number of steps
  // before it.
  marks: RecordingMark[];
  draft?: Draft;
  // workflow is the draft as the format reads it, once stopped.
  workflow?: Workflow;
  problem?: string;
  // ended is why the recording ended with no stop, in its computer's Comm
  // Head's words.
  ended?: string;
  // columns are the rows file's columns, by the names the Console gave
  // them; sample is the row the person types, by column, a sealed
  // column's cell left out; sealed names the sealed columns.
  columns?: string[];
  sample?: Record<string, string>;
  sealed?: string[];
  // trials are the trials of its draft, newest first; tried is whether the
  // newest played the draft as it now stands and every row ended done.
  trials?: Trial[] | null;
  tried?: boolean;
  // written are the changes an agent made to the draft that still stand,
  // oldest first, each with the number that undoes it.
  written?: Written[] | null;
  // draft_version counts the draft's changes, from 1: a trial whose
  // tried_version is lower played an earlier draft.
  draft_version?: number;
}

// Trial is one trial of a recording's draft: the session that played it,
// how it ended and how far its rows got, the step it failed at, "" for
// none, tried_version, which counts the draft's changes up to the one it
// played, and the fixes its agent's steps suggest to the draft, left out
// when it has none.
export interface Trial {
  session: string;
  started_at: string;
  ended_at?: string;
  outcome?: string;
  reason?: string;
  rows_total: number;
  rows_done: number;
  rows_failed: number;
  rows_waiting: number;
  failed_step: string;
  tried_version: number;
  fixes?: TrialFix[];
  // mode is how it played: as recorded, or with agent stepping in, named
  // agent_name, in harness; rows are the rows it played, a sealed
  // column's cells as "••••"; row_results how each ended; agent_steps how
  // many steps the agent took over.
  mode?: typeof asRecorded | typeof agentStepsIn;
  agent?: string;
  agent_name?: string;
  harness?: string;
  rows?: Record<string, string>[] | null;
  row_results?: RowResult[] | null;
  agent_steps?: number;
}

// TrialFix is what a trial's agent did to get past a step, offered to the
// draft: the agent_did event that holds it, which accepting it names, the
// step, the steps it adds before the step in words, and the values those
// put for every row.
export interface TrialFix {
  event: number;
  step: string;
  added: string[];
  literal?: string[];
}

// TryRecording is what trying a recording's draft sends: the rows to play,
// as a list or as CSV text (rows_csv, its first line's headers made column
// names), none for a recording with no rows file; as recorded or with an
// agent stepping in; and the steps to pause before.
export interface TryRecording {
  rows?: Record<string, string>[];
  rows_csv?: string;
  mode: typeof asRecorded | typeof agentStepsIn;
  agent?: string;
  pause_at?: string[];
}

// RecordingMark is an each-row or if mark of a recording: its kind, the
// number of steps before it, and what it does in words.
export interface RecordingMark {
  kind: "each_start" | "each_end" | "if_start" | "if_end";
  at: number;
  text: string;
}

// StartRecording is what starting a recording sends; the workflow's system
// is the computer's, from its health check.
export interface StartRecording {
  computer: string;
  name: string;
  columns: string[];
  sealed: string[];
  sample: Record<string, string>;
}

// Control is one of the recording panel's controls. An if's condition is
// in the workflow format's own names, as the Console reads it strictly.
export interface Control {
  kind: string;
  // step is the step it is about, from 0; last is a wrap's last step.
  step?: number;
  last?: number;
  value?: string;
  if?: IfCondition;
}

// NeedsToken is the error of a call the Console refused for want of its
// access token.
export class NeedsToken extends Error {}

// ConsoleError is an error the Console answered: its words and its
// status, such as 409 for a version someone saved meanwhile.
export class ConsoleError extends Error {
  status: number;

  constructor(message: string, status: number) {
    super(message);
    this.status = status;
  }
}

// needsTokenEvent is the event the page hears when the Console asks for
// its access token, so it can ask the person for it.
export const needsTokenEvent = "console-needs-token";

// tokenKey is where this tab keeps the Console's access token.
const tokenKey = "console-access-token";

// memoryToken holds the token when the browser keeps no storage for the
// page.
let memoryToken = "";

// token is the Console's access token the person gave in this tab, or "".
// The browser may refuse its storage, as in a private window; the token is
// then the one kept in memory.
function token(): string {
  try {
    return sessionStorage.getItem(tokenKey) ?? memoryToken;
  } catch {
    return memoryToken;
  }
}

// saveToken keeps the Console's access token for this tab only, so it is
// gone when the tab closes.
export function saveToken(token: string): void {
  try {
    sessionStorage.setItem(tokenKey, token);
  } catch {
    // Kept for no longer than this page, then.
    memoryToken = token;
  }
}

// authorized is the headers that carry the access token, when there is
// one.
function authorized(headers: Record<string, string>): Record<string, string> {
  const t = token();
  if (t) {
    headers["Authorization"] = `Bearer ${t}`;
  }
  return headers;
}

// refused is the error of a 401: the page is told to ask for the token.
function refused(): NeedsToken {
  window.dispatchEvent(new Event(needsTokenEvent));
  return new NeedsToken("the Console asks for its access token");
}

// call sends method and path to the Console, with body as JSON when there
// is one, and reads its answer as a T. A 401 is NeedsToken; any other
// error is a ConsoleError with the Console's own words and its status.
//
// A change says it is JSON even with no body, as a stop's: the Console
// refuses any change that does not, as a web page on another site could
// send one without asking.
async function call<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers = authorized(method === "GET" ? {} : { "Content-Type": "application/json" });
  const res = await fetch(path, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) });
  if (!res.ok) {
    throw await failure(res);
  }
  const text = await res.text();
  return (text ? JSON.parse(text) : undefined) as T;
}

// failure is the error of an answer that is not ok: NeedsToken for a 401,
// and otherwise a ConsoleError with the Console's own words and its status.
//
// A 429 is a wrong token from an address that sent many: the token this
// tab holds is wrong, so the page asks for it again, and the words say
// that the right one is taken at once, while another try waits the
// seconds of Retry-After. A 503 with no words
// of its own, as from a server half way down, is the Console shutting
// down; one with words, such as no key for a model service, says them.
async function failure(res: Response): Promise<Error> {
  if (res.status === 401) {
    return refused();
  }
  if (res.status === 429) {
    const wait = Number(res.headers.get("Retry-After")) || 60;
    window.dispatchEvent(new Event(needsTokenEvent));
    return new ConsoleError(
      `The access token this tab holds is wrong, and too many wrong ones came from this computer: give the right one, which is taken at once, or wait ${wait} s before trying another.`,
      429,
    );
  }
  const reply = await res.json().catch(() => undefined);
  const otherwise = res.status === 503 ? "the Console is shutting down: try again once it is back" : `the Console answered ${res.status}`;
  return new ConsoleError(reply?.error ?? otherwise, res.status);
}

// at is a path with each of its parts made safe for a URL.
function at(...parts: (string | number)[]): string {
  return "/api/" + parts.map((p) => encodeURIComponent(String(p))).join("/");
}

// listComputers lists the computers the Console knows, by name.
export function listComputers(): Promise<Computer[]> {
  return call<Computer[]>("GET", at("computers"));
}

// addComputer adds a computer: its name, its Comm Head's address, the
// access token that Comm Head asks for, and the fingerprint of its
// certificate, "" for the Console to take the one it shows now.
export function addComputer(name: string, address: string, accessToken: string, certSHA256: string): Promise<Computer> {
  return call<Computer>("POST", at("computers"), { name, address, access_token: accessToken, cert_sha256: certSHA256 || undefined });
}

// updateComputer changes a computer's name and address, its access token
// when one is given, and the fingerprint of its certificate when one is
// given, as after its Comm Head made a new one. A new address forgets the
// token and the certificate the old one had. A new address or certificate
// pauses the computer's triggers until a person confirms it.
export function updateComputer(id: string, name: string, address: string, accessToken?: string, certSHA256?: string): Promise<Computer> {
  return call<Computer>("PUT", at("computers", id), { name, address, access_token: accessToken, cert_sha256: certSHA256 || undefined });
}

// confirmComputer says a person checked a computer's new address or
// certificate, so its triggers play on it again.
export function confirmComputer(id: string): Promise<Computer> {
  return call<Computer>("POST", at("computers", id, "confirm"));
}

// VaultSet is a computer once its vault is set: whether its Comm Head took
// the settings, and why not; they are kept either way.
export type VaultSet = Computer & { vault_sent: boolean; vault_problem?: string };

// setVault sets a computer's vault settings, or takes them away with kind
// "", and sends them to its Comm Head.
export function setVault(id: string, v: VaultSettings): Promise<VaultSet> {
  return call<VaultSet>("PUT", at("computers", id, "vault"), v);
}

// setSettings sends a computer's settings to its Comm Head, which keeps
// them, and returns the computer with a fresh health check showing them.
export function setSettings(id: string, s: Settings): Promise<Computer> {
  return call<Computer>("PUT", at("computers", id, "settings"), s);
}

// listAudit reads the audit log's newest entries, the newest first.
export function listAudit(): Promise<AuditEntry[]> {
  return call<AuditEntry[]>("GET", at("audit"));
}

// deleteComputer forgets a computer.
export function deleteComputer(id: string): Promise<void> {
  return call<void>("DELETE", at("computers", id));
}

// checkHealth asks the computer's Comm Head for its health, which the
// Console keeps as the computer's last health check.
export function checkHealth(id: string): Promise<HealthCheck> {
  return call<HealthCheck>("POST", at("computers", id, "health-check"));
}

// startChat starts a chat on the computer with the agent, a run of no
// workflow, with its first task in words, or "" for the agent to wait for
// the person's first message, in the permission mode chosen; watch lets a
// live agent's model see the screen as pictures, and think has the model
// think before each answer, slower and more careful.
export function startChat(computer: string, agent: string, instruction: string, permissions: Permissions, watch: boolean, think = false): Promise<Session> {
  return call<Session>("POST", at("sessions"), { computer, mode: chat, agent, instruction, permissions, watch: watch || undefined, think: think || undefined });
}

// watchScreen reads the computer's screen as it changes, from one answer
// that stays open, and gives each new picture to onFrame. It returns when
// the computer ends the stream, and signal stops it. The answer is a
// run of parts, each a few header lines, an empty line and a JPEG of the
// length its headers say.
export async function watchScreen(id: string, signal: AbortSignal, onFrame: (picture: Blob) => void): Promise<void> {
  const res = await fetch(at("computers", id, "screen", "stream"), { headers: authorized({}), signal });
  if (!res.ok || !res.body) {
    throw await failure(res);
  }
  const reader = res.body.getReader();
  let kept = new Uint8Array(0);
  for (;;) {
    const { done, value } = await reader.read();
    if (done) {
      return;
    }
    const joined = new Uint8Array(kept.length + value.length);
    joined.set(kept);
    joined.set(value, kept.length);
    kept = joined;
    for (;;) {
      const head = headersEnd(kept);
      if (head < 0) {
        break;
      }
      const length = Number(/content-length: *(\d+)/i.exec(new TextDecoder().decode(kept.subarray(0, head)))?.[1]);
      if (!Number.isFinite(length)) {
        throw new Error("The screen's stream is not in the form the Console sends");
      }
      if (kept.length < head + length + 2) {
        break;
      }
      onFrame(new Blob([kept.slice(head, head + length)], { type: "image/jpeg" }));
      kept = kept.slice(head + length + 2);
    }
  }
}

// videoWait is how long, in milliseconds, the screen's video may take to
// start before the page gives it up and shows the stream of pictures.
const videoWait = 8000;

// watchVideo opens the computer's screen as video: one WebRTC connection
// from this browser straight to the computer, the offer and the answer
// passed through the Console. onVideo is given the video once it comes.
// It returns when the connection ends after having shown video, and
// signal ends it; it throws when no video comes, as on a computer with
// no encoder or a network that lets no such connection through.
export async function watchVideo(id: string, signal: AbortSignal, onVideo: (video: MediaStream) => void): Promise<void> {
  const pc = new RTCPeerConnection();
  try {
    pc.addTransceiver("video", { direction: "recvonly" });
    let came = false;
    const over = new Promise<void>((resolve, reject) => {
      const none = window.setTimeout(() => reject(new Error("The screen's video did not start")), videoWait);
      pc.ontrack = (e) => {
        came = true;
        clearTimeout(none);
        onVideo(e.streams[0] ?? new MediaStream([e.track]));
      };
      pc.onconnectionstatechange = () => {
        if (["failed", "disconnected", "closed"].includes(pc.connectionState)) {
          clearTimeout(none);
          if (came) {
            resolve();
          } else {
            reject(new Error("The screen's video could not connect"));
          }
        }
      };
      signal.addEventListener("abort", () => {
        clearTimeout(none);
        resolve();
      });
    });
    await pc.setLocalDescription(await pc.createOffer());
    // The offer is sent once it holds this browser's addresses, or after
    // two seconds with those found by then.
    await new Promise<void>((resolve) => {
      const enough = window.setTimeout(resolve, 2000);
      pc.onicegatheringstatechange = () => {
        if (pc.iceGatheringState === "complete") {
          clearTimeout(enough);
          resolve();
        }
      };
    });
    const answer = await call<{ sdp: string }>("POST", at("computers", id, "screen", "rtc"), { sdp: pc.localDescription?.sdp });
    if (signal.aborted) {
      return;
    }
    await pc.setRemoteDescription({ type: "answer", sdp: answer.sdp });
    await over;
  } finally {
    pc.close();
  }
}

// headersEnd is where a part's headers end in bytes, just after their
// empty line, or -1 when the empty line has not come yet.
function headersEnd(bytes: Uint8Array): number {
  for (let i = 3; i < bytes.length; i++) {
    if (bytes[i - 3] === 13 && bytes[i - 2] === 10 && bytes[i - 1] === 13 && bytes[i] === 10) {
      return i + 1;
    }
  }
  return -1;
}

// testVault asks the computer's Comm Head to test its vault.
export function testVault(id: string): Promise<VaultTest> {
  return call<VaultTest>("POST", at("computers", id, "vault-test"));
}

// listWorkflows lists each workflow's newest version, without its file.
export function listWorkflows(): Promise<WorkflowVersion[]> {
  return call<WorkflowVersion[]>("GET", at("workflows"));
}

// getWorkflow reads a workflow's version n, or its newest when n is
// left out, with its file.
export function getWorkflow(id: string, n?: number): Promise<WorkflowVersion> {
  return call<WorkflowVersion>("GET", n ? at("workflows", id, "versions", n) : at("workflows", id));
}

// addWorkflow saves a new workflow's file as its version 1. recording is
// the recording whose draft it is, which then says what it was saved as;
// "" for a file from elsewhere.
export function addWorkflow(file: string, recording = ""): Promise<WorkflowVersion> {
  return call<WorkflowVersion>("POST", at("workflows"), { file, recording: recording || undefined });
}

// saveWorkflow saves file as the version after from; the Console refuses
// it when someone saved a version after from since.
export function saveWorkflow(id: string, from: number, file: string): Promise<WorkflowVersion> {
  return call<WorkflowVersion>("PUT", at("workflows", id), { from, file });
}

// Fix is a fix runs suggest to a workflow from what the agent did when it
// stepped in: the step, the newest session that suggested it and its
// event, how many runs did, the steps it adds before the step in words,
// and the values those put for every row.
export interface Fix {
  step: string;
  session: string;
  event: number;
  runs: number;
  added: string[];
  literal?: string[];
  // renamed says, for a fix that names the step's element another way, how
  // runs found it and what the fix names it by, in the Console's words;
  // absent for a fix that adds steps.
  renamed?: string;
}

// listFixes lists the fixes the workflow's runs suggest to its newest
// version, the most needed first, or those of one session.
export function listFixes(workflow: string, session?: string): Promise<Fix[]> {
  const path = at("workflows", workflow, "fixes") + (session ? `?session=${encodeURIComponent(session)}` : "");
  return call<Fix[]>("GET", path);
}

// acceptFix saves the fix event of session suggests as the version after
// from; a 409 means someone saved one meanwhile.
export function acceptFix(workflow: string, session: string, event: number, from: number): Promise<WorkflowVersion> {
  return call<WorkflowVersion>("POST", at("workflows", workflow, "fixes"), { session, event, from });
}

// listAgents lists the agent definitions' newest versions.
export function listAgents(): Promise<Agent[]> {
  return call<Agent[]>("GET", at("agents"));
}

// getAgent reads an agent definition's newest version, with its files.
export function getAgent(id: string): Promise<Agent> {
  return call<Agent>("GET", at("agents", id));
}

// addAgent saves a new agent definition from its files, run by model.
export function addAgent(model: string, harness: string, files: Record<string, string>): Promise<Agent> {
  return call<Agent>("POST", at("agents"), { model, harness, files });
}

// saveAgent saves a change to an agent definition as the version after
// from; a 409 means someone saved one meanwhile.
export function saveAgent(id: string, from: number, model: string, harness: string, files: Record<string, string>): Promise<Agent> {
  return call<Agent>("PUT", at("agents", id), { from, model, harness, files });
}

// WrittenDraft is a workflow file a model drafted from a description, and
// what the format still finds wrong with it: none for one ready to save.
// Nothing is saved, and its targets are guesses until checked on a
// computer.
export interface WrittenDraft {
  file: string;
  problems: string[];
}

// draftWorkflow has model write a first draft of a workflow for system
// from a task described in words.
export function draftWorkflow(description: string, system: string, model: string): Promise<WrittenDraft> {
  return call<WrittenDraft>("POST", at("workflows", "draft"), { description, system, model });
}

// listModels lists what each model service the Console has a key for
// offers; a 503 says it has a key for none.
export function listModels(): Promise<Offered[]> {
  return call<Offered[]>("GET", at("models"));
}

// hearSpeech turns a clip a person spoke into its words, through the
// Console's speech service; "" when nothing was said. The clip goes inside
// JSON, in base64, as every change the Console takes is JSON. With it goes
// the language this browser is set to, which the person is taken to speak.
export async function hearSpeech(clip: Blob): Promise<string> {
  const { text } = await call<{ text: string }>("POST", at("speech"), { kind: clip.type, clip: await base64Of(clip), language: navigator.language });
  return text;
}

// base64Of reads a clip's bytes as base64: the part of its data: address
// after the comma.
function base64Of(clip: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result).split(",")[1] ?? "");
    reader.onerror = () => reject(reader.error);
    reader.readAsDataURL(clip);
  });
}

// Trigger is a workflow's trigger as the Console answers it: never its
// secrets. Its calls go to call_path, signed; records counts its newest
// records by status.
export interface Trigger {
  id: string;
  workflow: string;
  name: string;
  computer: string;
  more_computers?: string[];
  agent?: string;
  callback_url: string;
  revoked: boolean;
  created_at: string;
  call_path: string;
  records?: Record<string, number>;
  // schedule is when it plays, and next_at the next of its times; none
  // for a trigger that plays its records as they come.
  schedule?: Schedule;
  next_at?: string;
}

// Schedule is when a trigger plays: at each time ("09:00"), on each day
// ("mon" to "sun"; none is every day), in an IANA time zone ("" is UTC).
export interface Schedule {
  days?: string[];
  times: string[];
  zone?: string;
}

// TriggerMade is a trigger as made or rotated, with its two secrets, which
// the Console shows this once.
export interface TriggerMade extends Trigger {
  secret: string;
  callback_secret: string;
}

// TriggerRecord is one record a trigger's call handed over: never its
// fields.
export interface TriggerRecord {
  id: string;
  status: "queued" | "running" | "done" | "failed" | "skipped" | "needs_person";
  message?: string;
  session?: string;
  row?: number;
  context?: string;
  received_at: string;
  callback_attempts: number;
  callback_error?: string;
}

// listTriggers lists a workflow's triggers, the newest first.
export function listTriggers(workflow: string): Promise<Trigger[]> {
  return call<Trigger[]>("GET", at("workflows", workflow, "triggers"));
}

// NewTrigger is what making a trigger sends; agent "" plays as recorded.
// A workflow with no rows has a schedule and no callback address.
export interface NewTrigger {
  name: string;
  computer: string;
  // more_computers are its other computers, when its records may play on
  // whichever of several is free.
  more_computers?: string[];
  agent: string;
  callback_url?: string;
  schedule?: Schedule;
}

// addTrigger makes a trigger on a workflow.
export function addTrigger(workflow: string, t: NewTrigger): Promise<TriggerMade> {
  return call<TriggerMade>("POST", at("workflows", workflow, "triggers"), t);
}

// changeTriggerComputers has a trigger play on computer, and on more when
// given, its records then going to whichever of them is free.
export function changeTriggerComputers(id: string, computer: string, more: string[]): Promise<Trigger> {
  return call<Trigger>("PUT", at("triggers", id, "computers"), { computer, more_computers: more });
}

// rotateTrigger makes a trigger's two secrets anew.
export function rotateTrigger(id: string): Promise<TriggerMade> {
  return call<TriggerMade>("POST", at("triggers", id, "rotate"));
}

// revokeTrigger ends a trigger for good.
export function revokeTrigger(id: string): Promise<Trigger> {
  return call<Trigger>("POST", at("triggers", id, "revoke"));
}

// listTriggerRecords lists a trigger's newest records, the newest first.
export function listTriggerRecords(id: string): Promise<TriggerRecord[]> {
  return call<TriggerRecord[]>("GET", at("triggers", id, "records"));
}

// listSessions lists the newest sessions, newest first, at most limit of
// them (the Console takes up to 1000): the newest of workflow alone when
// one is given, and the trials of recordings' drafts too when trials is
// true, as the Console leaves them out otherwise.
export function listSessions(limit: number, { workflow = "", trials = false } = {}): Promise<Session[]> {
  const of = (workflow ? `&workflow=${encodeURIComponent(workflow)}` : "") + (trials ? "&trials=1" : "");
  return call<Session[]>("GET", `${at("sessions")}?limit=${limit}${of}`);
}

// getSession reads one session, with its rows and their outcomes.
export function getSession(id: string): Promise<Session> {
  return call<Session>("GET", at("sessions", id));
}

// startSession starts a workflow on a computer.
export function startSession(s: StartSession): Promise<Session> {
  return call<Session>("POST", at("sessions"), s);
}

// TargetFound is how a computer's screen shows one step's target now:
// state is "one" (one element, as a step needs), "several", "none" (its
// window is open and shows no such element), "no_window", or "unknown"
// (it names a value only a play gives); text says why when it is not one.
export interface TargetFound {
  step: string;
  state: "one" | "several" | "none" | "no_window" | "unknown";
  text?: string;
}

// TargetCheck is what a target check sends: a workflow's version with the
// values and rows a session of it would be given.
export interface TargetCheck {
  workflow: string;
  version: number;
  inputs: Record<string, string>;
  rows_csv?: string;
}

// checkTargets looks for each step's target on a computer's screen as it
// is, acting on nothing.
export async function checkTargets(computer: string, check: TargetCheck): Promise<TargetFound[]> {
  const found = await call<{ steps: TargetFound[] }>("POST", at("computers", computer, "targets"), check);
  return found.steps;
}

// Steer is a way to steer a running session: "pause" (it stops before its
// next step), "resume", "step" (it plays one step and pauses again before
// the next), "skip_row" with the row it leaves (from 1),
// "message" with text, which its agent reads with its next tool's answer,
// or with a clip in its place, what a person said as sound (one channel
// of 16-bit samples, 24 000 a second, in base64), which a live agent's
// model hears itself and any other agent refuses,
// or, in a chat, "stop_task", which stops the agent's task at its next
// action and keeps the chat open.
export type Steer = { action: "pause" | "resume" | "step" | "stop_task" } | { action: "skip_row"; row: number } | { action: "message"; text: string } | { action: "message"; clip: string };

// steerSession steers a running session. A 409 says why it cannot be
// steered so: it has ended, or no agent listens.
export function steerSession(id: string, st: Steer): Promise<{ id: string; action: string }> {
  return call<{ id: string; action: string }>("POST", at("sessions", id, "steer"), st);
}

// Approval is a person's answer to an approval a session asked for: its
// id, from the approval_asked event, approve or refuse, and why, if they
// say.
export interface Approval {
  id: string;
  decision: "approve" | "refuse";
  text?: string;
}

// answerApproval sends a person's answer to an approval session id asked
// for to its computer, which goes on, or not, with the action it was
// asked about.
export function answerApproval(id: string, a: Approval): Promise<void> {
  return call<void>("POST", at("sessions", id, "answer"), a);
}

// stopSession stops a session on its computer.
export function stopSession(id: string): Promise<void> {
  return call<void>("POST", at("sessions", id, "stop"));
}

// recordChat makes what a chat's agent did a recording named name ("" to
// name it after the chat), stopped, its draft to review, try and save as
// any recording's. A 409 says the session is no chat, its agent is at a
// task, or it did nothing a step can say.
export function recordChat(session: string, name: string): Promise<Recording> {
  return call<Recording>("POST", at("sessions", session, "recording"), { name });
}

// startRecording starts a recording on a computer.
export function startRecording(r: StartRecording): Promise<Recording> {
  return call<Recording>("POST", at("recordings"), r);
}

// getRecording reads a recording: its steps so far, and its draft once
// stopped.
export function getRecording(id: string): Promise<Recording> {
  return call<Recording>("GET", at("recordings", id));
}

// recordingControl applies one of the panel's controls to a recording.
export function recordingControl(id: string, c: Control): Promise<Recording> {
  return call<Recording>("POST", at("recordings", id, "controls"), c);
}

// acceptSuggestion takes one of a stopped recording's suggestions, by its
// kind, and answers the recording with its draft made again.
export function acceptSuggestion(id: string, kind: string): Promise<Recording> {
  return call<Recording>("POST", at("recordings", id, "accept"), { kind });
}

// Reviewed is one of the review agent's suggestions for a stopped
// recording: the step's id and place among its steps, "delete" or "note",
// and why.
export interface Reviewed {
  step: string;
  at: number;
  kind: "delete" | "note";
  why: string;
}

// reviewRecording has model read a stopped recording's draft, and gives
// what it suggests: deletes and notes only.
export function reviewRecording(id: string, model: string): Promise<{ suggestions: Reviewed[] }> {
  return call<{ suggestions: Reviewed[] }>("POST", at("recordings", id, "review"), { model });
}

// Op is one change an agent asks of a recording's draft, of the few kinds
// the Console's code defines and proves from what was recorded: "delete" a
// step; "merge" steps into one that puts a value; "bind" a step's value or
// its element's name to a column; "check" what shows after a step;
// "restart" each row from the start page; or a "note". why is the agent's
// reason.
export interface Op {
  op: string;
  step?: string;
  steps?: string[] | null;
  into?: { step: string; value: string } | null;
  field?: string;
  column?: string;
  shows?: { step?: string; line?: string } | null;
  text?: string;
  why?: string;
}

// Written is an agent's change as the Console took it: made, with n, the
// number that undoes it, or not made, with skipped, the reason code could
// not prove it.
export interface Written {
  op: Op;
  n: number;
  skipped?: string;
}

// WriteAnswer is what asking an agent to improve a draft answers: the
// changes made, each with the number that undoes it, and those refused,
// each with code's reason. Its "action", the audit log's words, is not
// the page's.
export interface WriteAnswer {
  applied: Written[] | null;
  skipped: Written[] | null;
}

// writeRecording has model improve a stopped recording's draft from what
// was recorded, and answers the changes made and those refused. The
// recording is then to be read again. A 400 says it still records or has
// no draft, a 503 that the Console has no key for the model's service, a
// 502 that the service failed.
export function writeRecording(id: string, model: string): Promise<WriteAnswer> {
  return call<WriteAnswer>("POST", at("recordings", id, "write"), { model });
}

// undoWritten undoes the agent's change numbered n, and answers the
// recording as it then is.
export function undoWritten(id: string, n: number): Promise<Recording> {
  return call<Recording>("POST", at("recordings", id, "write", n, "undo"));
}

// acceptTrialFix puts what the agent did for a step in trial session, its
// agent_did event, into the recording's draft as steps before that step,
// and answers the recording as it then is, its draft to be tried again. A
// 400 says why the draft cannot take it.
export function acceptTrialFix(id: string, session: string, event: number): Promise<Recording> {
  return call<Recording>("POST", at("recordings", id, "trials", session, "accept"), { event });
}

// tryRecording plays a stopped recording's draft, as it now stands, on the
// recording's computer as a trial, and answers the session that plays it.
// A trial really does the task. A 409 says the recording still records,
// has no draft, or that its computer is busy.
export function tryRecording(id: string, t: TryRecording): Promise<Session> {
  return call<Session>("POST", at("recordings", id, "try"), t);
}

// RecordingListed is a recording as the list of them gives it: its name,
// computer, when it started and stopped, whether it stopped, how many
// steps and trials it has, whether its newest trial played the draft as it
// stands with every row done, the workflow it was saved as, "" for none,
// and the chat it was made from, absent for one a person recorded.
export interface RecordingListed {
  id: string;
  name: string;
  computer: string;
  started_at: string;
  stopped_at?: string;
  stopped: boolean;
  steps: number;
  trials: number;
  tried: boolean;
  workflow: string;
  from_chat?: string;
}

// listRecordings lists the recordings the Console keeps, newest first, at
// most limit of them.
export function listRecordings(limit: number): Promise<RecordingListed[]> {
  return call<RecordingListed[]>("GET", `${at("recordings")}?limit=${limit}`);
}

// deleteRecording removes a recording, with what the Console keeps of it;
// its trials stay, as runs do. A 409 says it still records.
export function deleteRecording(id: string): Promise<void> {
  return call<void>("DELETE", at("recordings", id));
}

// stopRecording stops a recording and answers it with its draft.
export function stopRecording(id: string): Promise<Recording> {
  return call<Recording>("POST", at("recordings", id, "stop"));
}

// followSessionEvents reads a session's events after the id after, as the
// Console streams them, calling seen with each, until the stream ends or
// signal aborts; it returns the id of the last event read. The stream is
// read through fetch, not EventSource, as only fetch can send the access
// token's header.
export async function followSessionEvents(
  id: string,
  after: number,
  seen: (e: SessionEvent) => void,
  signal: AbortSignal,
): Promise<number> {
  const res = await fetch(at("sessions", id, "events"), {
    headers: authorized({ "Last-Event-ID": String(after) }),
    signal,
  });
  if (!res.ok) {
    throw await failure(res);
  }
  if (!res.body) {
    throw new Error("the Console's event stream has no body");
  }
  const reader = res.body.pipeThrough(new TextDecoderStream()).getReader();
  let pending = "";
  for (;;) {
    const { value, done } = await reader.read();
    if (done) {
      return after;
    }
    pending += value;
    let end = pending.indexOf("\n\n");
    while (end >= 0) {
      const data = pending
        .slice(0, end)
        .split("\n")
        .filter((line) => line.startsWith("data:"))
        .map((line) => line.slice(5).trimStart())
        .join("\n");
      pending = pending.slice(end + 2);
      end = pending.indexOf("\n\n");
      if (data) {
        // a block with no data is a keepalive
        const e = JSON.parse(data) as SessionEvent;
        after = e.id;
        seen(e);
      }
    }
  }
}

// Setup is what the Setup screen shows: whether keys are entered on this
// Console, and which model services it has a key for, by connector.
export interface Setup {
  enter: boolean;
  keys: Record<string, boolean>;
}

// getSetup reads which model services the Console has a key for.
export function getSetup(): Promise<Setup> {
  return call<Setup>("GET", at("setup"));
}

// saveKey gives the Console the key a person entered for a connector. The
// Console checks it with the service before it keeps it.
export function saveKey(connector: string, key: string): Promise<Setup> {
  return call<Setup>("PUT", at("setup", "keys", connector), { key });
}

// SystemPermissions is what a computer's system lets the agent do there:
// read and press what is on screen, and take pictures of it.
export interface SystemPermissions {
  accessibility: boolean;
  screen: boolean;
}

// getPermissions reads what a computer's system lets the agent do.
export function getPermissions(computer: string): Promise<SystemPermissions> {
  return call<SystemPermissions>("GET", at("computers", computer, "permissions"));
}

// askPermission has a computer's system ask the person there for a
// permission, "accessibility" or "screen", and show where it is granted.
export function askPermission(computer: string, name: keyof SystemPermissions): Promise<SystemPermissions> {
  return call<SystemPermissions>("POST", at("computers", computer, "permissions", name));
}
