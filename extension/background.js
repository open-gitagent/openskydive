// The extension's background: the port to the desktop driver's host, the
// driver's calls answered, and the browser's windows and tabs told to it.

// HOST is the native messaging host the computer's package registers: the
// desktop driver's program, which the browser starts for this extension.
const HOST = "run.openskydive.agent";

// RETRY is how long the extension waits before starting the host again,
// after the port closed: the package not installed yet, or the driver
// restarting.
const RETRY = 5000;

let port = null;

// connect starts the host and keeps its port, starting it again when it
// closes.
function connect() {
  port = chrome.runtime.connectNative(HOST);
  port.onMessage.addListener(onMessage);
  port.onDisconnect.addListener(() => {
    port = null;
    record({ on: false }); // no driver hears a recording now
    setTimeout(connect, RETRY);
  });
}

// The browser starting, and a tab coming to the front (switched, below),
// wake the background when it sleeps, as it does with no host to hold it
// open: each start of it connects again.
chrome.runtime.onStartup.addListener(() => {});

// FILES are the extension's own files, and files reads them as they are
// on the computer now, as one text.
const FILES = ["manifest.json", "background.js", "page.js", "record.js"];
async function files() {
  const texts = await Promise.all(FILES.map((f) => fetch(chrome.runtime.getURL(f)).then((r) => r.text(), () => "")));
  return texts.join("\n");
}

// loaded is the files as they were when this background started.
const loaded = files();

// onMessage takes one message from the driver: its "driver" event, which
// says the driver is there and is answered with hello, or a call, answered
// with its result or its error, by the call's id. A driver that has just
// started may come with newer files of the extension, as an update
// installs both: when they differ from those loaded, the extension loads
// itself again, and says hello once it has. When the host says the driver
// is gone, a recording stops in every page, as no one hears it.
async function onMessage(msg) {
  if (msg.event === "driver") {
    if ((await files()) !== (await loaded)) {
      chrome.runtime.reload();
      return;
    }
    // A recording left on for a driver that is gone ends here; this
    // driver turns it on again after the hello, when it records.
    await record({ on: false });
    send({ event: "hello", ...(await hello()) });
    return;
  }
  if (msg.event === "driver_gone") {
    await record({ on: false });
    return;
  }
  const handler = calls[msg.call];
  if (!handler) {
    send({ id: msg.id, error: `no call ${msg.call}` });
    return;
  }
  try {
    send({ id: msg.id, result: await handler(msg.params ?? {}) });
  } catch (err) {
    send({ id: msg.id, error: String(err?.message ?? err) });
  }
}

// send sends msg to the driver, when the port is open.
function send(msg) {
  port?.postMessage(msg);
}

// EVERY_PAGE is the leave to read and act on every page. Chrome and Edge
// give it as the extension is installed; Firefox leaves it to the person.
const EVERY_PAGE = { origins: ["<all_urls>"] };

// A press on the extension's toolbar button asks for that leave, which a
// browser grants only from a person's own press, and tells the driver
// once it is given.
chrome.action.onClicked.addListener(async () => {
  if (await chrome.permissions.request(EVERY_PAGE)) send({ event: "hello", ...(await hello()) });
});

// hello is what the driver is told of the browser: its name, the
// extension's version, whether it may read pages, and each window's tab
// shown, by its title, which the driver matches to a window of the
// screen, and whether that window is focused, which tells two of one
// title apart; and each window's tabs, each by its id, title and address,
// so a step finds its page in a tab that is not in front. An address goes
// without its query or fragment, which may hold a session's values.
async function hello() {
  const windows = await chrome.windows.getAll({ populate: true, windowTypes: ["normal", "popup"] });
  return {
    browser: browserName(),
    version: chrome.runtime.getManifest().version,
    pages: await chrome.permissions.contains(EVERY_PAGE),
    windows: windows.map((w) => {
      const tab = w.tabs?.find((t) => t.active);
      const tabs = (w.tabs ?? []).map((t) => ({ id: t.id, title: t.title, url: cut(t.url), active: t.active }));
      return { focused: w.focused, tab: tab && { id: tab.id, title: tab.title }, tabs };
    }),
  };
}

// cut is an address without its query, fragment or user, which may hold
// a session's values; "" for none, or one that does not parse.
function cut(address) {
  try {
    const u = new URL(address);
    return u.protocol + "//" + u.host + u.pathname;
  } catch {
    return "";
  }
}

// browserName is which browser this is, by its own words in its user
// agent.
function browserName() {
  const ua = navigator.userAgent;
  if (ua.includes("Firefox/")) return "firefox";
  if (ua.includes("Edg/")) return "edge";
  return "chrome";
}

