// The agent's own rules: what a call from the session's agent may not do
// that the workflow's own calls may, and what the reads showed of the
// windows, which those rules judge by.

package guard

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// keptReads is how many reads the guard remembers, as many as the driver
// keeps: an older read's tokens no longer work there either.
const keptReads = 16

// Agent returns g as the session's agent calls it: the same values, record
// and reads, with the agent's own rules on each call. The agent reads
// untrusted pages and documents, so what it may do is held here, in code,
// not only in its instructions:
//
//   - open_app opens an app by its name alone, never by a launch path, a
//     path, or a shell's, a terminal's or a script host's name, and gives
//     pages, http and https only, to a browser alone;
//   - keys, text and pastes, a middle or right click and a drop go only to
//     an element or window of a read it made, and never to a shell or a
//     terminal, known by its app's name or by what its read shows, nor to
//     the system's launcher (launcher), whose keys it never presses
//     (launcherChord);
//   - it never copies, cuts or pastes by a shortcut or a menu item
//     (clipboardChord), as a field may hold a sealed value: its own text
//     goes in with type_keys or paste_into;
//   - fill_file_path, save_workbook, and any action in a system's file
//     dialog, goes only once a person approves it;
//   - a sealed or found value is typed only into the element of the step
//     it was handed (swap);
//   - an action that may send or submit goes only on the element of the
//     step it was handed (Rules.Handed), or on a control that only moves a
//     form on, as Save and Next, or, if it saves or closes (savesOrCloses),
//     once a person approves it: every other action carries _outward
//     "refuse", so the driver, which judges what may submit, refuses it;
//   - in a chat, no step is handed: such an action goes with _outward
//     "hold", for a person to approve, or with none at all where the chat
//     lets it go ahead (Rules.PermissionMode); one that deletes (deletes)
//     carries "refuse" in both.
func (g *Guard) Agent() *Guard {
	a := *g
	a.agent = true
	return &a
}

// shells are the apps an agent never opens nor types into: shells,
// terminals, script hosts and programs that run another, named as keyOf
// writes them ("Windows PowerShell" as "windowspowershell").
var shells = map[string]bool{
	"cmd": true, "commandprompt": true, "conhost": true, "openconsole": true, "powershell": true, "windowspowershell": true,
	"pwsh": true, "powershellise": true, "windowspowershellise": true, "wt": true, "windowsterminal": true, "terminal": true,
	"bash": true, "sh": true, "zsh": true, "fish": true, "dash": true, "ksh": true, "csh": true, "tcsh": true, "gitbash": true,
	"wsl": true, "iterm": true, "iterm2": true, "gnometerminal": true, "gnometerminalserver": true, "konsole": true,
	"xterm": true, "uxterm": true, "xfce4terminal": true, "mateterminal": true, "lxterminal": true, "qterminal": true,
	"alacritty": true, "kitty": true, "wezterm": true, "weztermgui": true, "tilix": true, "terminator": true, "foot": true,
	"hyper": true, "wscript": true, "cscript": true, "mshta": true, "osascript": true, "scripteditor": true,
	"python": true, "python3": true, "py": true, "node": true, "perl": true, "ruby": true, "rundll32": true, "regsvr32": true,
	"msiexec": true, "env": true, "sudo": true, "su": true, "pkexec": true, "doas": true, "runas": true, "nohup": true, "xargs": true,
	"ghostty": true, "warp": true, "kgx": true, "ptyxis": true, "blackbox": true, "terminology": true, "guake": true, "tilda": true,
	"yakuake": true, "sakura": true, "st": true, "urxvt": true, "rxvt": true, "coolretroterm": true, "contour": true, "tabby": true,
	"rio": true, "mintty": true, "cygwin": true, "msys2": true, "conemu": true, "conemu64": true, "cmder": true, "wslhost": true,
	"ubuntu": true, "debian": true, "kali": true, "kalilinux": true, "automator": true, "shortcuts": true,
	"npx": true, "npm": true, "pnpm": true, "yarn": true, "bun": true, "bunx": true, "deno": true, "uv": true, "uvx": true,
	"pip": true, "pip3": true, "pipx": true, "cargo": true, "gem": true, "java": true, "javaw": true, "dotnet": true,
}

