// The page's own reader, put in each page the driver reads: its elements as
// a person sees them (role, name, value, states), each with a number the
// driver acts on it by, and the actions themselves, done as the page's own
// events would do them.
//
// It runs in the extension's isolated world: the page's scripts cannot see
// or change it. It reads what the page shows, never what signs a person in.

(() => {
  // Put in once a page; the next calls find it. A page's own element with
  // the id "lyda" is no reader.
  if (typeof globalThis.lyda?.isRecording === "function") return;

  // SKIP are the elements never read: what draws nothing, and what may hold
  // what signs a person in, as a hidden input's token.
  const SKIP = new Set(["SCRIPT", "STYLE", "NOSCRIPT", "TEMPLATE", "META", "LINK", "HEAD", "SVG", "LYDA-BOX"]);

  // inside is the document of frame el (an iframe or a frame) when it is
  // the page's own site's, which the reader reads into; null for another
  // site's, which a browser keeps from it, and for any other element.
  function inside(el) {
    if (el.tagName !== "IFRAME" && el.tagName !== "FRAME") return null;
    try {
      return el.contentDocument?.documentElement ? el.contentDocument : null;
    } catch {
      return null;
    }
  }

  // skipped reports whether el is one of SKIP; a drawing's tag is in
  // small letters, as "svg".
  function skipped(el) {
    return SKIP.has(el.tagName.toUpperCase()) || ((el.tagName === "IFRAME" || el.tagName === "FRAME") && !inside(el));
  }

  // MAX is the most elements a read gives: the driver keeps fewer still.
  const MAX = 5000;

  // ids number the elements read, the same number each read while the page
  // lasts; byId finds an element by its number, unless it is gone. The
  // numbers start somewhere of the page's own, so one kept from the page
  // the tab showed before finds nothing here.
  const ids = new WeakMap();
  const byId = new Map();
  let next = Math.floor(Math.random() * 2 ** 31) * 4096;

  // idOf is element el's number, given it the first time it is read.
  function idOf(el) {
    let id = ids.get(el);
    if (id === undefined) {
      id = ++next;
      ids.set(el, id);
      byId.set(id, new WeakRef(el));
    }
    return id;
  }

  // element is the element numbered id, or an error saying it is gone.
  function element(id) {
    const el = byId.get(id)?.deref();
    if (!el || !el.isConnected) throw new Error(`element ${id} is gone from the page`);
    return el;
  }

  // secret are the fields known to hold a secret (isSecret), and those
  // that were a password's field at some time: a page that shows a
  // password in clear only changes the field's type, and what it holds is
  // a password still.
  const secret = new WeakSet();
  new MutationObserver((changes) => {
    for (const c of changes) {
      if (c.oldValue?.toLowerCase() === "password") secret.add(c.target);
    }
  }).observe(document, { subtree: true, attributes: true, attributeFilter: ["type"], attributeOldValue: true });

  // SECRET_FILL are the autocomplete words of a field the page marks for a
  // secret: a password, a one-time code, a card's number or its code. A
  // page may write them in capitals ("Current-Password").
  const SECRET_FILL = /password|one-time-code|cc-number|cc-csc/i;

  // SECRET_WORDS are the words of a field's name, id or label that say it
  // holds a secret, as in "currentPassword", "otp-code" or "API token";
  // SECRET_PAIRS the same, written as two words ("api_key").
  const SECRET_WORDS = new Set(["password", "passwd", "pwd", "passcode", "passphrase", "otp", "totp", "cvv", "cvc", "csc", "token", "secret", "apikey"]);
  const SECRET_PAIRS = new Set(["apikey", "accesskey", "privatekey"]);

  // namesSecret reports whether text, a field's name, id or label, has a
  // word of SECRET_WORDS, or two of SECRET_PAIRS in a row. Its words are
  // split at anything not a letter and before each capital, so
  // "currentPassword" is "current" and "password".
  function namesSecret(text) {
    const w = (text ?? "").replace(/([a-z])([A-Z])/g, "$1 $2").toLowerCase().split(/[^a-z]+/).filter(Boolean);
    return w.some((x, i) => SECRET_WORDS.has(x) || SECRET_PAIRS.has(x + (w[i + 1] ?? "")));
  }

  // codeBox reports whether el is one box of a code typed a character a
  // box, as a one-time code is in six: an input that takes one character,
  // whose nearest part holding at least four inputs holds no other kind.
  function codeBox(el) {
    if (el.maxLength !== 1) return false;
    for (let up = el.parentElement, i = 0; up && i < 3; up = up.parentElement, i++) {
      const fields = up.querySelectorAll("input:not([type=hidden])");
      if (fields.length >= 4) return [...fields].every((f) => f.maxLength === 1);
    }
    return false;
  }

  // UNTYPED are the types of input no one types in.
  const UNTYPED = ["checkbox", "radio", "button", "submit", "reset", "image", "file", "hidden", "range", "color"];

  // isSecret reports whether el holds a secret, whose value is never read:
  // a password's field, one that was, one the page marks to be filled with
  // a secret (SECRET_FILL), one whose name, id or label says it holds one,
  // one the page's style masks as a password's, and a box of a code typed
  // a character a box. Once a secret, always one.
  function isSecret(el) {
    if (el.tagName !== "INPUT" && el.tagName !== "TEXTAREA") return false;
    if (secret.has(el)) return true;
    if (UNTYPED.includes(el.type)) return false; // a button or a box to tick holds no secret
    const masks = getComputedStyle(el).getPropertyValue("-webkit-text-security");
    if (el.type === "password" || SECRET_FILL.test(el.getAttribute("autocomplete") ?? "") ||
      namesSecret(el.name) || namesSecret(el.id) || namesSecret(name(el, role(el))) ||
      (masks !== "" && masks !== "none") || codeBox(el)) {
      secret.add(el);
    }
    return secret.has(el);
  }

  // looksSecret reports whether text holds what signs a person or a
  // program in, in one of the shapes of TOKENS: such a value is told as
  // protected, never sent.
  function looksSecret(text) {
    return TOKENS.some((re) => (text ?? "").search(re) >= 0);
  }

  // INPUT_ROLES are an input's role by its type. A field for a file is a
  // button, as accessibility names it: pressed, it opens the system's
  // chooser, and no one types in it.
  const INPUT_ROLES = {
    checkbox: "checkbox", radio: "radio", button: "button", submit: "button", reset: "button", image: "button", file: "button",
    range: "slider", number: "spinbutton", search: "searchbox",
  };

  // TAG_ROLES are the roles elements have by their tag alone.
  const TAG_ROLES = {
    BUTTON: "button", TEXTAREA: "textbox", OPTION: "option", H1: "heading", H2: "heading", H3: "heading",
    H4: "heading", H5: "heading", H6: "heading", TABLE: "table", TR: "row", TD: "cell", TH: "columnheader",
    UL: "list", OL: "list", LI: "listitem", DIALOG: "dialog", FIELDSET: "group", NAV: "navigation", MAIN: "main",
  };

  // role is element el's role, as a screen reader names it: its own role
  // attribute, else the one its tag and type give, else "".
  function role(el) {
    const own = el.getAttribute("role")?.trim().split(/\s+/)[0];
    if (own && own !== "presentation" && own !== "none") return own;
    const tag = el.tagName;
    if (tag === "INPUT") {
      const type = (el.getAttribute("type") || "text").toLowerCase();
      // A box that suggests as one types, as a docs site's search, is a
      // combo box: a value is typed in it and one of its suggestions taken.
      if ((type === "text" || type === "search") && ["list", "both"].includes(el.getAttribute("aria-autocomplete"))) return "combobox";
      return INPUT_ROLES[type] ?? "textbox";
    }
    if (tag === "SELECT") return el.multiple || el.size > 1 ? "listbox" : "combobox";
    if (inside(el)) return "frame";
    if (tag === "A") return el.hasAttribute("href") ? "link" : "";
    // A section's summary, which a press opens and closes it by, is a
    // button, as accessibility names it.
    if (tag === "SUMMARY") return el.parentElement?.tagName === "DETAILS" && el.parentElement.querySelector(":scope > summary") === el ? "button" : "";
    if (tag === "IMG") return el.getAttribute("alt") ? "image" : "";
    // A labelled section or form is a group, as accessibility names it.
    if (tag === "SECTION" || tag === "FORM") return el.hasAttribute("aria-label") || el.hasAttribute("aria-labelledby") ? "group" : "";
    if (el.isContentEditable && !el.parentElement?.isContentEditable) return "textbox";
    if (TAG_ROLES[tag]) return TAG_ROLES[tag];
    // A part of the page given a label of its own is a group, as
    // accessibility names it.
    return el.hasAttribute("aria-label") || el.hasAttribute("aria-labelledby") ? "group" : "";
  }

  // CARD_PARTS are the roles of what a person presses in a card: its
  // buttons, its links, its boxes to tick.
  const CARD_PARTS = new Set(["button", "link", "checkbox", "radio", "switch", "menuitem"]);

  // HOLDS_ROWS are what a card never holds: rows of its own, a list, a
  // table or a grid, as a page's section around a whole data grid, alike
  // to the section around the next.
  const HOLDS_ROWS = 'table, ul, ol, [role="row"], [role="list"], [role="listitem"], [role="grid"], [role="table"], [role="treeitem"], [role="tree"]';

  // cards holds, for the moment a read takes, each element around plain
  // cards and the cards in it; it is let go once the read is done.
  let cards = null;

  // card reports whether el is a card among cards alike: an element with
  // no role, as a plain div, one of two or more children of its parent of
  // the same tag and class, none of which holds rows (HOLDS_ROWS), that
  // holds something to press (a button, a link) of the same role and name
  // as one in another of them, as six products' "Add to cart". It reads as
  // a list's item, its texts telling it from the others, as a table's row
  // does: a step on its "Add to cart" names the card by the title it shows.
  function card(el) {
    const up = el.parentElement;
    if (!up || !el.getAttribute("class")) return false;
    if (!cards) {
      cards = new WeakMap();
      setTimeout(() => {
        cards = null;
      });
    }
    let held = cards.get(up);
    if (!held) {
      held = new Set();
      cards.set(up, held);
      const groups = new Map();
      for (const c of up.children) {
        const key = `${c.tagName} ${c.getAttribute("class") ?? ""}`;
        if (c.getAttribute("class") && !groups.has(key)) groups.set(key, []);
        groups.get(key)?.push(c);
      }
      for (const group of groups.values()) {
        if (group.length < 2 || group.length > 500 || group.some((c) => c.querySelector(HOLDS_ROWS))) continue;
        const parts = group.map((c) => new Set([...c.querySelectorAll("*")].filter((e) => CARD_PARTS.has(role(e))).map((e) => `${role(e)} ${name(e, role(e))}`)));
        group.forEach((c, i) => {
          if (!role(c) && [...parts[i]].some((p) => parts.some((other, j) => j !== i && other.has(p)))) held.add(c);
        });
      }
    }
    return held.has(el);
  }

  // roleIn is el's role as a read and a step's chain give it: its own, or
  // a list's item for a card among cards alike.
  function roleIn(el) {
    return role(el) || (card(el) ? "listitem" : "");
  }

  // words is a text with its spaces run together, trimmed.
  function words(text) {
    return (text ?? "").replace(/\s+/g, " ").trim();
  }

  // shown is the text an element shows, without what fields inside it
  // hold, with the words its style puts before and after its own, and,
  // for each part with words standing for it (alternative), those words.
  // A slot of a shadow root shows what the page puts in it, else its own.
  function shown(el) {
    let out = generated(el, "::before") + " ";
    for (const n of el.tagName === "SLOT" ? el.assignedNodes({ flatten: true }) : el.childNodes) {
      if (n.nodeType === Node.TEXT_NODE) out += n.textContent + " ";
      else if (n.nodeType === Node.ELEMENT_NODE && !["INPUT", "SELECT", "TEXTAREA"].includes(n.tagName) && visible(n)) {
        out += (alternative(n) ?? (skipped(n) ? "" : shown(n))) + " ";
      }
    }
    return words(out + generated(el, "::after"));
  }

  // alternative is the words that stand for element el for a person who
  // cannot see it, which accessibility names the element around it by in
  // place of what el shows: its aria-label, a picture's alt, a drawing's
  // title; null for none.
  function alternative(el) {
    const label = words(el.getAttribute("aria-label"));
    if (label) return label;
    if (el.tagName === "IMG") return words(el.getAttribute("alt"));
    if (el.tagName === "svg") return words(el.querySelector(":scope > title")?.textContent);
    return null;
  }

  // ICON_GLYPHS are the characters set aside for a font's own use, where
  // an icon font draws its icons: they are no words.
  const ICON_GLYPHS = /[\uE000-\uF8FF\u{F0000}-\u{FFFFD}\u{100000}-\u{10FFFD}]/gu;

  // generated is the words element el's style puts before or after its
  // own (pseudo, "::before" or "::after"), which accessibility reads as
  // part of them, as an icon button's only words: the quoted parts of
  // its content, without an icon font's glyphs; "" for none, and for
  // words the style hides, as a tab's copy of its words kept only for the
  // room they take in bold.
  function generated(el, pseudo) {
    const style = getComputedStyle(el, pseudo);
    const content = style.content;
    if (!content.startsWith('"') || style.visibility !== "visible" || style.display === "none") return ""; // none, or an image or a counter
    return [...content.matchAll(/"((?:\\.|[^"\\])*)"/g)].map((m) => m[1].replace(/\\(.)/g, "$1")).join("").replace(ICON_GLYPHS, "");
  }

  // labelOf is the text of the label a field has: its label[for], or the
  // label it sits in.
  function labelOf(el) {
    if (el.id) {
      const l = el.getRootNode().querySelector?.(`label[for="${CSS.escape(el.id)}"]`);
      if (l) return shown(l);
    }
    const l = el.closest("label");
    return l ? shown(l) : "";
  }

  // name is element el's name, as a screen reader names it: what its
  // aria-labelledby points at, its aria-label, its label, its alt, the text
  // it shows for one whose name is its text, its title or placeholder.
  function name(el, r) {
    const by = el.getAttribute("aria-labelledby");
    if (by) {
      const root = el.getRootNode();
      const text = by.split(/\s+/).map((id) => root.getElementById?.(id) ?? document.getElementById(id)).filter(Boolean).map(shown).join(" ");
      if (words(text)) return words(text);
    }
    const aria = words(el.getAttribute("aria-label"));
    if (aria) return aria;
    const tag = el.tagName;
    if (["INPUT", "SELECT", "TEXTAREA"].includes(tag) || el.isContentEditable) {
      const type = el.getAttribute("type")?.toLowerCase();
      if (tag === "INPUT" && ["button", "submit", "reset"].includes(type)) return words(el.value) || words(el.getAttribute("title"));
      if (tag === "INPUT" && type === "image") return words(el.getAttribute("alt")) || words(el.getAttribute("title"));
      return labelOf(el) || words(el.getAttribute("title")) || words(el.getAttribute("placeholder"));
    }
    if (tag === "IMG") return words(el.getAttribute("alt"));
    if (tag === "FIELDSET") return shown(el.querySelector("legend") ?? document.createElement("i"));
    if (["button", "link", "tab", "option", "menuitem", "radio", "checkbox", "heading", "cell", "gridcell", "columnheader", "rowheader", "listitem", "treeitem", "switch"].includes(r)) {
      return shown(el) || words(el.getAttribute("title"));
    }
    if (tag === "TABLE") return shown(el.querySelector("caption") ?? document.createElement("i")) || words(el.getAttribute("title"));
    if (tag === "DIALOG" || r === "dialog" || r === "group" || r === "region") {
      const head = el.querySelector("h1, h2, h3, h4, h5, h6, legend");
      if (!el.hasAttribute("title") && head && tag === "DIALOG") return shown(head);
    }
    return words(el.getAttribute("title"));
  }

  // visible reports whether element el takes up any of the page, and is
  // not hidden from a person.
  function visible(el) {
    return !hides(el) && getComputedStyle(el).visibility === "visible";
  }

  // hides reports whether el hides all it holds from a person: it is not
  // laid out (display: none, or inside content-visibility: hidden), or is
  // hidden from accessibility (aria-hidden). A wrapper that lays out no
  // box of its own (display: contents), as an app's root often is, hides
  // nothing: checkVisibility says no for it, yet what is in it shows. Nor
  // does an element only made invisible (visibility: hidden): what is in
  // it may be made visible again, as a toolbar's menu button alone. What
  // is in either is judged on its own.
  function hides(el) {
    const wrapper = getComputedStyle(el).display === "contents";
    if (!wrapper && el.checkVisibility && !el.checkVisibility({ checkOpacity: false })) return true;
    return el.getAttribute("aria-hidden") === "true";
  }

  // value is what a field holds; "" for a password or a one-time code,
  // whose value is never read, and for an element that holds none.
  function value(el, r) {
    const tag = el.tagName;
    if (tag === "INPUT") {
      const type = (el.getAttribute("type") || "text").toLowerCase();
      if (isSecret(el) || ["checkbox", "radio", "button", "submit", "reset", "image", "file"].includes(type)) return "";
      return el.value;
    }
    if (tag === "TEXTAREA") return isSecret(el) ? "" : el.value;
    if (tag === "SELECT") return [...el.selectedOptions].map((o) => words(o.text)).join(", ");
    if (el.isContentEditable && r === "textbox") return editorText(el);
    if (r === "group" && sectioned(el)) return sectionsValue(el);
    // A progress bar's, as accessibility gives it: how far its task has
    // come, a number, else the words the page gives for it.
    if (r === "progressbar" || r === "meter") return el.getAttribute("aria-valuenow") ?? words(el.getAttribute("aria-valuetext"));
    return "";
  }

  // editorText is what a rich editor el holds, a paragraph a line: its
  // text, with a line break for each <br> and between blocks (paragraphs,
  // a list's items), no-break spaces as spaces, and none of the invisible
  // marks an editor puts between words. A line break at its very end is
  // the editor's own, and no text.
  function editorText(el) {
    let out = "";
    const walk = (n) => {
      for (const c of n.childNodes) {
        if (c.nodeType === Node.TEXT_NODE) {
          out += c.textContent;
        } else if (c.nodeType === Node.ELEMENT_NODE && !skipped(c)) {
          if (c.tagName === "BR") {
            out += "\n";
            continue;
          }
          const block = !getComputedStyle(c).display.startsWith("inline");
          if (block && out && !out.endsWith("\n")) out += "\n";
          walk(c);
          if (block && out && !out.endsWith("\n")) out += "\n";
        }
      }
    };
    walk(el);
    return out.replace(/\u00a0/g, " ").replace(/\p{Cf}/gu, "").replace(/\n+$/, "");
  }

  // sectioned reports whether el is a field drawn as sections: a group of
  // two or more spin buttons, as a design system's date field draws month,
  // day and year, each typed in by its own keys. The group is the field,
  // its value the whole date.
  function sectioned(el) {
    return el.getAttribute("role") === "group" && el.querySelectorAll('[role="spinbutton"]').length >= 2;
  }

  // sectionsOf is the field of sections el, a spin button, is one section
  // of: the nearest group around it within four steps that is sectioned;
  // null for none.
  function sectionsOf(el) {
    if (role(el) !== "spinbutton") return null;
    for (let up = above(el), i = 0; up && i < 4; up = above(up), i++) {
      if (sectioned(up)) return up;
    }
    return null;
  }

  // sectionsValue is what a field of sections holds: its sections' words
  // and what stands between each and the next ("08/15/1995"), without
  // the invisible marks a page sets around each, nor the field's label or
  // buttons around them; "" while no section has a value of its own
  // (aria-valuenow), as when each shows its hint ("MM").
  function sectionsValue(el) {
    const parts = [...el.querySelectorAll('[role="spinbutton"]')];
    if (!parts.some((p) => p.hasAttribute("aria-valuenow"))) return "";
    let out = "";
    parts.forEach((p, i) => {
      out += p.textContent;
      if (!parts[i + 1]) return;
      const between = el.ownerDocument.createRange();
      between.setStartAfter(p);
      between.setEndBefore(parts[i + 1]);
      out += between.toString();
    });
    return words(out.replace(/\p{Cf}/gu, ""));
  }

  // states are the words that say how element el is now.
  function states(el, r) {
    const out = [];
    const add = (s) => out.push(s);
    if (el.disabled || el.getAttribute("aria-disabled") === "true") add("disabled");
    if (el.checked || el.getAttribute("aria-checked") === "true") add("checked");
    if (el.selected || el.getAttribute("aria-selected") === "true") add("selected");
    const exp = el.getAttribute("aria-expanded") ?? (el.tagName === "SUMMARY" && r === "button" ? String(el.parentElement.open) : null);
    if (exp === "true") add("expanded");
    if (exp === "false") add("collapsed");
    if (document.activeElement === el) add("focused");
    if (isSecret(el)) add("protected");
    if ((["textbox", "searchbox", "spinbutton"].includes(r) || (r === "combobox" && el.tagName === "INPUT") || (r === "group" && sectioned(el))) && !el.readOnly && !el.disabled) add("editable");
    if (el.required || el.getAttribute("aria-required") === "true") add("required");
    if (el.getAttribute("aria-busy") === "true") add("busy");
    if (["row", "listitem", "treeitem", "option"].includes(r) && offscreen(el)) add("offscreen");
    return out;
  }

  // offscreen reports whether el lies wholly outside the view of the part
  // of the page that scrolls it, as a list's row a virtualized list keeps
  // in the page a little past its view: a person does not see it there.
  function offscreen(el) {
    const b = el.getBoundingClientRect();
    if (!b.width && !b.height) return false;
    for (let up = el.parentElement; up && up !== document.body && up !== document.documentElement; up = up.parentElement) {
      if (!["auto", "scroll"].includes(getComputedStyle(up).overflowY) || up.scrollHeight <= up.clientHeight) continue;
      const v = up.getBoundingClientRect();
      return b.bottom <= v.top || b.top >= v.bottom;
    }
    return false;
  }

  // FIELDS are the roles of elements a person types in or chooses in;
  // ACTED are those a press acts on.
  const FIELDS = new Set(["textbox", "searchbox", "spinbutton", "combobox", "listbox"]);
  const ACTED = new Set(["button", "link", "checkbox", "radio", "tab", "menuitem", "menuitemcheckbox", "menuitemradio",
    "option", "switch", "treeitem", "cell", "gridcell", "columnheader", "rowheader", "listitem", "slider"]);

  // pressable reports whether a press is what acting on el means: all a
  // recording tells a press on can be pressed when it plays.
  function pressable(el, r) {
    return ACTED.has(r) || el.hasAttribute("onclick") || hovered(el);
  }

  // HOVERS_FOR is how long the page's hover rules are kept before they are
  // read again from its style sheets.
  const HOVERS_FOR = 2000;
  let hoverRules = { at: 0, selector: "" };

  // hoverSelector is the elements the page's own style sheets change under
  // the pointer, as one selector: ".card" of ".card:hover .reveal", the
  // part before each :hover, each one a selector the page takes. A style
  // sheet from another site, which the browser keeps unread, gives none;
  // "" for none at all.
  function hoverSelector() {
    if (Date.now() - hoverRules.at < HOVERS_FOR) return hoverRules.selector;
    const out = new Set();
    const walk = (rules) => {
      for (const rule of rules) {
        if (rule.cssRules) walk(rule.cssRules);
        for (const base of hoverBases(rule.selectorText ?? "")) {
          if (out.size < 300 && takesSelector(base)) out.add(base);
        }
      }
    };
    for (const sheet of document.styleSheets) {
      try {
        walk(sheet.cssRules);
      } catch {
        // Another site's style sheet: the browser keeps its rules unread.
      }
    }
    hoverRules = { at: Date.now(), selector: [...out].join(", ") };
    return hoverRules.selector;
  }

  // hoverBases are the parts of selector, a style rule's, that name what
  // changes under the pointer: each compound selector with :hover, without
  // its pseudo-classes, as ".card" of ".card:hover .reveal". The selector
  // is read as CSS reads it: an escaped character is part of a name, as
  // the colon of ".hover\:underline" or a code in hex with the space
  // ending it ("\31 0"), and brackets and parentheses are read whole, so
  // a name never ends halfway through one, which would spoil the list
  // the bases are joined into.
  function hoverBases(selector) {
    const out = [];
    let base = "";
    let hover = false;
    const end = () => {
      if (hover && base && base !== "*") out.push(base);
      base = "";
      hover = false;
    };
    for (let i = 0; i < selector.length; ) {
      const c = selector[i];
      if (c === "\\") {
        const hex = /^[0-9a-f]{1,6}\s?/i.exec(selector.slice(i + 1));
        const to = i + 1 + (hex ? hex[0].length : 1);
        base += selector.slice(i, to);
        i = to;
      } else if (c === "[") {
        const to = groupEnd(selector, i);
        base += selector.slice(i, to);
        i = to;
      } else if (c === ":") {
        const pseudo = /^::?([\w-]*)/.exec(selector.slice(i));
        if (pseudo[0].toLowerCase() === ":hover") hover = true;
        i += pseudo[0].length;
        if (selector[i] === "(") i = groupEnd(selector, i);
      } else if (/[\s>+~,]/.test(c)) {
        end();
        i++;
      } else {
        base += c;
        i++;
      }
    }
    end();
    return out;
  }

  // groupEnd is the place just past the bracket or parenthesis that
  // closes the one at text[at], past escapes, quotes and those inside it;
  // the text's end when none does.
  function groupEnd(text, at) {
    let depth = 0;
    let quote = "";
    for (let i = at; i < text.length; i++) {
      const c = text[i];
      if (c === "\\") i++;
      else if (quote) {
        if (c === quote) quote = "";
      } else if (c === '"' || c === "'") quote = c;
      else if (c === "[" || c === "(") depth++;
      else if ((c === "]" || c === ")") && --depth === 0) return i + 1;
    }
    return text.length;
  }

  // takesSelector reports whether the page takes sel as a selector.
  function takesSelector(sel) {
    try {
      document.querySelector(sel);
      return true;
    } catch {
      return false;
    }
  }

  // hovered reports whether element el is one the page changes under the
  // pointer, by a :hover rule of its style sheets naming it, or naming
  // the element around it when that one is no element a read gives, as a
  // card's image inside a ".figure:hover": a run points at it to show what
  // the hover shows, so a read gives it a number.
  function hovered(el) {
    const sel = hoverSelector();
    if (!sel) return false;
    const match = (e) => e.matches(sel);
    if (match(el)) return true;
    const up = el.parentElement;
    return !!up && up !== document.body && !role(up) && !takes(up) && match(up);
  }

  // HTML is the namespace of HTML's elements, as against a drawing's.
  const HTML = "http://www.w3.org/1999/xhtml";

  // shadowOf is el's shadow root, open or closed, or null for none. A
  // closed one, which a custom element keeps from the page's other
  // scripts, an extension may still read: Chrome and Edge give it through
  // chrome.dom, Firefox as the element's openOrClosedShadowRoot.
  function shadowOf(el) {
    if (el.namespaceURI !== HTML) return null; // only an HTML element has a shadow root, and chrome.dom takes no other
    return el.shadowRoot ?? globalThis.chrome?.dom?.openOrClosedShadowRoot?.(el) ?? el.openOrClosedShadowRoot ?? null;
  }

  // above is the element el sits in, out of a shadow root too, and out of
  // a frame of the page's own site, to the frame.
  function above(el) {
    return el.parentElement ?? el.getRootNode()?.host ?? (el.ownerDocument !== document ? el.ownerDocument.defaultView?.frameElement : null) ?? null;
  }

  // takes reports whether el itself takes a press, though it has no role
  // that says so: a click handler or a tab stop of its own, a label that
  // acts for a control (as a styled box's, the only part of it that
  // shows), or the pointer's hand over it where the element around it has
  // none. A part of a custom element a person acts on takes none of its
  // own: its host does (partOfActed).
  function takes(el) {
    if (partOfActed(el)) return false;
    if (el.hasAttribute("onclick") || el.tabIndex >= 0 && el.hasAttribute("tabindex")) return true;
    if (el.tagName === "LABEL" && el.control) return true;
    if (getComputedStyle(el).cursor !== "pointer") return false;
    const up = above(el);
    return !up || getComputedStyle(up).cursor !== "pointer";
  }

  // partOfActed reports whether el is a part of the shadow root of a
  // custom element a person acts on, one with a role such as an option or
  // a button, as a select's option drawn by its own shadow root: a press
  // on the part is a press on that element, which a step names by its role
  // and name, as a native option.
  function partOfActed(el) {
    const host = el.getRootNode()?.host;
    return !!host && ACTED.has(role(host));
  }

  // wordsNode is element el with no role, which takes a press, as a read
  // gives it: as its words n, with a number to press it by, and its HTML
  // id.
  function wordsNode(el, n) {
    const node = { i: idOf(el), r: "text", n, p: true };
    if (el.id) node.d = el.id;
    return node;
  }

  // wordsOf names an element with no role: the words it shows itself,
  // else those inside it, else its title, as an icon's; "" for none.
  function wordsOf(el) {
    const own = words([...el.childNodes].filter((n) => n.nodeType === Node.TEXT_NODE).map((n) => n.textContent).join(" "));
    return (own || shown(el) || words(el.getAttribute("title"))).slice(0, 200);
  }

  // labelWords are the words of a field's label, as other than its name
  // they are another way to find it: its label[for] or the label it sits
  // in, else what its aria-labelledby points at; "" for none.
  function labelWords(el) {
    if (!["INPUT", "SELECT", "TEXTAREA"].includes(el.tagName) && !el.isContentEditable) return "";
    const own = labelOf(el);
    if (own) return own;
    const root = el.getRootNode();
    return words((el.getAttribute("aria-labelledby") ?? "").split(/\s+/).filter(Boolean)
      .map((id) => root.getElementById?.(id) ?? document.getElementById(id)).filter(Boolean).map(shown).join(" "));
  }

  // described is element el of role r as a read gives it, with no
  // children: its number, role, name, value, states and HTML id, whether a
  // press acts on it and whether a value is put in it, and, for a field,
  // its label's words (l) and the hint it shows empty (h), each cut at
  // 200 characters.
  function described(el, r) {
    const node = { i: idOf(el), r, n: name(el, r) };
    const v = value(el, r);
    if (v) node.v = v;
    const s = states(el, r);
    if (s.length) node.s = s;
    if (el.id) node.d = el.id;
    if (pressable(el, r)) node.p = true;
    if (node.s?.includes("editable") || r === "combobox" || r === "listbox") node.e = true;
    const l = labelWords(el).slice(0, 200);
    if (l) node.l = l;
    const h = words(el.getAttribute("placeholder")).slice(0, 200);
    if (h) node.h = h;
    // A frame's value is its page's title, which tells it from the same
    // frame read through accessibility.
    if (r === "frame") node.v = words(inside(el)?.title ?? "");
    return node;
  }

  // read gives the page as a tree of the elements a person sees: those
  // with a role, and the texts between them; an element with neither has
  // its children lifted to its place. Open shadow roots are read as their
  // host's children.
  function read() {
    const root = [];
    tree(document.body ?? document.documentElement, root, { count: 0 });
    return { title: document.title, address: location.origin + location.pathname, elements: root, width: innerWidth, height: innerHeight };
  }

  // tree reads element el and what is in it into out, as read gives a
  // page; budget.count is how many elements were read so far.
  //
  // Past MAX, only what shows in the view is read, so a page longer than
  // a read still gives what a person sees: a dialog or a menu the page
  // put at the end of its body, over the page, as apps do, comes after
  // all the rest. An element that does not show, but may hold what does
  // (hides), is read for what it holds alone.
  function tree(el, out, budget) {
    const walk = (el, out) => {
      if (skipped(el) || hides(el)) return;
      if (el.tagName === "INPUT" && el.type === "hidden") return;
      const own = visible(el);
      let shows; // whether el is in the view, asked once a read is full
      const kept = () => own && (budget.count < MAX || (shows ??= inView(el)));
      const r = kept() ? roleIn(el) : "";
      let into = out;
      // An element with no role that takes a press is read as its words,
      // with a number to press it by; its own words are then not read
      // again.
      const pressed = !r && kept() && takes(el) ? wordsOf(el) : "";
      if (pressed) {
        budget.count++;
        out.push(wordsNode(el, pressed));
      } else if (!r && kept() && takes(el)) {
        // One with no words at all, as an icon or a tree's toggle, is a
        // nameless button, told from its look-alikes by where it sits.
        budget.count++;
        out.push(bareNode(el));
      }
      if (r) {
        budget.count++;
        const node = described(el, r);
        node.k = [];
        out.push(node);
        into = node.k;
      }
      const ownText = !pressed && (!r || !namedByText(r)); // a text an element is named by is not read again
      // A frame of the page's own site is read into: its page is the
      // frame's children.
      const doc = inside(el);
      const kids = doc ? [doc.body ?? doc.documentElement] : [...el.childNodes, ...(shadowOf(el)?.childNodes ?? [])];
      for (const c of kids) {
        if (c.nodeType === Node.TEXT_NODE) {
          const t = words(c.textContent);
          if (t && ownText && kept()) {
            budget.count++;
            into.push({ r: "text", n: t });
          }
        } else if (c.nodeType === Node.ELEMENT_NODE) {
          walk(c, into);
        }
      }
      if (r && !into.length) delete out[out.length - 1].k;
    };
    walk(el, out);
  }

  // inView reports whether element el shows, in part at least, in the
  // view of the page it is in. One that lays out no box of its own, as an
  // inline link around a picture placed elsewhere, shows where what it
  // holds does.
  function inView(el) {
    const b = el.getBoundingClientRect();
    if (!b.width || !b.height) return [...el.children].some(inView);
    const view = el.ownerDocument.defaultView;
    return b.bottom > 0 && b.right > 0 && b.top < view.innerHeight && b.left < view.innerWidth;
  }

  // namedByText reports whether an element of role r is named by the text
  // it shows, which then is not read again as texts of its own.
  function namedByText(r) {
    return ["button", "link", "tab", "option", "menuitem", "heading", "cell", "gridcell", "columnheader", "rowheader", "listitem", "switch", "treeitem", "radio", "checkbox"].includes(r);
  }

  // into scrolls element el into view, when it is out of it.
  function into(el) {
    const b = el.getBoundingClientRect();
    if (b.top < 0 || b.left < 0 || b.bottom > innerHeight || b.right > innerWidth) {
      el.scrollIntoView({ block: "center", inline: "center", behavior: "instant" });
    }
  }

  // press presses the element numbered id, scrolled into view first, as the
  // page's own click.
  function press({ id }) {
    const el = element(id);
    if (el.disabled) throw new Error("the element is disabled");
    into(el);
    el.click();
    return {};
  }

  // FOCUS_WAIT is how long focus waits for the page to have the keyboard
  // focus: the system hands it to the page a moment after its window
  // comes to the front.
  const FOCUS_WAIT = 500;

  // focus gives the element numbered id the keyboard focus. A rich
  // editor that has not the focus gets the caret at the end of its text,
  // as a press below its last line puts it, so what is typed next is added
  // there; one that has it keeps its caret where it is, as after a key
  // that bolds what is typed next.
  //
  // The keys sent after it are the system's, which go to the page that
  // has the focus. A page without it, as one in a tab behind, is refused,
  // so those keys do not reach another page.
  async function focus({ id }) {
    const el = element(id);
    into(el);
    const doc = el.ownerDocument;
    const caret = doc.getSelection();
    const editor = el.isContentEditable && role(el) === "textbox" && !(doc.hasFocus() && el.contains(doc.activeElement) && el.contains(caret.anchorNode));
    el.focus();
    if (editor) {
      caret.selectAllChildren(el);
      caret.collapseToEnd();
    }
    for (const until = Date.now() + FOCUS_WAIT; !doc.hasFocus() && Date.now() < until; ) {
      await new Promise((done) => setTimeout(done, 25));
    }
    if (!doc.hasFocus()) throw new Error("the page does not have the keyboard focus: bring its tab and window to the front");
    return {};
  }

  // set puts text in the element numbered id: a dropdown's option by its
  // words, a field's value through its own setter, so a page's framework
  // hears it as typing, then its input and change events. A field of
  // sections is refused: only keys typed in each section fill it.
  function set({ id, value: text }) {
    const el = element(id);
    if (sectioned(el)) throw new Error("a field of sections is typed a section at a time: type in each of its spin buttons");
    into(el);
    el.focus();
    if (el.tagName === "SELECT") {
      const o = [...el.options].find((o) => words(o.text) === words(text) || o.value === text);
      if (!o) throw new Error(`no option ${JSON.stringify(text)}; its options: ${[...el.options].map((o) => JSON.stringify(words(o.text))).join(", ")}`);
      el.value = o.value;
    } else if (el.isContentEditable) {
      // In the element's own document, which a frame's is not this one.
      const doc = el.ownerDocument;
      doc.getSelection().selectAllChildren(el);
      doc.execCommand("insertText", false, text);
      return {};
    } else {
      const proto = el.tagName === "TEXTAREA" ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
      Object.getOwnPropertyDescriptor(proto, "value").set.call(el, text);
    }
    el.dispatchEvent(new Event("input", { bubbles: true }));
    el.dispatchEvent(new Event("change", { bubbles: true }));
    return {};
  }

  // options are a dropdown's options, by their words.
  function options({ id }) {
    const el = element(id);
    if (el.tagName !== "SELECT") throw new Error("not a list of options");
    return { options: [...el.options].map((o) => words(o.text)) };
  }

  // rect is where the element numbered id is in the page's view, scrolled
  // into it first, as the pointer can only press what shows, and how large
  // the view is, both in the page's own pixels.
  function rect({ id }) {
    const el = element(id);
    into(el);
    const b = el.getBoundingClientRect();
    let x = b.x;
    let y = b.y;
    // In a frame, its place is in the frame's view: the frames around it
    // put it in the page's.
    for (let w = el.ownerDocument.defaultView; w && w !== window && w.frameElement; w = w.parent) {
      const f = w.frameElement;
      const at = f.getBoundingClientRect();
      x += at.x + f.clientLeft;
      y += at.y + f.clientTop;
    }
    return { x, y, w: b.width, h: b.height, width: innerWidth, height: innerHeight };
  }

  // OUTLINE_MAX is the most characters an outline holds.
  const OUTLINE_MAX = 60000;

  // KEEP are the attributes an outline shows: what tells an element apart
  // and says what it does; never a style, a script or a data attribute.
  const KEEP = ["id", "name", "type", "role", "for", "href", "alt", "title", "placeholder", "value", "aria-label",
    "aria-labelledby", "aria-describedby", "aria-expanded", "aria-checked", "aria-selected", "aria-disabled",
    "aria-haspopup", "aria-controls", "aria-busy", "aria-valuenow", "disabled", "checked", "selected", "readonly", "required", "multiple", "class"];

  // OWN are the tags an outline always shows, attributes or none.
  const OWN = new Set(["FORM", "LABEL", "INPUT", "SELECT", "OPTION", "TEXTAREA", "BUTTON", "A", "TABLE", "THEAD", "TBODY",
    "TR", "TD", "TH", "UL", "OL", "LI", "H1", "H2", "H3", "H4", "H5", "H6", "DIALOG", "FIELDSET", "LEGEND", "IMG", "NAV", "MAIN"]);

  // TOKENS are the shapes of what signs a person or a program in: a JSON
  // web token, a token after "Bearer", and keys in their issuers' shapes.
  const TOKENS = [/\beyJ[\w-]{8,}\.[\w-]{8,}\.[\w-]{8,}/g, /\bbearer\s+[\w.~+/-]{16,}=*/gi, /\b(?:sk|pk|rk)[-_][\w-]{20,}/g,
    /\b(?:ghp|gho|ghs|ghu|github_pat|glpat-|xox[abeprs]|AKIA|ASIA|AIza)[\w-]{16,}/g];

  // masked is text with each token in it put as ⟪token⟫.
  function masked(text) {
    return TOKENS.reduce((t, re) => t.replace(re, "⟪token⟫"), text);
  }

  // TYPED_MIN is the fewest characters of a value typed in a secret's
  // field that is hidden wherever the page shows it: a shorter one would
  // hide common words, as "on" or "the".
  const TYPED_MIN = 4;

  // typedSecrets are the values typed now in the page's fields that hold
  // a secret, of TYPED_MIN characters or more, the longest first.
  function typedSecrets() {
    return [...document.querySelectorAll("input, textarea")]
      .filter((el) => isSecret(el) && el.value.length >= TYPED_MIN)
      .map((el) => el.value)
      .sort((a, b) => b.length - a.length);
  }

  // hidden is x, anything the page is about to send, with each value
  // typed now in a secret's field put as ⟪hidden⟫ in every text in it. A
  // page may show the password it asks for, as a practice login's
  // "Password: Password123", and those words would otherwise leave the
  // page in a step's name, its neighbours, its evidence or a read.
  function hidden(x, values = typedSecrets()) {
    if (!values.length) return x;
    if (typeof x === "string") return values.reduce((t, v) => t.replaceAll(v, "⟪hidden⟫"), x);
    if (Array.isArray(x)) return x.map((v) => hidden(v, values));
    if (x && typeof x === "object") return Object.fromEntries(Object.entries(x).map(([k, v]) => [k, hidden(v, values)]));
    return x;
  }

  // attrs are the attributes of element el an outline shows, as text: a
  // link's address with no query or fragment, a field's value unless it is
  // a password's, and each cut at 80 characters.
  function attrs(el) {
    const out = [];
    for (const a of KEEP) {
      if (!el.hasAttribute(a) && !(a === "value" && "value" in el)) continue;
      let v = a === "value" ? String(el.value ?? "") : el.getAttribute(a) ?? "";
      if (a === "value" && (isSecret(el) || el.tagName === "BUTTON" || !["INPUT", "TEXTAREA", "SELECT"].includes(el.tagName))) continue;
      if (a === "href") {
        try {
          const u = new URL(v, location.href);
          v = u.origin + u.pathname;
        } catch {
          continue;
        }
      }
      v = masked(words(v)).slice(0, 80);
      out.push(v === "" && a !== "value" ? a : `${a}="${v.replaceAll('"', "&quot;")}"`);
    }
    return out;
  }

  // outline gives the page's code as a person's eye would skim it: each
  // element that says something (a field, a button, a link, a table's
  // parts, one with an id or a role), indented as it sits, with what tells
  // it apart, and the texts between them. A wrapper that says nothing has
  // its children lifted to its place. What never shows: scripts, styles,
  // meta tags, hidden inputs, what is hidden from a person, and a
  // password's value; any token is put as ⟪token⟫.
  function outline() {
    const lines = [];
    let size = 0;
    let left = 0;
    for (const l of outlined(document.body ?? document.documentElement).lines) {
      if (size > OUTLINE_MAX) {
        left++;
        continue;
      }
      size += l.length + 1;
      lines.push(l);
    }
    if (left) lines.push(`… and ${left} more lines`);
    return { title: document.title, address: location.origin + location.pathname, text: lines.join("\n") };
  }

  // outlined is what root holds as an outline's lines, and at, the line of
  // element mark in them, or where it would be when it has none of its
  // own; -1 when mark is not in root.
  function outlined(root, mark) {
    const lines = [];
    let at = -1;
    const line = (depth, text) => lines.push("  ".repeat(depth) + text);
    const walk = (el, depth) => {
      if (skipped(el) || hides(el) || (el.tagName === "INPUT" && el.type === "hidden")) return;
      if (el === mark) at = lines.length;
      // An element that does not show is outlined for what it holds alone.
      const own = visible(el);
      const a = own ? attrs(el) : [];
      const shows = own && (OWN.has(el.tagName) || a.some((x) => !x.startsWith("class")));
      if (shows) line(depth, `<${el.tagName.toLowerCase()}${a.length ? " " + a.join(" ") : ""}>`);
      const inner = shows ? depth + 1 : depth;
      if (el.tagName === "SELECT") {
        if (own) for (const o of el.options) line(inner, `<option${o.selected ? " selected" : ""}> "${masked(words(o.text))}"`);
        return;
      }
      for (const c of [...el.childNodes, ...(shadowOf(el)?.childNodes ?? [])]) {
        if (c.nodeType === Node.TEXT_NODE) {
          const t = words(c.textContent);
          if (t && own) line(inner, JSON.stringify(masked(t).slice(0, 200)));
        } else if (c.nodeType === Node.ELEMENT_NODE) {
          walk(c, inner);
        }
      }
    };
    walk(root, 0);
    return { lines, at };
  }

  // Recording: what a person does in the page, told to the extension as
  // they do it. A press is told as its button goes down, before the page
  // reacts; a field's value once the person has left it, or pressed
  // elsewhere; a dropdown's choice as it is made.

  let recording = false;
  let typedIn = null; // the field typed into, whose value is not told yet
  let typedFrom = null; // the rich editor typed into, and what it held before, as {el, text}
  // A right press opens the browser's menu, where the person may choose a
  // mark: the press is held, and told as a click only once something else
  // is, when no mark came for it. rightOn is the element it was on.
  let heldRight = null;
  let rightOn = null;
  // A press may take a moment to say what it was: a press on a field is a
  // click when it opens something, and a press in a calendar is the date
  // it puts in its field. waits are those still deciding, oldest first;
  // opener is the field whose press opened a popup, and the popups it
  // opened; lastField the field last pressed, and entered the popups
  // showing when it was.
  let waits = [];
  let waitTimer = 0;
  let opener = null;
  let lastField = null;
  let entered = new Set();

  // OPENS is how long after a press on a field a popup it opens may take
  // to show.
  const OPENS = 500;

  // POPUPS are what a press on a field may open: a list to choose from, a
  // menu, a dialog, a grid or a calendar, by its role or by the words of
  // its class.
  const POPUPS = '[role="listbox"], [role="menu"], [role="dialog"], [role="grid"], [role="tree"], dialog, ' +
    '[class*="menu" i], [class*="listbox" i], [class*="dropdown" i], [class*="suggest" i], [class*="autocomplete" i], ' +
    '[class*="popover" i], [class*="popup" i], [class*="calendar" i], [class*="datepicker" i], [class*="date-picker" i]';

  // DATE_TYPES are the types of input a calendar fills.
  const DATE_TYPES = ["date", "datetime-local", "month", "time", "week"];

  // shownPopups are the popups showing in the page now.
  function shownPopups() {
    return new Set([...document.querySelectorAll(POPUPS)].filter((p) => visible(p) && p.getClientRects().length));
  }

  // dateLike reports whether field el is one a calendar fills: a date
  // input, or one whose class, or that of what holds it, names a date
  // picker ("react-datepicker__input-container").
  function dateLike(el) {
    if (el.tagName === "INPUT" && DATE_TYPES.includes(el.type)) return true;
    for (let e = el, i = 0; e && i < 3; e = e.parentElement, i++) {
      if (/date-?picker|calendar/i.test(e.getAttribute("class") ?? "") || e.hasAttribute("data-datepicker") || e.getAttribute("data-provide") === "datepicker") return true;
    }
    return false;
  }

  // announces reports whether field el says a press on it opens something:
  // its aria-haspopup, its aria-expanded, its own combobox role, or a
  // calendar's field.
  function announces(el) {
    const pop = el.getAttribute("aria-haspopup");
    return (!!pop && pop !== "false") || el.hasAttribute("aria-expanded") || el.getAttribute("role") === "combobox" || dateLike(el);
  }

  // listOf is the list of suggestions box shows, or null: the one it
  // names (aria-controls, aria-owns), else a popup just under or over it
  // that was not showing when the person entered it.
  function listOf(box) {
    for (const attr of ["aria-controls", "aria-owns"]) {
      const id = box.getAttribute(attr)?.trim().split(/\s+/)[0];
      const named = id && (box.getRootNode().getElementById?.(id) ?? document.getElementById(id));
      if (named && visible(named) && named.getClientRects().length) return named;
    }
    const b = box.getBoundingClientRect();
    let best = null;
    let gap = 60;
    for (const p of shownPopups()) {
      if (p.contains(box) || entered.has(p)) continue;
      const r = p.getBoundingClientRect();
      if (r.right < b.left || r.left > b.right) continue;
      const g = Math.min(Math.abs(r.top - b.bottom), Math.abs(b.top - r.bottom));
      if (g < gap) [best, gap] = [p, g];
    }
    return best;
  }

  // OPTIONS are a list's options, by their role or the words of their class.
  const OPTIONS = '[role="option"], [class*="option" i], [class*="suggestion" i]';

  // activeOption is the suggestion box has picked out to be chosen, as
  // the one Enter would take: its aria-activedescendant, else the option
  // of its list that is selected or marked as focused. Null for none.
  function activeOption(box) {
    const id = box.getAttribute("aria-activedescendant");
    const byId = id && (box.getRootNode().getElementById?.(id) ?? document.getElementById(id));
    if (byId && visible(byId)) return byId;
    const list = listOf(box);
    if (!list) return null;
    return [...list.querySelectorAll(OPTIONS)].find((o) => visible(o) &&
      (o.getAttribute("aria-selected") === "true" || /focus|active|highlight|selected/i.test(o.getAttribute("class") ?? ""))) ?? null;
  }

  // optionAt is the suggestion of box's list that a press on el is on, or
  // null.
  function optionAt(box, el) {
    const list = listOf(box);
    if (!list?.contains(el)) return null;
    for (let e = el; e && e !== list; e = e.parentElement) {
      if (e.matches(OPTIONS)) return e;
    }
    return null;
  }

  // picked is the choice of option in box: its words, or a secret's
  // choice with no value.
  function picked(box, option) {
    const text = words(option.innerText || option.textContent);
    return isSecret(box) || looksSecret(text) ? action("set", box, { protected: true }) : action("choose", box, { value: text });
  }

  // inCalendar reports whether a press on el is in a calendar that fills
  // field: a popup the field's own press opened. A grid, a dialog or a
  // calendar elsewhere in the page is not, though the field was pressed
  // last.
  function inCalendar(el, field) {
    return opener?.field === field && opener.popups.some((p) => p.contains(el));
  }

  // calendarField is the editable date field whose calendar el is in, as
  // the date field's own press opened it, or null: a press, a choice or
  // typing there (a day, the month's or the year's list) is part of
  // picking that field's date, and no step of its own.
  function calendarField(el) {
    const field = lastField;
    return field?.isConnected && field !== el && dateLike(field) && !field.readOnly && !field.disabled && inCalendar(el, field) ? field : null;
  }

  // WIDGET_FIELDS name the fields a press on the parts around them may
  // stand for: one that opens a list or a calendar as a press lands on its
  // placeholder or its frame, as a custom select's does.
  const WIDGET_FIELDS = 'input:not([type="hidden"]), select, textarea, [contenteditable="true"], [role="combobox"]';

  // widgetField is the field a press on el stands for, when el is a part
  // of a widget around one field that opens something, as a custom
  // select whose press lands on its placeholder: the one field of the
  // nearest of el and its three nearest ancestors that holds any, when that
  // field says it opens a list or is a date's, or is a slider's range
  // input, as one a widget library hides under its track. Null otherwise.
  function widgetField(el) {
    for (let e = el, i = 0; e && e !== document.body && i < 4; e = e.parentElement, i++) {
      const fields = e.querySelectorAll?.(WIDGET_FIELDS) ?? [];
      if (!fields.length) continue;
      if (fields.length > 1) return null;
      const f = fields[0];
      return (announces(f) || f.hasAttribute("aria-autocomplete") || f.type === "range") && isField(f) ? f : null;
    }
    return null;
  }

  // decided gives what the presses still deciding have come to, oldest
  // first, stopping at the first that cannot say yet; with now, each says
  // now, from what the page shows.
  function decided(now) {
    const out = [];
    while (waits.length) {
      const w = waits[0];
      const got = w.check(now || Date.now() >= w.until);
      if (!got) break;
      waits.shift();
      out.push(...got);
    }
    if (!waits.length) {
      clearInterval(waitTimer);
      waitTimer = 0;
    }
    return out;
  }

  // deciding waits for check, a press deciding what it was, until until,
  // looking again every 50 ms.
  function deciding(until, check) {
    waits.push({ until, check });
    if (!waitTimer) waitTimer = setInterval(() => post(decided(false)), 50);
  }

  // pressOnField waits to see whether a press on field el opened
  // something: a popup that was not showing, or el expanded. It is then a
  // click, as is one on a field that says it opens something whatever
  // shows; otherwise it only entered the field.
  function pressOnField(el, button, via) {
    const click = action("click", el, { button, via });
    const before = shownPopups();
    lastField = el;
    entered = before;
    deciding(Date.now() + OPENS, (now) => {
      const appeared = [...shownPopups()].filter((p) => !before.has(p) && !p.contains(el));
      if (appeared.length || el.getAttribute("aria-expanded") === "true") {
        opener = { field: el, popups: appeared };
        return click ? [click] : [];
      }
      if (!now) return null;
      return click && announces(el) ? [click] : [];
    });
  }

  // pickDate waits to see whether a press in a calendar changed its
  // field's value, which is then told as the field's set, in place of
  // anything typed there, and the calendar is done with; the calendar's
  // own presses, as to another month, are no step, and what was typed is
  // told as ever.
  function pickDate(field) {
    const before = field.value;
    const page = current();
    deciding(Date.now() + OPENS, (now) => {
      if (field.value === before) return now ? [] : null;
      if (typedIn === field) typedIn = null;
      lastField = null;
      opener = null;
      return [setOf(field, field.value, page)];
    });
  }

  // AD_HOSTS are the hosts of ad networks' links; AD_WORDS what marks an
  // ad.
  const AD_HOSTS = /(^|\.)(doubleclick\.net|googlesyndication\.com|googleadservices\.com|2mdn\.net)$/i;
  const AD_WORDS = /^(sponsored|advertisement|ad)$/i;

  // isAd reports whether el is an ad, or in one: an element around it
  // labelled or classed as an ad or sponsored, holding an ad network's
  // slot, linking to an ad network, or showing a "Sponsored" badge. A
  // step on an ad would press whatever is advertised on the next run.
  function isAd(el) {
    for (let e = el, i = 0; e && e !== document.body && e !== document.documentElement && i < 8; e = above(e), i++) {
      if (e.nodeType !== Node.ELEMENT_NODE) continue;
      if (AD_WORDS.test(words(e.getAttribute("aria-label"))) || AD_WORDS.test(words(e.getAttribute("title")))) return true;
      if (`${e.getAttribute("class") ?? ""} ${e.id}`.split(/[\s_-]+/).some((w) => /^(ad|ads|advert|advertisement|sponsored)$/i.test(w))) return true;
      if (e.hasAttribute("data-ad-slot") || e.hasAttribute("data-ad-client") || e.hasAttribute("data-google-query-id")) return true;
      if (e.tagName === "A") {
        try {
          if (AD_HOSTS.test(new URL(e.getAttribute("href") ?? "", location.href).hostname)) return true;
        } catch {
          // An address that does not parse is no ad network's.
        }
      }
      for (const c of e.children) {
        if (!c.children.length && AD_WORDS.test(words(c.textContent))) return true;
      }
    }
    return false;
  }

  // isField reports whether el is a field a person types in or chooses in.
  function isField(el) {
    if (!el || el.nodeType !== Node.ELEMENT_NODE) return false;
    if (el.tagName === "SELECT" || el.tagName === "TEXTAREA" || el.isContentEditable || sectioned(el)) return true;
    return el.tagName === "INPUT" && (FIELDS.has(role(el)) || el.type === "range");
  }

  // acted is the element a press on el acts on: a label's own control; el
  // or the nearest element around it that a person acts on, as a button
  // around its icon, or that takes the press with no role, as a card
  // around its words; a rich editor's whole box; a date's field of
  // sections for one of its sections; else el itself.
  function acted(el) {
    if (el.nodeType !== Node.ELEMENT_NODE) el = el.parentElement;
    const label = el?.closest?.("label");
    if (label?.control) return label.control;
    for (let e = el; e && e !== document.body && e !== document.documentElement; e = above(e)) {
      const whole = sectionsOf(e);
      if (whole) return whole; // a section of a date: the date's whole field
      if (isField(e) && !(e.isContentEditable && above(e)?.isContentEditable)) return e;
      if (ACTED.has(role(e)) || (!role(e) && takes(e))) return e;
    }
    return el;
  }

  // PARTS are the roles of what holds other elements: a press on a blank
  // part of one, as to leave a field, does nothing, and a step clicking it
  // could never play. The driver's partRoles are the same, for a page it
  // reads through accessibility.
  const PARTS = new Set(["group", "region", "form", "dialog", "alertdialog", "document", "main", "navigation", "banner",
    "contentinfo", "complementary", "article", "toolbar", "menubar", "tablist", "radiogroup", "table", "grid", "list",
    "listbox", "tree", "tabpanel", "rowgroup", "figure", "window"]);

  // taken reports whether a press on el does something: an element with
  // a role always, but for a part that holds others; plain words, and such
  // a part, only where the page takes presses. A press on words that only
  // sit there, or on a section's blank space, is no step.
  function taken(el) {
    const r = role(el);
    return (!!r && !PARTS.has(r)) || takes(el);
  }

  // one is element el as a read gives it, with no children: with no role,
  // its words, as a read gives what takes a press; null when it has none,
  // as nothing a step could name.
  function one(el) {
    const r = role(el);
    if (!r) {
      const n = wordsOf(el);
      return n ? wordsNode(el, n) : takes(el) ? bareNode(el) : null;
    }
    return described(el, r);
  }

  // bareNode is element el, which takes a press but has no role and no
  // words, as a read gives it: a button with no name, with a number to
  // press it by and its HTML id.
  function bareNode(el) {
    const node = { i: idOf(el), r: "button", n: "", p: true };
    if (el.id) node.d = el.id;
    return node;
  }

  // WAY is the most characters of an element's own words, and of each of
  // those nearest it, told with a step's target.
  const WAY = 80;

  // REGIONS are what an element sits in that a person takes for one
  // part of the page: a form, a dialog, a section, the main part.
  const REGIONS = 'form, dialog, section, main, [role="form"], [role="dialog"], [role="alertdialog"], [role="region"], [role="main"]';

  // regionOf is the part of the page el sits in: the nearest of REGIONS
  // around it, else the page's body.
  function regionOf(el) {
    return above(el)?.closest?.(REGIONS) ?? document.body ?? document.documentElement;
  }

  // nearest are the words of the three named things nearest el in the
  // part of the page it sits in, nearest first, as read in the page's
  // order, the one before el ahead of the one after it: another way to
  // find el again, as "the box before Sports". El's own name, and what el
  // sits in, are left out.
  function nearest(el) {
    const flat = [];
    const walk = (nodes) => {
      for (const n of nodes) {
        flat.push(n);
        walk(n.k ?? []);
      }
    };
    const all = [];
    tree(regionOf(el), all, { count: 0 });
    walk(all);
    const at = flat.findIndex((n) => n.i === ids.get(el));
    if (at < 0) return [];
    const own = flat[at].n;
    const out = [];
    for (let d = 1; out.length < 3 && (at - d >= 0 || at + d < flat.length); d++) {
      for (const n of [flat[at - d], flat[at + d]]) {
        const w = masked(n?.n ?? "").slice(0, WAY);
        const around = n?.i && byId.get(n.i)?.deref()?.contains(el); // what el sits in is no neighbour
        if (w && w !== own && !around && !out.includes(w) && out.length < 3) out.push(w);
      }
    }
    return out;
  }

  // Evidence (ADR 0017): with each action, the page around its element
  // just before it, and what the action changed once the page settled.
  // AROUND is the most characters of the first, CHANGES the most lines of
  // the second, SETTLES how long a page is given to settle.
  const AROUND = 4000;
  const CHANGES = 40;
  const SETTLES = 600;

  // around is the outline of the part of the page el sits in, as it is
  // now: all of it, or, when it is longer than AROUND, the lines around
  // el's own, with "…" where it was cut.
  function around(el) {
    const { lines, at } = outlined(regionOf(el), el);
    if (lines.join("\n").length <= AROUND) return lines.join("\n");
    let lo = Math.min(Math.max(at, 0), lines.length - 1);
    let hi = lo;
    let size = lines[lo].length + 6; // and the two marks of a cut
    for (let grew = true; grew; ) {
      grew = false;
      for (const next of [lo - 1, hi + 1]) {
        if (next < 0 || next >= lines.length || size + lines[next].length + 1 > AROUND) continue;
        size += lines[next].length + 1;
        if (next < lo) lo = next;
        else hi = next;
        grew = true;
      }
    }
    return [...(lo > 0 ? ["…"] : []), ...lines.slice(lo, hi + 1), ...(hi < lines.length - 1 ? ["…"] : [])].join("\n").slice(0, AROUND);
  }

  // lastSnap is the page as last looked at; nowSnap the look taken for
  // the event being handled, which every action of that event shares.
  let lastSnap = null;
  let nowSnap = null;

  // snapshot looks at the page: each element a read gives, by a key that
  // stays its own while the element does (its number; a text's, the
  // element it is in and its words), with its line as a step names it
  // (`textbox "First Name"`), what it holds and how it is, and the
  // page's address. A secret's value is not in it, and a token is masked,
  // as in an outline.
  function snapshot() {
    const root = [];
    tree(document.body ?? document.documentElement, root, { count: 0 });
    const lines = new Map();
    const walk = (nodes, up) => {
      for (const n of nodes) {
        const key = n.i ?? `${up}/${n.n}`;
        lines.set(key, {
          line: `${n.r} ${JSON.stringify(masked(n.n ?? "").slice(0, WAY))}`,
          value: masked(n.v ?? "").slice(0, WAY),
          states: (n.s ?? []).filter((x) => x !== "focused").join(", "),
        });
        walk(n.k ?? [], key);
      }
    };
    walk(root, 0);
    lastSnap = { lines, address: location.origin + location.pathname };
    return lastSnap;
  }

  // current is the look at the page taken for the event being handled:
  // taken once, as its first action is made, before the page has reacted,
  // and let go when the event is done.
  function current() {
    if (!nowSnap) {
      nowSnap = snapshot();
      queueMicrotask(() => {
        nowSnap = null;
      });
    }
    return nowSnap;
  }

  // changed are the lines that tell what differs from the page before to
  // the page after, at most CHANGES: the page gone to ("+ page …"), then
  // each element whose value or state changed (`~ textbox "First Name":
  // "" → "Asha"`), each that appeared ("+ "), with what it holds, and each
  // that went ("- ").
  function changed(before, after) {
    const out = [];
    const q = JSON.stringify;
    if (after.address !== before.address) out.push(`+ page ${after.address}`);
    for (const [key, a] of after.lines) {
      const b = before.lines.get(key);
      if (!b || b.line !== a.line) continue;
      if (a.value !== b.value) out.push(`~ ${a.line}: ${q(b.value)} → ${q(a.value)}`);
      else if (a.states !== b.states) out.push(`~ ${a.line}: ${q(b.states)} → ${q(a.states)}`);
    }
    for (const [key, a] of after.lines) {
      if (before.lines.get(key)?.line !== a.line) out.push(`+ ${a.line}${a.value ? ` = ${q(a.value)}` : ""}`);
    }
    for (const [key, b] of before.lines) {
      if (after.lines.get(key)?.line !== b.line) out.push(`- ${b.line}`);
    }
    return out.slice(0, CHANGES);
  }

  // befores holds, for each action not yet sent, the page as it was
  // before it; last is the action waiting for the page to settle, and
  // goingTo the address the page has said it is leaving for.
  const befores = new WeakMap();
  let last = null;
  let lastTimer = 0;
  let goingTo = "";
  let typedBefore = null; // the page before the field typed into was

  // finished gives action a what it changed, from the page before it to
  // the page after.
  function finished(a, after) {
    a.evidence.changes = changed(befores.get(a) ?? after, after);
    return a;
  }

  // closed gives the action that was waiting for the page to settle, with
  // what it changed up to after, which waits no more; none when none was.
  function closed(after) {
    clearTimeout(lastTimer);
    const a = last;
    last = null;
    return a ? [finished(a, after ?? snapshot())] : [];
  }

  // closing gives every action still held, each with what it changed up
  // to now: the one waiting for the page to settle, then actions, in
  // order. It is what a flush, the recording's end and leaving the page
  // tell at once.
  function closing(actions) {
    const now = snapshot();
    return [...closed(now), ...actions.filter(Boolean).map((a) => finished(a, now))];
  }

  // chain is the elements el sits in that have a role, outermost first,
  // then el: what a step names it by. A row comes with its cells, for the
  // texts that tell it from the other rows. It is null for an element
  // nothing names.
  function chain(el) {
    const last = one(el);
    if (!last) return null;
    const own = masked(words(el.innerText ?? el.textContent)).slice(0, WAY);
    if (own) last.t = own;
    const near = nearest(el);
    if (near.length) last.x = near;
    const up = [];
    for (let e = above(el); e && e !== document.documentElement && e !== document.body; e = above(e)) {
      const r = roleIn(e);
      if (!r) continue;
      const node = { r, n: name(e, r) };
      if (e.id) node.d = e.id;
      if (r === "row" || r === "listitem" || r === "treeitem") {
        const cells = [];
        for (const c of e.children) tree(c, cells, { count: 0 });
        node.k = cells;
      }
      up.unshift(node);
    }
    return [...up, last];
  }

  // sealed puts ⟪token⟫ for anything shaped as a token in what nodes, a
  // step's chain, name and hold, as a field a token was pasted into holds
  // it though its set is told with no value.
  function sealed(nodes) {
    for (const n of nodes) {
      if (n.n) n.n = masked(n.n);
      if (n.v) n.v = masked(n.v);
      sealed(n.k ?? []);
    }
  }

  // Hovers: the pointer resting on an element, as a person points at a
  // card or a menu to make what they press next show. rests are the
  // pointer's rests since the last press, oldest first, each with the page
  // as it was then, and lastPress the page at that press; REST is how long
  // the pointer stays still to rest.
  const REST = 150;
  let rests = [];
  let restTimer = 0;
  let lastPress = null;

  // rest keeps the pointer's rest on element at, with the page as it shows
  // now; at most the last 8.
  function rest(at) {
    const el = at?.nodeType === Node.ELEMENT_NODE ? at : at?.parentElement;
    if (!el || rests.at(-1)?.el === el) return;
    rests.push({ el, page: snapshot() });
    rests = rests.slice(-8);
  }

  // pointable reports whether a run can point at element el by a read of
  // it: one a press acts on, a field, or words that take a press, as the
  // driver gives those a number.
  function pointable(el) {
    const node = one(el);
    return !!node && (!!node.p || !!node.e || ACTED.has(node.r));
  }

  // hoverFor is the hover that made element p show, as an action, or
  // null: the first rest since the last press at which p shows, when it
  // did not show before it. What was pointed at is the nearest element
  // around where the pointer rested that a hover rule of the page names
  // and a run can point at; else the element rested on, when a run can
  // point at it and it is not p or in it; else the nearest element around
  // p that showed before and a run can point at; else the element rested
  // on, as it is.
  function hoverFor(p) {
    const key = idOf(p);
    const before = [lastPress, ...rests.map((r) => r.page)];
    const i = rests.findIndex((r, n) => r.page.lines.has(key) && before[n] && !before[n].lines.has(key));
    if (i < 0) return null;
    // What the page's hover rule names, around where the pointer rested, as
    // the card of ".card:hover .reveal", is what the hover was on.
    let at = null;
    for (let e = rests[i].el; e && e !== document.body && !at; e = above(e)) {
      if (e !== p && !p.contains(e) && hovered(e) && pointable(e)) at = e;
    }
    const rested = acted(rests[i].el);
    if (!at && rested !== p && !p.contains(rested) && pointable(rested)) at = rested;
    for (let e = above(p); e && e !== document.body && !at; e = above(e)) {
      if (before[i].lines.has(idOf(e)) && pointable(e)) at = e;
    }
    at ??= rested;
    if (at === p || p.contains(at)) return null;
    return action("hover", at, {}, before[i]);
  }

  // pressedFor is what the person pressed at t, as a chain names it, when
  // it is another than el, the element the press acts on: the label of a
  // box, which a styled form shows in place of the box; or a part of a
  // widget pressed for its field, as a select's placeholder. A step
  // presses it when el cannot be pressed. Undefined when the person
  // pressed el itself, something in it, or something only holding it.
  function pressedFor(t, el) {
    const v = t?.nodeType === Node.ELEMENT_NODE ? t : t?.parentElement;
    if (!v || !el || el.contains(v)) return undefined;
    const label = v.closest("label");
    for (let e = label && label.control === el ? label : v; e && e !== document.body; e = above(e)) {
      if (e !== label && e.contains(el)) return undefined;
      const c = !isAd(e) && one(e) && chain(e);
      if (c) {
        sealed(c);
        return c;
      }
    }
    return undefined;
  }

  // action is one thing the person did to el, with what names el and the
  // page it is in, whether the page had the keyboard focus, and the part
  // of the page around el; null when nothing names el, and for an ad,
  // which is never a step. before is the page as it was before the
  // action, when that was earlier than now, as before a field was typed
  // in: what the action changed is told from it.
  //
  // A key pressed with no element focused, as Ctrl+K that opens a docs
  // site's search, is the page's own: its chain is empty, as the page's
  // whole text would name nothing a run could find.
  function action(kind, el, more, before) {
    const page = kind === "press" && (el === el.ownerDocument.body || el === el.ownerDocument.documentElement);
    const c = page ? [] : !isAd(el) && chain(el);
    if (!c) return null;
    sealed(c);
    const a = { kind, chain: c, title: document.title, address: location.origin + location.pathname, at: Date.now(), focus: document.hasFocus(),
      evidence: { around: around(el), changes: [] }, ...more };
    // Its place among look-alikes, when the way a step names it finds
    // more than it: the second of three Delete buttons, a box with no name.
    const { n, at } = page ? {} : alike(c, idOf(el));
    if (n > 1 && at > 0) a.nth = at;
    befores.set(a, before ?? current());
    return a;
  }

  // holds is what field el holds now, as its value is told: a rich
  // editor's with its line breaks.
  function holds(el) {
    if (sectioned(el)) return sectionsValue(el);
    return el.tagName === "SELECT" ? value(el, "combobox") : el.isContentEditable ? editorText(el) : el.value;
  }

  // copied is what a copy, with the cursor in el, copies and what it is
  // copied from: the text selected in a field, though the page's
  // selection names the part around it, else the text selected in the
  // page. Only the whole of what an element holds is a copy: a run finds
  // it again by the element, and could not find a part of its text, so a
  // part copied is no step, and the value it is pasted as is kept as
  // typed. A secret's, or a text shaped as a token, is no step either: it
  // is never sent. Null for none.
  function copied(el) {
    if (isField(el) && isSecret(el)) return null;
    let from = el;
    let text = "";
    let whole = "";
    if (isField(el) && !el.isContentEditable) {
      // What the field has selected: with only the cursor in it, nothing,
      // which the browser copies nothing of. A field that keeps no
      // selection of its own (an email's, a number's, a dropdown) has the
      // page's selection say what is selected, where the browser does.
      whole = holds(el);
      text = el.selectionStart == null ? String(getSelection()) : el.value.slice(el.selectionStart, el.selectionEnd);
    } else {
      // Text selected in the page, or in a box people write in, whose
      // selection is the page's own.
      const selection = getSelection();
      text = String(selection);
      if (!text || !selection.anchorNode) return null;
      from = acted(selection.anchorNode);
      whole = from && isField(from) && !from.isContentEditable ? holds(from) : from?.innerText ?? "";
    }
    if (!text || !from || words(text) !== words(whole) || isSecret(from) || looksSecret(text)) return null;
    return { from, text };
  }

  // setOf is the set of field el to now: as protected, with no value, for
  // a secret's field or a value shaped as a token.
  function setOf(el, now, before) {
    return isSecret(el) || looksSecret(now) ? action("set", el, { protected: true }, before) : action("set", el, { value: now }, before);
  }

  // typing marks el as the field typed into, and keeps the page as it was
  // before: as last looked at, at the press or the key that entered it.
  function typing(el) {
    if (typedIn !== el) typedBefore = lastSnap ?? current();
    typedIn = el;
  }

  // OWN_LINES are the roles whose change, while a field is typed in, comes
  // of the typing itself, not of a page that listens to keys: the field's
  // suggestions and what holds them.
  const OWN_LINES = /^[+~-] (option|listbox|menu|menuitem|combobox|textbox|searchbox|spinbutton|dialog|grid|gridcell|row|cell|list|listitem) /;

  // keyed reports whether the page answered the keys typed into field el
  // beyond its value, from the page before (as the typing began) to now: a
  // text it shows changed or appeared, as a key handler's "You entered: A".
  function keyed(el, before) {
    if (!before || el.tagName === "SELECT") return false;
    const own = before.lines.get(idOf(el))?.line;
    return changed(before, snapshot()).some((line) => !OWN_LINES.test(line) && !(own && line.startsWith(`~ ${own}:`)) && !line.startsWith("+ page "));
  }

  // pending is what is still to be told of the field typed into: its
  // value as a set, a dropdown's as a choice, a secret's with no value.
  function pending() {
    const el = typedIn;
    typedIn = null;
    if (!el || !el.isConnected) return [];
    const now = holds(el);
    const a = el.tagName === "SELECT" ? action("choose", el, { value: now }, typedBefore) : editedOf(el, now);
    typedFrom = null;
    // A page that answered the keys themselves takes its value typed; not
    // a field of sections, whose own sections' words change as it is
    // typed, nor text added to a rich editor, typed all the same.
    if (a && a.kind === "set" && !a.protected && !a.appended && el.type !== "range" && !sectioned(el) && keyed(el, typedBefore)) a.typed = true;
    return a ? [a] : [];
  }

  // editedOf is the set of field el, typed into, which holds now: for a
  // rich editor whose text before the typing (typedFrom) now begins it,
  // what was added at its end ("appended"), as a run types it there,
  // keeping the editor's text and formatting; else the field's whole value.
  function editedOf(el, now) {
    const from = typedFrom?.el === el ? typedFrom.text : null;
    if (el.isContentEditable && from !== null && now.startsWith(from) && now !== from && !isSecret(el) && !looksSecret(now)) {
      return action("set", el, { value: now.slice(from.length), appended: true }, typedBefore);
    }
    return setOf(el, now, typedBefore);
  }

  // held gives the right press held, if any, which is then held no more.
  function held() {
    const h = heldRight;
    heldRight = null;
    return h ? [h] : [];
  }

  // send sends actions to the extension, in order, a secret typed in the
  // page hidden in them.
  function send(actions) {
    const values = typedSecrets();
    for (const a of actions) {
      if (a) chrome.runtime.sendMessage({ captured: hidden(a, values) }).catch(() => {});
    }
  }

  // post sends actions to the extension in order, each with what it
  // changed: the one that was waiting for the page to settle and all but
  // the last of these, as the page is now; the last once the page has
  // settled, SETTLES from now, or when the next thing is told, whichever
  // comes first.
  function post(actions) {
    const list = actions.filter(Boolean);
    if (!list.length) return;
    const now = current();
    send([...closed(now), ...list.slice(0, -1).map((a) => finished(a, now))]);
    last = list[list.length - 1];
    lastTimer = setTimeout(() => send(closed()), SETTLES);
  }

  // tell sends actions to the extension, in order, after the presses still
  // deciding, which decide now, and a right press held from before them.
  function tell(actions) {
    post([...decided(true), ...held(), ...actions]);
  }

  // target is the element an event began on, inside a shadow root too.
  // A closed shadow root keeps its parts out of an event's path, which
  // then begins at its host: the part is found in the root, at the
  // pointer for a press, else as the root's focused element for a key or
  // typing, and so on down through closed roots inside it.
  function target(e) {
    let t = e.composedPath?.()[0] ?? e.target;
    for (let root = t.nodeType === Node.ELEMENT_NODE && !t.shadowRoot && shadowOf(t); root; root = !t.shadowRoot && shadowOf(t)) {
      const inner = "clientX" in e ? root.elementFromPoint(e.clientX, e.clientY) : root.activeElement;
      if (!inner || inner === t) break;
      t = inner;
    }
    return t;
  }

  // The listeners, on the window as events go down, so the page's own
  // handlers run after: each does nothing while no recording runs. heard
  // are all of them, by event, which a frame of the page's own site gets
  // too, as its events never reach this window.
  const LISTENING = { capture: true, passive: true };
  const heard = [];
  const listen = (type, f) => {
    const h = (e) => recording && e.isTrusted && f(e);
    heard.push([type, h]);
    addEventListener(type, h, LISTENING);
  };

  // hearFrames has every frame of the page's own site, and theirs, hear
  // the listeners. It adds them again each time, which adds nothing to a
  // window that has them: a frame whose page is written by a script
  // (document.open) loses its window's listeners, as a rich editor's does.
  function hearFrames(doc = document) {
    for (const f of doc.querySelectorAll("iframe, frame")) {
      const inner = inside(f);
      const win = inner?.defaultView;
      if (!win) continue;
      for (const [type, h] of heard) win.addEventListener(type, h, LISTENING);
      hearFrames(inner);
    }
  }

  // A frame that loads a page of its own is heard too, once it has; and,
  // while a recording runs, every second, as a page's script may write a
  // frame it made, as a rich editor does, and fire no load for it.
  document.addEventListener("load", (e) => e.isTrusted && inside(e.target) && hearFrames(), true);
  setInterval(() => recording && hearFrames(), 1000);

  // Before a rich editor is first typed in since its last set was told,
  // what it holds is kept, so what the typing adds at its end is told
  // alone. Only the first: an editor may insert a key's text itself, with
  // no input event, as the first letter typed after a key that bolds.
  listen("beforeinput", (e) => {
    const el = acted(target(e));
    if (el.isContentEditable && typedFrom?.el !== el && !calendarField(el)) typedFrom = { el, text: holds(el) };
  });

  // Typing or pasting marks the field, whose value is told once left.
  listen("input", (e) => {
    // A popup that shows from here on came of the typing, not of the
    // press that entered the field: that press decides now.
    post(decided(true));
    const el = acted(target(e));
    if (calendarField(el)) return; // a list of the calendar's: told as the date it picks
    if (isField(el)) typing(el);
  });

  // A change commits a field: a dropdown's choice at once, a field's value
  // when the person leaves it.
  listen("change", (e) => {
    const el = target(e);
    const field = calendarField(el);
    if (field) {
      pickDate(field); // the calendar's month or year chosen: the date's value is the step
      return;
    }
    // A dropdown's choice, and a slider a press moved with no input of
    // its own before the change, are told at once.
    if (el.tagName === "SELECT" || el.type === "range") typing(el);
    // A date's or a time's own input changes at each key that leaves a
    // whole one in it, as "0002-12-15" once the year's first digit is
    // typed: it is told once left, as a text field is.
    if (el === typedIn && !(el.tagName === "INPUT" && DATE_TYPES.includes(el.type))) tell(pending());
  });

  // A press: first the field the person was in, then the element pressed.
  // A press on a suggestion of the box typed into is the box's choice of
  // it, and the letters typed no step; one in a calendar the date field's
  // own press opened is that field's new value, once it shows. A press on
  // a part of a widget around one field that opens something, as a
  // custom select's placeholder, is a press on that field. A press
  // on a field is a click when it opens something, or else only enters it.
  listen("mousedown", (e) => {
    if (e.button > 2) return;
    send(closed(current())); // what the action before did shows by now: the page before this press
    post(decided(true)); // what a press before this one opened, before this one is read
    const t = target(e);
    let el = acted(t);
    if (!isField(el) && !ACTED.has(role(el))) el = widgetField(t) ?? el;
    const option = e.button === 0 && typedIn && optionAt(typedIn, t);
    if (option) {
      const box = typedIn;
      typedIn = null;
      tell([picked(box, option)]);
      return;
    }
    const field = e.button === 0 && calendarField(t);
    if (field) {
      tell([]);
      pickDate(field);
      return;
    }
    if (typedIn && typedIn !== el) tell(pending());
    if (e.button === 2) {
      tell([]); // an earlier right press with no mark was a step
      rightOn = el;
      heldRight = isField(el) || !taken(el) ? null : action("click", el, { button: "right" });
      return;
    }
    // A pointer that rested where what is pressed now showed first: that
    // rest is a step of its own, before the press.
    const pointed = e.button === 0 ? hoverFor(el) : null;
    rests = [];
    lastPress = current();
    tell(pointed ? [pointed] : []);
    if (isField(el)) {
      // A slider is told by its value once left, whatever moved it: a
      // press on its track, its keys, or its page's script, as a widget
      // library moves its hidden range input with no event of its own.
      if (el.type === "range") typing(el);
      pressOnField(el, ["left", "middle"][e.button], pressedFor(t, el));
      return;
    }
    lastField = null;
    if (!taken(el)) return;
    tell([action("click", el, { button: ["left", "middle"][e.button], via: pressedFor(t, el) })]);
  });

  // SENT is how long after Enter a box of several lines is looked at
  // again, to see whether the page sent what it held.
  const SENT = 100;

  // Keys: Tab leaves a field; Enter and Escape leave it and are a step, as
  // Enter may submit, but in a dropdown, whose list they close; a copy is
  // told with what it copies; any other shortcut is a step. Typing is no
  // step: the field's value is.
  //
  // Enter in a box of several lines is a new line, and no step, unless
  // the page takes it to send what was typed, as a chat's box does: the
  // box is then empty, or gone, a moment later, and what it held is told
  // with the key.
  listen("keydown", (e) => {
    if (e.isComposing) return;
    if (last) send(closed(current())); // as a press does, before the key does anything
    const el = acted(target(e));
    const key = e.key.toLowerCase();
    const mods = [e.ctrlKey && "ctrl", e.altKey && "alt", e.shiftKey && "shift", e.metaKey && "super"].filter(Boolean);
    const command = e.ctrlKey || e.metaKey;
    if (el.type === "range" && /^(arrow|home$|end$|page)/.test(key)) typing(el); // a slider's keys move it: told once left
    const option = (key === "enter" || key === "tab") && !command && typedIn === el && activeOption(el);
    if (option) {
      // A suggestion picked from the list under the box typed into: the
      // box's choice of it, and the letters typed no step.
      typedIn = null;
      tell([picked(el, option)]);
    } else if (key === "tab") {
      tell(pending());
    } else if (el.tagName === "SELECT" && (key === "enter" || key === "escape") && !command) {
      tell(pending()); // it closes the dropdown's list: part of the choice
    } else if ((key === "enter" && el.tagName !== "TEXTAREA" && !el.isContentEditable) || key === "escape") {
      tell(pending());
      tell([action("press", el, { value: [...mods, key].join("+") })]);
    } else if (key === "enter" && !e.shiftKey && typedIn === el) {
      const held = holds(el);
      const sent = [editedOf(el, held), action("press", el, { value: "enter" })];
      setTimeout(() => {
        if (!recording || !held || typedIn !== el || (el.isConnected && holds(el) !== "")) return;
        typedIn = null;
        typedFrom = null;
        tell(sent);
      }, SENT);
    } else if (command && key === "c") {
      const c = copied(el);
      if (c) tell([action("copy", c.from, { value: c.text })]);
    } else if (e.ctrlKey && e.altKey && e.shiftKey && "cwo".includes(key)) {
      // A mark's keys: the driver marks the element under the pointer.
    } else if ((command || e.altKey) && key.length === 1 && !"vxazy".includes(key)) {
      tell(pending());
      tell([action("press", el, { value: [...mods, key].join("+") })]);
    }
  });

  // A navigation the page itself starts (a link, a form, its script) is
  // told to the extension, so the page that loads next is not taken for
  // one typed in the browser's bar, which starts none here. Back and
  // forward are left out: the browser's own buttons may start them too.
  globalThis.navigation?.addEventListener("navigate", (e) => recording && e.isTrusted && !e.destination.sameDocument && e.navigationType !== "traverse" &&
    leaving(e.destination.url));

  // leaving notes the address the page has started for, and tells the
  // extension it started for one.
  function leaving(address) {
    try {
      const u = new URL(address);
      goingTo = u.origin + u.pathname;
    } catch {
      goingTo = "";
    }
    chrome.runtime.sendMessage({ led: true }).catch(() => {});
  }

  // Leaving the window tells what the field still holds. Leaving the
  // page tells all that is held, at once, as nothing can wait for a page
  // that goes; the action that led away, the last, is told the page it
  // led to.
  listen("blur", (e) => target(e) === window && tell(pending()));
  listen("pagehide", () => {
    const all = closing([...decided(true), ...held(), ...pending()]);
    const led = all[all.length - 1];
    if (led && goingTo) led.evidence.changes = [`+ page ${goingTo}`, ...led.evidence.changes].slice(0, CHANGES);
    send(all);
  });

  // The box: while a recording runs, a frame around the element under the
  // pointer, labelled with what a step would name it by: green when that
  // names one element of the page, red when it names several, which the
  // person can then fix while recording, and grey until it is counted, or
  // where it cannot be. It takes no press and is never read. All of it
  // sits in a closed shadow root: the page's scripts see the element that
  // holds it, never what it says.

  const GOOD = "#15803d";
  const BAD = "#dc2626";
  const UNCOUNTED = "#6b7280";
  let box = null; // the frame's parts, made when first shown
  let boxed = null; // the element the frame is around
  let boxTimer = 0;
  let boxWatch = 0; // looks again while the frame shows
  let boxedAt = ""; // where the frame was put, as "left,top,width,height"

  // placeOf is where rect r is, as text two places can be compared by.
  function placeOf(r) {
    return [r.left, r.top, r.width, r.height].map(Math.round).join(",");
  }

  // stillBoxed takes the frame away once its element is gone or has moved,
  // as the page may do under a pointer at rest: a popup closed by its own
  // Go button leaves no frame over the page where Go was.
  function stillBoxed() {
    if (!boxed?.isConnected || placeOf(boxed.getBoundingClientRect()) !== boxedAt) hideBox();
  }

  // boxParts makes the frame and its label, in a shadow root of their own
  // so the page's styles do not reach them, styled through their own
  // properties, which no page's content policy refuses.
  function boxParts() {
    if (box?.host.isConnected) return box;
    const host = document.createElement("lyda-box");
    const frame = document.createElement("div");
    const label = document.createElement("div");
    Object.assign(host.style, { all: "initial", position: "fixed", left: "0", top: "0", width: "0", height: "0", zIndex: "2147483647", pointerEvents: "none" });
    Object.assign(frame.style, { position: "fixed", boxSizing: "border-box", border: `2px solid ${UNCOUNTED}`, borderRadius: "3px", pointerEvents: "none" });
    Object.assign(label.style, {
      position: "absolute", left: "-2px", whiteSpace: "nowrap", maxWidth: "70vw", overflow: "hidden", textOverflow: "ellipsis",
      font: "12px/18px system-ui, sans-serif", color: "#fff", background: UNCOUNTED, padding: "0 6px", borderRadius: "3px",
    });
    frame.append(label);
    host.attachShadow({ mode: "closed" }).append(frame);
    document.documentElement.append(host);
    box = { host, frame, label };
    return box;
  }

  // textsOf are the texts a row's cells show, its own buttons' names
  // aside but not what they show inside, as the driver names a row.
  function textsOf(node) {
    const out = [];
    const walk = (n) => {
      if (!BUTTONS.has(n.r)) for (const t of [n.n, n.v]) if (t && !out.includes(t)) out.push(t);
      (n.k ?? []).forEach(walk);
    };
    (node.k ?? []).forEach(walk);
    return out;
  }

  // BUTTONS are the roles of what a row holds to act on it, as its Edit and
  // Delete, whose names every row shares; not a link, often a row's title.
  const BUTTONS = new Set(["button", "menuitem"]);
  // ROWS are the roles of a row; HOLDERS those of the named parts a step
  // names an element in.
  const ROWS = new Set(["row", "listitem", "treeitem"]);
  const HOLDERS = new Set(["dialog", "table", "grid", "list", "listbox", "tree", "tabpanel", "group", "form", "region", "window", "frame"]);

  // alike counts the page's elements a step naming c's last element would
  // match: of its role and name, in each named part it sits in, in a row
  // showing its row's texts, its own name aside; at is the place, from 1,
  // of the one numbered id among them, in the page's order, 0 when it is
  // not one. cut says the page has more elements than a read gives (MAX),
  // so those after them went uncounted.
  function alike(c, id) {
    const last = c[c.length - 1];
    const up = c.slice(0, -1);
    const parts = up.filter((n) => HOLDERS.has(n.r) && n.n);
    const row = up.findLast((n) => ROWS.has(n.r));
    const rowTexts = row ? textsOf(row).filter((t) => t !== last.n) : [];
    const all = [];
    const budget = { count: 0 };
    tree(document.body ?? document.documentElement, all, budget);
    let n = 0;
    let at = 0;
    const walk = (nodes, path) => {
      for (const node of nodes) {
        // An element with an id is told by it from those alike: only
        // those of its id count.
        if (node.r === last.r && node.n === last.n && (!last.d || node.d === last.d)) {
          let k = 0;
          for (const p of path) if (k < parts.length && p.r === parts[k].r && p.n === parts[k].n) k++;
          const inRow = path.findLast((p) => ROWS.has(p.r));
          const shown = inRow ? textsOf(inRow) : [];
          if (k === parts.length && (!row || (inRow && rowTexts.every((t) => shown.includes(t))))) {
            n++;
            if (node.i !== undefined && node.i === id) at = n;
          }
        }
        if (node.k) walk(node.k, [...path, node]);
      }
    };
    walk(all, []);
    return { n, at, rowTexts, cut: budget.count >= MAX };
  }

  // colour colours the frame and its label.
  function colour(c) {
    box.frame.style.borderColor = c;
    box.label.style.background = c;
  }

  // showBox puts the frame around el at once, grey, then, once the pointer
  // has rested on it, labels it and colours it by how many elements its
  // name matches. On a page larger than a read, one or none found leaves
  // it grey, as more may sit past what was counted; two or more are
  // several all the same.
  function showBox(el) {
    if (el === boxed) return;
    if (el && el.ownerDocument !== document) {
      hideBox(); // the box is drawn in this page alone, not over a frame's
      boxed = el;
      return;
    }
    boxed = el;
    clearTimeout(boxTimer);
    const c = el && taken(el) && chain(el);
    if (!c) {
      hideBox(); // nothing a press here would record
      boxed = el;
      return;
    }
    const b = el.getBoundingClientRect();
    const { frame, label } = boxParts();
    Object.assign(frame.style, { left: `${b.left}px`, top: `${b.top}px`, width: `${b.width}px`, height: `${b.height}px`, display: "block" });
    boxedAt = placeOf(b);
    clearInterval(boxWatch);
    boxWatch = setInterval(stillBoxed, 200);
    label.style.top = b.top > 24 ? "-22px" : `${b.height}px`;
    const last = c[c.length - 1];
    label.textContent = `${last.r} "${last.n}"`;
    colour(UNCOUNTED);
    boxTimer = setTimeout(() => {
      if (boxed !== el || !el.isConnected) return;
      const { n, rowTexts, cut } = alike(c);
      const where = rowTexts.length ? ` in the row showing ${rowTexts.slice(0, 3).map((t) => `"${t}"`).join(", ")}` : "";
      if (cut && n < 2) {
        label.textContent = `${last.r} "${last.n}"${where}: the page is too large to count`;
        return;
      }
      label.textContent = `${last.r} "${last.n}"${where}${n === 1 ? "" : `: ${n} alike`}`;
      colour(n === 1 ? GOOD : BAD);
    }, 120);
  }

  // hideBox takes the frame away, and its label, as nothing is framed.
  function hideBox() {
    boxed = null;
    clearTimeout(boxTimer);
    clearInterval(boxWatch);
    if (box) box.frame.style.display = "none";
  }

  // The frame follows the pointer, and goes when the page scrolls under
  // it or the pointer leaves the page.
  listen("mousemove", (e) => {
    lastPress ??= snapshot(); // the page before any rest, as the pointer first moves
    showBox(acted(target(e)));
    clearTimeout(restTimer);
    const at = target(e);
    restTimer = setTimeout(() => recording && rest(at), REST);
  });
  addEventListener("scroll", hideBox, { capture: true, passive: true });
  document.addEventListener("mouseleave", hideBox);

  // Watches: the driver, about to press an element with the real pointer,
  // has the page watch for that press, so it knows the press landed on the
  // element or inside it, not on something lying over it. A watch lasts
  // WATCH, and answers once.
  const WATCH = 5000;
  const watches = new Map();
  let nextWatch = 0;

  // watch arms a watch for the next press on the element numbered id, or
  // inside it, and gives its number.
  function watch({ id }) {
    hearFrames();
    const n = ++nextWatch;
    watches.set(n, { el: element(id), hit: false });
    setTimeout(() => watches.delete(n), WATCH);
    return { watch: n };
  }

  // LATE is how long reached waits for a press not seen yet: the system
  // hands the page the pointer's press a moment after it was sent.
  const LATE = 500;

  // reached says whether the press watch n watched for landed on its
  // element or inside it, waiting up to LATE for one not seen yet; false
  // for a watch gone or never armed. A watch answers once.
  async function reached({ watch: n }) {
    const w = watches.get(n);
    for (const until = Date.now() + LATE; w && !w.hit && Date.now() < until; ) {
      await new Promise((done) => setTimeout(done, 25));
    }
    watches.delete(n);
    return { reached: !!w?.hit };
  }

  // sawPress marks each watch whose element press e landed on, or inside,
  // a closed shadow root's part too (target).
  function sawPress(e) {
    const path = e.composedPath();
    for (let n = target(e); n && !path.includes(n); n = above(n)) path.push(n);
    for (const w of watches.values()) {
      if (path.includes(w.el)) w.hit = true;
    }
  }

  heard.push(["mousedown", (e) => e.isTrusted && sawPress(e)]);
  addEventListener("mousedown", heard.at(-1)[1], LISTENING);

  // mark gives the mark of kind on the element last right-pressed: a
  // check with what the element holds, a wait, or an only-when. The right
  // press only opened the menu, and is no step. It marks once: a mark with
  // no right press since marks nothing.
  function mark({ kind }) {
    const el = rightOn;
    rightOn = null;
    heldRight = null;
    if (!recording || !el?.isConnected) return { actions: [] };
    const holding = kind === "check" && isField(el) && !isSecret(el) ? holds(el) : "";
    const value = looksSecret(holding) ? "" : holding;
    return { actions: closing([action(kind, el, value ? { value } : {})]) };
  }

  // record turns the recording on or off; turned off, it gives what is
  // still to be told, and the box goes.
  function record({ on }) {
    recording = on;
    if (on) hearFrames();
    rests = [];
    lastPress = null;
    if (!on) hideBox();
    return { actions: on ? [] : closing([...decided(true), ...held(), ...pending()]) };
  }

  // flush gives what is still to be told, the recording going on.
  function flush() {
    return { actions: closing([...decided(true), ...held(), ...pending()]) };
  }

  // isRecording says whether a recording runs in this page.
  function isRecording() {
    return { on: recording };
  }

  // The calls the extension makes of the page, by name. What each gives
  // back, and the words of its error, leave the page with a secret typed
  // in it hidden.
  const calls = { read, press, focus, set, options, rect, outline, record, flush, isRecording, mark, watch, reached };
  globalThis.lyda = Object.fromEntries(Object.entries(calls).map(([name, call]) => [name, async (params) => {
    try {
      return hidden(await call(params));
    } catch (err) {
      throw new Error(hidden(String(err?.message ?? err)));
    }
  }]));
})();