// inPage runs the page reader's call in tab with params, putting the reader
// in the page first (once a page; it keeps itself after), and gives its
// result, or throws what the page said went wrong. With put false, a page
// the reader is not in yet is left without it, and answers with nothing.
async function inPage(tab, call, params, put = true) {
  const target = { tabId: tab };
  if (put) await chrome.scripting.executeScript({ target, files: ["page.js"] });
  const [ran] = await chrome.scripting.executeScript({
    target,
    func: async (call, params) => {
      if (typeof globalThis.lyda?.isRecording !== "function") return { result: {} }; // no reader here
      try {
        return { result: await globalThis.lyda[call](params) };
      } catch (err) {
        return { error: String(err?.message ?? err) };
      }
    },
    args: [call, params],
  });
  if (!ran || ran.result === undefined) throw new Error("the page did not answer");
  if (ran.result.error) throw new Error(ran.result.error);
  return ran.result.result;
}

// RECORDER is the content script put in each page that opens while a
// recording runs: the page's reader, then what turns its recording on. It
// does not outlast the browser's run, as its recording does not.
const RECORDER = { id: "recorder", js: ["page.js", "record.js"], matches: ["<all_urls>"], runAt: "document_start", persistAcrossSessions: false };

// recordingOn says a recording runs; told is when each tab's page last
// told an action, and made when each tab was opened. led holds the tabs
// whose page has started a navigation itself, and acted those whose page
// has told an action, each since its page loaded.
let recordingOn = false;
const told = new Map();
const made = new Map();
const led = new Set();
const acted = new Set();

// LED is how long after a page's last action a tab it opens, or switches
// to, may still be what that action led to.
const LED = 1000;

// captured tells the driver one thing a person did in tab's page: the
// fields of an action alone, so nothing a page's process sends can pass
// for another message, as the answer to a call.
function captured(tab, a) {
  told.set(tab, Date.now());
  acted.add(tab);
  send({ event: "captured", tab, kind: a.kind, chain: a.chain, title: a.title, address: a.address, value: a.value, button: a.button,
    protected: a.protected, at: a.at, focus: a.focus === true, evidence: evidenceOf(a.evidence), via: Array.isArray(a.via) ? a.via : undefined,
    nth: Number.isInteger(a.nth) && a.nth > 0 ? a.nth : undefined, typed: a.typed === true || undefined,
    appended: a.appended === true || undefined });
}

// evidenceOf is an action's evidence as it goes on: the outline around
// its element and the lines of what it changed, as texts alone and no
// longer than the page's reader makes them.
function evidenceOf(e) {
  if (typeof e?.around !== "string" || !Array.isArray(e.changes)) return undefined;
  return { around: e.around.slice(0, 4000), changes: e.changes.filter((c) => typeof c === "string").slice(0, 40).map((c) => c.slice(0, 400)) };
}

// toBrowser tells the driver something a person did to the browser
// itself, outside the page shown in tab, titled title at address: a
// navigation, a new tab or a switch of tabs, with value. The page did not
// have the keyboard focus for it.
function toBrowser(tab, kind, title, address, value) {
  send({ event: "captured", tab, kind, title, address, value, at: Date.now(), focus: false });
}

// A page tells what a person did in it while a recording runs, when it
// starts a navigation itself, and when it has loaded, how it was reached.
// A new page that the page before it did not lead to was reached from
// outside it: an address typed in the browser's bar, a bookmark, or the
// browser's back and forward. That is a navigation; a reload is none. The
// page before led to it when it said it started the navigation (where the
// browser tells pages that, as Chrome and Edge do), or else when it told
// any action at all; and a page with a referrer was led to, but by back
// or forward. No clock decides it, as a page may load slowly.
chrome.runtime.onMessage.addListener((msg, sender) => {
  const tab = sender.tab?.id;
  if (tab === undefined) return;
  if (msg?.captured) captured(tab, msg.captured);
  if (msg?.led) led.add(tab);
  const l = msg?.loaded;
  if (!l) return;
  const ledTo = l.tells ? led.has(tab) : acted.has(tab);
  led.delete(tab);
  acted.delete(tab);
  if (recordingOn && (l.how === "navigate" || l.how === "back_forward") && !ledTo && (!l.referred || l.how === "back_forward")) {
    toBrowser(tab, "navigate", l.title, l.address, l.address);
  }
});

// A tab the person opens is told, as a new tab; not one a page opened as
// a press in it led to, which that press is the step of.
chrome.tabs.onCreated.addListener((tab) => {
  made.set(tab.id, Date.now());
  const led = tab.openerTabId !== undefined && Date.now() - (told.get(tab.openerTabId) ?? 0) <= LED;
  if (recordingOn && !led) toBrowser(tab.id, "new_tab", tab.title ?? "", cut(tab.pendingUrl ?? tab.url ?? ""), "");
});

// A tab the person brings to the front is told, as a switch of tabs, with
// its address, but for one just opened, whose opening was told.
chrome.tabs.onActivated.addListener(async ({ tabId }) => {
  if (!recordingOn || Date.now() - (made.get(tabId) ?? 0) < LED) return;
  const t = await chrome.tabs.get(tabId).catch(() => null);
  if (t) toBrowser(tabId, "switch_tab", t.title ?? "", cut(t.url ?? ""), cut(t.url ?? ""));
});

// PAGE_WAIT is how long one page may take to answer a call made of every
// page: a tab the browser put to sleep never answers, and must not hold up
// the others.
const PAGE_WAIT = 2000;