// shellWords are parts of a name that make it a shell's or a terminal's
// whatever else it says, as "Developer Command Prompt for VS 2022" or
// "Windows PowerShell ISE (x86)".
var shellWords = []string{"powershell", "pwsh", "commandprompt", "terminal", "prompt", "console"}

// browserNames are the browsers the agent may give pages to, named as keyOf
// writes them. Any other app given an address may fetch it and run what it
// holds, as an editor or a package runner does.
var browserNames = map[string]bool{
	"chrome": true, "googlechrome": true, "chromium": true, "chromiumbrowser": true, "msedge": true, "microsoftedge": true,
	"edge": true, "firefox": true, "mozillafirefox": true, "safari": true, "opera": true, "brave": true, "bravebrowser": true,
	"vivaldi": true,
}

// terminalClasses are parts of an element's class that a terminal's text
// shows in its read: Windows Terminal's, the Windows console's, GTK's VTE
// and the xterm.js an editor's terminal is drawn by.
var terminalClasses = []string{"termcontrol", "consolewindowclass", "vteterminal", "xterm", "terminal"}

// fileDialogTitles are the titles of a system's file dialog, as a browser's
// upload or an app's Open and Save ask for a file.
var fileDialogTitles = []string{"open", "save", "save as", "file upload", "open file", "open files", "choose file",
	"choose files", "select file", "select files", "upload file", "browse"}

// scriptEndings end the name of a file that runs as a script when opened.
var scriptEndings = []string{".bat", ".cmd", ".ps1", ".psm1", ".vbs", ".vbe", ".js", ".jse", ".wsf", ".wsh", ".hta",
	".sh", ".bash", ".zsh", ".command", ".py", ".pl", ".rb", ".scpt", ".applescript", ".msi", ".reg"}

// shellApp reports whether name names a shell, a terminal, a script host
// or a script, whatever its case, spaces, dashes or ending, such as
// "pwsh.exe".
func shellApp(name string) bool {
	k := keyOf(name)
	if shells[k] || slices.ContainsFunc(shellWords, func(w string) bool { return strings.Contains(k, w) }) {
		return true
	}
	end := strings.ToLower(path.Ext(strings.TrimSpace(name)))
	return end != "" && slices.Contains(scriptEndings, end)
}

// Browser reports whether app names a browser, the only app the agent may
// give pages to, whatever its case, spaces or ending, such as "msedge.exe".
func Browser(app string) bool {
	return browserNames[keyOf(app)]
}

// keyOf is an app's name as shells lists it: lower case, without its
// folder, its ending (.exe, .app and the like) or any space, dot, dash or
// underscore.
func keyOf(name string) string {
	name = strings.TrimSpace(name)
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".exe", ".com", ".app", ".lnk", ".desktop":
		name = strings.TrimSuffix(name, path.Ext(name))
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, name)
}

// agentRefusal says why the agent may not make a call of tool with args,
// or ""; a run_batch is judged by each of its steps.
func (g *Guard) agentRefusal(tool string, args map[string]any) string {
	if tool == "run_batch" {
		for i, s := range batchSteps(args) {
			step, _ := s.args.(map[string]any)
			if why := g.agentRefusal(s.tool, step); why != "" {
				return fmt.Sprintf("step %d: %s", i+1, why)
			}
		}
		return ""
	}
	switch tool {
	case "open_app":
		return openRefusal(args)
	case "type_keys", "send_key", "send_shortcut", "paste_into", "fill_field":
		key, mods := chord(tool, args)
		if launcherChord(key, mods) {
			return "these keys open the system's launcher, where a name typed runs a program, which the agent never opens"
		}
		if why := g.terminalRefusal(args); why != "" {
			return why
		}
		if clipboardChord(key, mods) {
			return noClipboard
		}
	case "click_element":
		// A middle click pastes the selection where it lands, and a right
		// click pastes in a Windows console.
		if button, _ := args["button"].(string); button == "middle" || button == "right" {
			return g.terminalRefusal(args)
		}
		switch w := g.menuWords(args); {
		case slices.Equal(w, []string{"copy"}), slices.Equal(w, []string{"cut"}), slices.Equal(w, []string{"paste"}):
			return noClipboard
		}
	case "drag_element":
		to, _ := args["to"].(map[string]any)
		return g.terminalRefusal(to)
	}
	return ""
}

