// Put in each page that opens while a recording runs, after the page's
// reader: it turns the recording on there, as the pages already open were
// told when it began, and tells the extension how the page was reached.

globalThis.lyda?.record({ on: true });

// loaded tells the extension the page has loaded, with how it was reached:
// whether it has a referrer (a link or a script of the page before leaves
// one; an address typed in the browser's bar, or a bookmark, does not)
// the browser's own word for it (navigate, reload, back_forward), and
// whether the browser tells a page of the navigations it starts itself
// (the Navigation API), as the page before this one then said.
function loaded() {
  const how = performance.getEntriesByType("navigation")[0]?.type ?? "navigate";
  const page = { title: document.title, address: location.origin + location.pathname, referred: document.referrer !== "", how, tells: "navigation" in globalThis };
  chrome.runtime.sendMessage({ loaded: page }).catch(() => {});
}

if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", loaded, { once: true });
else loaded();