// inEachPage runs the page reader's call in every tab that takes a
// script, all at once, and tells the driver the actions each gives back.
// A browser's own page, a sleeping tab and one still loading do not
// answer: nothing is recorded there. The reader is put in each page only
// with put: a page it is not in has nothing to give, and turning a
// recording off, or a flush, puts it in no page the person has open.
async function inEachPage(call, params, put) {
  const tabs = await chrome.tabs.query({ discarded: false });
  await Promise.all(
    tabs.map(async (tab) => {
      try {
        const late = new Promise((_, no) => setTimeout(() => no(new Error("the page did not answer")), PAGE_WAIT));
        const got = await Promise.race([inPage(tab.id, call, params, put), late]);
        for (const a of got?.actions ?? []) captured(tab.id, a);
      } catch {
        // A page that does not answer gives nothing.
      }
    }),
  );
}

// MARKS are the marks a person makes on an element while recording, from
// the page's right-click menu, by the kind the recording captures each as.
const MARKS = { check: "Check this shows", wait: "Wait for this", only_when: "Only when this shows" };

// menu puts the marks in the right-click menu while a recording runs, and
// takes them out when it ends.
async function menu(on) {
  await chrome.contextMenus.removeAll();
  if (!on) return;
  for (const [id, title] of Object.entries(MARKS)) {
    chrome.contextMenus.create({ id, title, contexts: ["all"] });
  }
}

// mark tells the driver the mark of kind on the element last right-pressed
// in tab's page.
async function mark({ tab, kind }) {
  const got = await inPage(tab, "mark", { kind });
  for (const a of got?.actions ?? []) captured(tab, a);
  return {};
}

// A mark chosen in the right-click menu is told as the page names the
// element; a page that is gone, or takes no script, marks nothing. Nor
// does one chosen in a frame (frameId other than 0): the page's reader is
// in the top page alone, where the element last right-pressed is not the
// one under the menu. The driver's mark keys work there.
chrome.contextMenus.onClicked.addListener((info, tab) => {
  if (tab && !info.frameId && MARKS[info.menuItemId]) mark({ tab: tab.id, kind: info.menuItemId }).catch(() => {});
});

// LOAD_WAIT is how long load waits for a page to load before it answers.
const LOAD_WAIT = 10000;

// load loads the first of urls in tab, and the others in new tabs beside
// it, and answers once the first has loaded, or after LOAD_WAIT: the
// window then no longer shows the page it showed, which a run's next step
// would take for the one asked for.
async function load({ tab, urls }) {
  const loaded = new Promise((done) => {
    const timer = setTimeout(finish, LOAD_WAIT);
    function finish() {
      clearTimeout(timer);
      chrome.tabs.onUpdated.removeListener(heard);
      done();
    }
    function heard(id, change) {
      if (id === tab && change.status === "complete") finish();
    }
    chrome.tabs.onUpdated.addListener(heard);
  });
  const t = await chrome.tabs.update(tab, { url: urls[0], active: true });
  await chrome.windows.update(t.windowId, { focused: true });
  for (const [i, url] of urls.slice(1).entries()) {
    await chrome.tabs.create({ windowId: t.windowId, url, index: t.index + 1 + i, active: false });
  }
  await loaded;
  return {};
}

// record turns the recording on or off in every page open, and in each
// that opens while it runs, with its marks in the right-click menu.
async function record({ on }) {
  recordingOn = on;
  await chrome.scripting.unregisterContentScripts({ ids: [RECORDER.id] }).catch(() => {});
  if (on) await chrome.scripting.registerContentScripts([RECORDER]);
  await menu(on);
  await inEachPage("record", { on }, on);
  return {};
}

// calls are the driver's calls the extension answers, by name: the
// browser's windows, a tab's page read and acted on, and the recording.
const calls = {
  hello,
  read: ({ tab }) => inPage(tab, "read", {}),
  press: ({ tab, id }) => inPage(tab, "press", { id }),
  // focus is refused in a tab behind another: the keys sent after it go
  // to the page in front.
  focus: async ({ tab, id }) => {
    if (!(await chrome.tabs.get(tab)).active) throw new Error("the element's tab is behind another: show it with show_tab or read the window again");
    return inPage(tab, "focus", { id });
  },
  set: ({ tab, id, value }) => inPage(tab, "set", { id, value }),
  options: ({ tab, id }) => inPage(tab, "options", { id }),
  rect: ({ tab, id }) => inPage(tab, "rect", { id }),
  watch: ({ tab, id }) => inPage(tab, "watch", { id }),
  reached: ({ tab, watch }) => inPage(tab, "reached", { watch }),
  outline: ({ tab }) => inPage(tab, "outline", {}),
  record,
  // show brings a tab to the front of its window, as a click on it in the
  // tab strip does.
  show: async ({ tab }) => {
    await chrome.tabs.update(tab, { active: true });
    return {};
  },
  load,
  flush: async () => {
    await inEachPage("flush", {}, false);
    return {};
  },
  recording: ({ tab }) => inPage(tab, "isRecording", {}),
  // The menu's mark, as a call too: a browser run by a test has no menu
  // to open.
  mark,
};

connect();