// terminalRefusal says why the agent may not send keys, text or a drop to
// where args aim, or "": a window no read showed, a terminal, or the
// system's launcher.
func (g *Guard) terminalRefusal(args map[string]any) string {
	g.mu.Lock()
	w, ok := g.screen.windowOf(args)
	g.mu.Unlock()
	switch {
	case !ok:
		return "the agent sends keys, text and drops only to an element or window it has read: read the window first, then aim at its element_token or window_id"
	case w.terminal || shellApp(w.app):
		return fmt.Sprintf("%s shows a shell or a terminal, which the agent never types into", cmp.Or(w.app, "the window"))
	case launcher(w.app, w.title):
		return fmt.Sprintf("%s is the system's launcher, where a name typed runs a program, which the agent never types into", cmp.Or(w.app, "the window"))
	}
	return ""
}

// launcherApps are the apps whose windows are the system's launcher, named
// as keyOf writes them: Windows' Start menu, its search and Task Manager,
// whose Run new task runs a command line; a Mac's Spotlight and Dock; a
// Linux desktop's shell, panel and run boxes.
var launcherApps = map[string]bool{
	"startmenuexperiencehost": true, "searchhost": true, "searchapp": true, "taskmgr": true, "spotlight": true, "dock": true,
	"gnomeshell": true, "plasmashell": true, "krunner": true, "xfce4panel": true, "xfce4appfinder": true,
}

// launcher reports whether a window of app titled title is the system's
// launcher, where a name typed runs a program: an app of launcherApps, or
// explorer's Run box or taskbar, as the driver's recorder knows them. A
// window of explorer with no title counts too, as keys sent to explorer's
// process (a pid, whose read gives no title) go to whichever of its
// windows has the focus, the Run box among them.
func launcher(app, title string) bool {
	if launcherApps[keyOf(app)] {
		return true
	}
	return keyOf(app) == "explorer" && (title == "" || title == "Run" || title == "Taskbar")
}

// chordParts are the keys of an agent's send_shortcut or send_key as given,
// the key last: ["ctrl", "s"] for send_shortcut's ["ctrl+s"], as the
// driver splits it, and for send_key's "s" with the modifier "ctrl". Any
// other tool has none.
func chordParts(tool string, args map[string]any) []string {
	var parts []string
	switch tool {
	case "send_shortcut":
		given, _ := args["keys"].([]any)
		for _, k := range given {
			s, _ := k.(string)
			parts = append(parts, s)
		}
		if len(parts) == 1 {
			parts = strings.Split(parts[0], "+")
		}
	case "send_key":
		mods, _ := args["modifiers"].([]any)
		for _, m := range mods {
			s, _ := m.(string)
			parts = append(parts, s)
		}
		key, _ := args["key"].(string)
		parts = append(parts, key)
	}
	return parts
}

// modNames are the names the driver takes for each modifier, each mapped
// to its one spelling: super is the Windows key, and Command on a Mac.
var modNames = map[string]string{
	"ctrl": "ctrl", "control": "ctrl", "ctl": "ctrl", "shift": "shift", "alt": "alt", "option": "alt", "opt": "alt",
	"super": "super", "cmd": "super", "command": "super", "win": "super", "windows": "super", "meta": "super",
}

// keyNames are the other names the driver takes for the keys a chord is
// judged by.
var keyNames = map[string]string{"esc": "escape", "ins": "insert", "del": "delete", "spacebar": "space", " ": "space"}

// chord returns the key of an agent's send_shortcut or send_key and the
// modifiers held with it, each in the driver's one spelling: "Win+R" is r
// with super, and a key " " is space. Any other tool has no key.
func chord(tool string, args map[string]any) (string, map[string]bool) {
	parts := chordParts(tool, args)
	if len(parts) == 0 {
		return "", nil
	}
	mods := map[string]bool{}
	for _, m := range parts[:len(parts)-1] {
		m = strings.ToLower(strings.TrimSpace(m))
		mods[cmp.Or(modNames[m], m)] = true
	}
	key := parts[len(parts)-1]
	if key != " " {
		key = strings.ToLower(strings.TrimSpace(key))
	}
	return cmp.Or(keyNames[key], key), mods
}

// noClipboard is why the agent may not copy, cut or paste.
const noClipboard = "the agent never copies, cuts or pastes through the clipboard, as a field may hold a sealed value: type or paste text of its own with type_keys or paste_into"

// clipboardChord reports whether key held with mods copies, cuts or pastes:
// Ctrl or Command with c, x or v, Ctrl+Insert, Shift+Insert or
// Shift+Delete.
func clipboardChord(key string, mods map[string]bool) bool {
	switch key {
	case "c", "x", "v":
		return mods["ctrl"] || mods["super"]
	case "insert":
		return mods["ctrl"] || mods["shift"]
	case "delete":
		return mods["shift"]
	}
	return false
}

// launcherChord reports whether key held with mods opens the system's
// launcher, where a name typed runs a program: Ctrl+Esc (Windows' Start),
// Ctrl+Shift+Esc (Task Manager), Alt+F2 (a Linux desktop's run box) and
// Command+Space (a Mac's Spotlight) on every system; and, off a Mac, any
// key held with the Windows key, as Win+R opens the Run box and Win+X a
// menu that opens a terminal. On a Mac that key is Command, which the
// apps' own shortcuts use.
func launcherChord(key string, mods map[string]bool) bool {
	switch {
	case mods["ctrl"] && key == "escape", mods["alt"] && key == "f2", mods["super"] && key == "space":
		return true
	}
	return mods["super"] && key != "" && runtime.GOOS != "darwin"
}

// fileAction reports whether a tool puts or picks a file where its path
// says: a path put in an Open or Save dialog, or a workbook saved, which
// may replace what its file held, or put it where its path says.
func fileAction(tool string) bool {
	return tool == "fill_file_path" || tool == "save_workbook"
}

// fileDialog is the system's file dialog an agent's acting call of tool
// with args goes to, or for a batch the first one a step goes to, and
// whether there is one: what its Open or Save button picks leaves with
// the page, as a file path does.
func (g *Guard) fileDialog(tool string, args map[string]any) (seenWindow, bool) {
	if tool == "run_batch" {
		for _, s := range batchSteps(args) {
			step, _ := s.args.(map[string]any)
			if w, ok := g.fileDialog(s.tool, step); ok {
				return w, true
			}
		}
		return seenWindow{}, false
	}
	if groupOf(tool) != permAct || tool == "open_app" || picksNoFile(tool, args) {
		return seenWindow{}, false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	w, ok := g.screen.windowOf(args)
	return w, ok && w.file
}

// picksNoFile reports whether an action in a file dialog leaves the files
// alone: bringing a window forward, or minimizing it; a new document's
// shortcut (cmd+N, ctrl+N), as TextEdit opens on its Open window; and
// Escape, which closes the dialog. Each needs no approval there.
func picksNoFile(tool string, args map[string]any) bool {
	switch tool {
	case "manage_window":
		action, _ := args["action"].(string)
		return action == "focus" || action == "minimize"
	case "send_shortcut":
		keys, _ := args["keys"].([]any)
		if len(keys) != 2 {
			return false
		}
		mod, _ := keys[0].(string)
		key, _ := keys[1].(string)
		mod = strings.ToLower(mod)
		return (mod == "cmd" || mod == "ctrl" || mod == "super") && strings.EqualFold(key, "n")
	case "send_key":
		key, _ := args["key"].(string)
		mods, _ := args["modifiers"].([]any)
		return len(mods) == 0 && (strings.EqualFold(key, "escape") || strings.EqualFold(key, "esc"))
	}
	return false
}

// dialogNote tells a person asked about an action in file dialog w where
// it is, as a click at a point says nothing of it: "It is in the “Open”
// window of TextEdit, a file dialog."
func dialogNote(w seenWindow) string {
	where := "the “" + w.title + "” window"
	if w.app != "" {
		where += " of " + w.app
	}
	return " It is in " + where + ", a file dialog."
}

// openRefusal says why the agent may not open_app with args, or "".
func openRefusal(args map[string]any) string {
	if launch, _ := args["launch_path"].(string); strings.TrimSpace(launch) != "" {
		return "the agent opens an app by its name, as find_apps lists it, never by a launch path"
	}
	name, _ := args["name"].(string)
	switch {
	case strings.ContainsAny(name, `/\`):
		return "the agent opens an app by its name, as find_apps lists it, never by a path"
	case shellApp(name):
		return fmt.Sprintf("%s is a shell, a terminal or a script host, which the agent never opens", name)
	}
	urls, ok := args["urls"].([]any)
	if args["urls"] != nil && !ok {
		return "urls is a list of web addresses"
	}
	if len(urls) > 0 && !Browser(name) {
		return fmt.Sprintf("the agent gives pages only to a browser, such as msedge, chrome or firefox, not to %s", name)
	}
	for _, u := range urls {
		s, _ := u.(string)
		if p, err := url.Parse(s); err != nil || (p.Scheme != "http" && p.Scheme != "https") || p.Host == "" {
			return fmt.Sprintf("%q: the agent opens only http and https pages", s)
		}
	}
	return ""
}

// markOutward sets _outward "refuse" on an agent's call of tool, with its
// arguments args as they go to the driver, or on each of a batch's steps,
// unless the action is on the handed step's element or a control that
// only moves a form on. The driver judges whether the action may send or
// submit, and refuses it if so.
//
// In a chat it sets "refuse" on an action that deletes, and on any other
// "hold" when the chat asks first, so the driver holds one that may send
// for a person's approval (approveHeld), or nothing when it goes ahead.
func (g *Guard) markOutward(tool string, args map[string]any) {
	if tool == "run_batch" {
		steps, _ := args["steps"].([]any)
		for _, s := range steps {
			step, ok := s.(map[string]any)
			if !ok {
				continue
			}
			name, _ := step["tool"].(string)
			stepArgs, ok := step["args"].(map[string]any)
			if !ok {
				stepArgs = map[string]any{}
				step["args"] = stepArgs
			}
			g.markOutward(StepTool(name), stepArgs)
		}
		return
	}
	// An action that saves or closes off its step has a person's approval
	// by now (asksFirst), but in a chat, which has the driver hold it.
	switch {
	case groupOf(tool) != permAct || g.mayFinish(args) || g.chat == "" && g.savesOrCloses(tool, args):
		delete(args, "_outward")
	case g.chat == "":
		args["_outward"] = "refuse"
	case g.deletes(args):
		args["_outward"] = "refuse"
	case g.chat == protocol.PermissionAsk:
		args["_outward"] = "hold"
	default:
		delete(args, "_outward")
	}
}

// deleteWords are the words that, whole in a control's name or a dialog's
// title, say an action there deletes.
var deleteWords = []string{"delete", "remove", "erase", "discard"}

// deletes reports whether an agent's action with args is on an element
// whose name holds a delete word, as "Delete" or "Remove account", or in a
// window, not a browser's, whose title holds one, as a "Delete File"
// dialog whose Yes deletes. A browser's title is its page's, which says
// nothing of what a press there does.
func (g *Guard) deletes(args map[string]any) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if el, ok := g.screen.element(tokenOf(args)); ok && hasWord(el.name, deleteWords) {
		return true
	}
	w, ok := g.screen.windowOf(args)
	return ok && !Browser(w.app) && hasWord(w.title, deleteWords)
}

// hasWord reports whether text holds one of words whole, whatever its
// case: "Delete" and "Remove account" hold delete and remove, "Deleted
// Items" neither.
func hasWord(text string, words []string) bool {
	return slices.ContainsFunc(strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) }),
		func(w string) bool { return slices.Contains(words, w) })
}

// tokenOf is the element token an action with args aims at: its own, or
// for a drop, its target's.
func tokenOf(args map[string]any) string {
	token, _ := args["element_token"].(string)
	if to, ok := args["to"].(map[string]any); ok {
		token, _ = to["element_token"].(string)
	}
	return token
}

// asksFirst reports whether an agent's call of tool with args, or any step
// of a batch, saves or closes (savesOrCloses) off the step handed to it,
// and so goes only once a person approves it.
func (g *Guard) asksFirst(tool string, args map[string]any) bool {
	if tool == "run_batch" {
		return slices.ContainsFunc(batchSteps(args), func(s batchStep) bool {
			step, _ := s.args.(map[string]any)
			return g.asksFirst(s.tool, step)
		})
	}
	return g.savesOrCloses(tool, args) && !g.mayFinish(args)
}

// savesOrCloses reports whether an agent's call of tool with args closes a
// window (manage_window's close), presses the save shortcut (Ctrl+S or
// Cmd+S), or clicks a menu item named Save or Save as. The driver judges
// each as one that may finish, as it may keep or drop a file, yet none
// sends anything away: a save that asks where goes on in a file dialog,
// which asks a person again. So a person may let it go off the agent's
// step, rather than the agent being refused.
func (g *Guard) savesOrCloses(tool string, args map[string]any) bool {
	switch tool {
	case "manage_window":
		return args["action"] == "close"
	case "send_shortcut", "send_key":
		keys := chordParts(tool, args)
		return len(keys) == 2 && saveShortcut(keys[0], keys[1])
	case "click_element":
		words := g.menuWords(args)
		return slices.Equal(words, []string{"save"}) || slices.Equal(words, []string{"save", "as"})
	}
	return false
}

// menuWords are the words of the name of the menu item an agent's click
// with args aims at, in lower case: ["save", "as"] for "Save As...". None
// when it aims at no menu item a read showed.
func (g *Guard) menuWords(args map[string]any) []string {
	token, _ := args["element_token"].(string)
	g.mu.Lock()
	el, ok := g.screen.element(token)
	g.mu.Unlock()
	if !ok || el.role != "menuitem" {
		return nil
	}
	return strings.FieldsFunc(strings.ToLower(el.name), func(r rune) bool { return !unicode.IsLetter(r) })
}

// saveShortcut reports whether mod held with key is the save shortcut,
// Ctrl+S or Cmd+S, by any name the driver takes for Ctrl or Cmd.
func saveShortcut(mod, key string) bool {
	switch strings.ToLower(strings.TrimSpace(mod)) {
	case "ctrl", "control", "ctl", "cmd", "command":
		return strings.EqualFold(strings.TrimSpace(key), "s")
	}
	return false
}

// mayFinish reports whether an agent's action with args may send or
// submit: it acts on the element of the step handed to it, or, with no
// element named in the step, in its window; or on a control whose name
// says it moves a form on.
func (g *Guard) mayFinish(args map[string]any) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if el, ok := g.screen.element(tokenOf(args)); ok && movesOn(el.name) {
		return true
	}
	return g.onHanded(args)
}

// onHanded reports whether an agent's action with args is on the element
// of the step handed to it, or, with no element named in the step, in its
// window. An element is the step's by its role and name in the step's
// window; while no window read shows the step's title, as when the window
// was renamed, in any window of the step's app, as the runner then checks
// the step there too. Callers hold g.mu.
func (g *Guard) onHanded(args map[string]any) bool {
	if g.handed == nil {
		return false
	}
	t, _, ok := g.handed()
	if !ok {
		return false
	}
	if t.Role == "" && t.Name == "" {
		w, ok := g.screen.windowOf(args)
		return ok && inWindow(w, t)
	}
	el, ok := g.screen.element(tokenOf(args))
	if !ok || (t.Role != "" && el.role != t.Role) || !sameName(el.name, t.Name) {
		return false
	}
	if w := g.screen.windows[el.window]; inWindow(w, t) {
		return true
	}
	for _, w := range g.screen.windows {
		if inWindow(w, t) {
			return false // the step's window is open: the element is in another
		}
	}
	return inWindow(g.screen.windows[el.window], protocol.Target{App: t.App})
}

// moveWords are the words a control's name may hold and only move a form
// on: Next, Continue, Save and Next, Go to the next page.
var moveWords = map[string]bool{"next": true, "continue": true, "proceed": true, "save": true, "and": true, "go": true,
	"to": true, "the": true, "step": true, "page": true}

// movesOn reports whether a control's name says it moves a form on to its
// next page, as Next, Continue or Save and Next do, which an agent may
// press to get the screen where its step can be done. It says so only
// when every word is one of moveWords and one is next, continue or
// proceed: "Pay and continue" pays.
func movesOn(name string) bool {
	on := false
	for _, w := range strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return !unicode.IsLetter(r) }) {
		if !moveWords[w] {
			return false
		}
		on = on || w == "next" || w == "continue" || w == "proceed"
	}
	return on
}

// inWindow reports whether window w is the one target t names: part of its
// title and part of its app's name, whatever their case.
func inWindow(w seenWindow, t protocol.Target) bool {
	has := func(s, part string) bool {
		return strings.Contains(strings.ToLower(s), strings.ToLower(strings.TrimSpace(part)))
	}
	return (t.Window == "" || has(w.title, t.Window) || has(w.named, t.Window)) && (t.App == "" || has(w.app, t.App))
}

// sameName reports whether an element's name, as a read gave it, is name:
// whatever its case, and, where the read cut a long name short with "…",
// by the part it gave.
func sameName(read, name string) bool {
	read, name = strings.TrimSpace(read), strings.TrimSpace(name)
	if cut, ok := strings.CutSuffix(read, "…"); ok && cut != "" {
		return strings.HasPrefix(strings.ToLower(name), strings.ToLower(cut))
	}
	return strings.EqualFold(read, name)
}

// screen is what the reads showed of the windows: each window's app and
// title, each app's by its process, and the elements of the last reads by
// their tokens. The agent's rules judge an action by it.
type screen struct {
	windows map[int64]seenWindow
	apps    map[int64]string          // the app of each process, by its pid
	reads   map[string]map[int]seenEl // each read's elements, by its snapshot and their number
	window  map[string]int64          // each read's window, by its snapshot
	order   []string                  // the snapshots, oldest first
}

// seenWindow is a window as a read showed it: its app, title and name as a
// step gives it, its process, and whether its read showed a terminal or a
// system's file dialog.
type seenWindow struct {
	app, title, named string
	pid               int64
	terminal, file    bool
}

// seenEl is an element as a read showed it: its window, role and name.
type seenEl struct {
	window     int64
	role, name string
}

// newScreen returns a screen that has seen nothing yet.
func newScreen() screen {
	return screen{windows: map[int64]seenWindow{}, apps: map[int64]string{}, reads: map[string]map[int]seenEl{}, window: map[string]int64{}}
}

// windowOf returns the window an action with args goes to: its element's,
// its window_id's, or the front one of its pid's app; false when no read
// showed it. Callers hold g.mu.
func (s *screen) windowOf(args map[string]any) (seenWindow, bool) {
	if token, _ := args["element_token"].(string); token != "" {
		snap, _, _ := strings.Cut(strings.TrimSpace(token), ":")
		id, read := s.window[snap]
		w, seen := s.windows[id]
		return w, read && seen
	}
	if id, ok := number(args["window_id"]); ok {
		w, seen := s.windows[id]
		return w, seen
	}
	if pid, ok := number(args["pid"]); ok {
		app, seen := s.apps[pid]
		w := seenWindow{app: app, pid: pid}
		for _, x := range s.windows {
			if x.pid == pid {
				w.terminal, w.file = w.terminal || x.terminal, w.file || x.file
			}
		}
		return w, seen
	}
	return seenWindow{}, false
}

// element returns the element a token such as "s4:2" names in a read the
// screen keeps. Callers hold g.mu.
func (s *screen) element(token string) (seenEl, bool) {
	snap, num, ok := strings.Cut(strings.TrimSpace(token), ":")
	n, err := strconv.Atoi(num)
	if !ok || err != nil {
		return seenEl{}, false
	}
	el, ok := s.reads[snap][n]
	return el, ok
}

// Shown keeps the windows of res, an answer of the driver's find_windows
// that Comm Head gave the agent with a picture of the screen, as a call of
// the agent's own would: the agent may then send keys to one of them, and
// a terminal among them is still known by its app.
func (g *Guard) Shown(res json.RawMessage) {
	g.saw("find_windows", res)
}

// saw keeps what a reading tool's result shows of the windows: the windows
// find_windows and read_screen list, and the window and elements a read of
// a window, of a table or of a browser's tabs gives.
func (g *Guard) saw(tool string, res json.RawMessage) {
	var r struct {
		Structured struct {
			Windows []struct {
				ID    int64  `json:"window_id"`
				PID   int64  `json:"pid"`
				App   string `json:"app"`
				Title string `json:"title"`
			} `json:"windows"`
			Snapshot string `json:"snapshot"`
			Window   int64  `json:"window_id"`
			PID      int64  `json:"pid"`
			App      string `json:"app"`
			Title    string `json:"title"`
			Named    string `json:"named"`
			Items    []struct {
				Token string `json:"token"`
				Role  string `json:"role"`
				Name  string `json:"name"`
				Class string `json:"class"`
			} `json:"items"`
			Tabs []struct {
				Token string `json:"token"`
				Title string `json:"title"`
			} `json:"tabs"`
		} `json:"structuredContent"`
	}
	switch tool {
	case "find_windows", "read_screen", "read_window", "read_table", "manage_window":
	default:
		return
	}
	if json.Unmarshal(res, &r) != nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	s, sc := &g.screen, r.Structured
	for _, w := range sc.Windows {
		was := s.windows[w.ID]
		s.windows[w.ID] = seenWindow{app: w.App, title: w.Title, named: w.Title, pid: w.PID, terminal: was.terminal,
			file: was.file || fileTitle(w.Title)}
		s.apps[w.PID] = w.App
	}
	if sc.Window != 0 && sc.App != "" {
		// A window stays a terminal or a file dialog once a read showed it,
		// as a read with a query may leave out what showed it.
		was := s.windows[sc.Window]
		w := seenWindow{app: sc.App, title: sc.Title, named: sc.Named, pid: sc.PID, terminal: was.terminal, file: was.file || fileTitle(sc.Title)}
		for _, it := range sc.Items {
			w.terminal = w.terminal || it.Role == "terminal" ||
				slices.ContainsFunc(terminalClasses, func(c string) bool { return strings.Contains(strings.ToLower(it.Class), c) })
			name := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(it.Name), ":"))
			w.file = w.file || (name == "file name" || name == "save as") && (it.Role == "textbox" || it.Role == "combobox")
		}
		s.windows[sc.Window] = w
		s.apps[sc.PID] = sc.App
	}
	if sc.Snapshot == "" {
		return
	}
	els := map[int]seenEl{}
	for _, it := range sc.Items {
		if _, num, ok := strings.Cut(it.Token, ":"); ok {
			if n, err := strconv.Atoi(num); err == nil {
				els[n] = seenEl{window: sc.Window, role: it.Role, name: it.Name}
			}
		}
	}
	for i, tab := range sc.Tabs {
		els[i+1] = seenEl{window: sc.Window, role: "tab", name: tab.Title}
	}
	if _, again := s.reads[sc.Snapshot]; !again {
		s.order = append(s.order, sc.Snapshot)
	}
	s.reads[sc.Snapshot], s.window[sc.Snapshot] = els, sc.Window
	for len(s.order) > keptReads {
		delete(s.reads, s.order[0])
		delete(s.window, s.order[0])
		s.order = s.order[1:]
	}
}

// number reads a JSON number as the guard decodes one, or a whole float,
// as an int64.
func number(v any) (int64, bool) {
	switch n := v.(type) {
	case json.Number:
		i, err := n.Int64()
		return i, err == nil
	case float64:
		return int64(n), n == float64(int64(n))
	}
	return 0, false
}

// fileTitle reports whether a window's title is a system's file dialog's.
func fileTitle(title string) bool {
	return slices.Contains(fileDialogTitles, strings.ToLower(strings.TrimSpace(title)))
}
