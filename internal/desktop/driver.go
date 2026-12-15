// The driver: the tools it offers, and how one tool call is run and answered.

package desktop

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
)

// Options are the driver's settings, which its program reads from the
// environment.
type Options struct {
	// Verify is the check's mode: VerifyWarn (the default when left
	// empty), VerifyRequired or VerifyOff.
	Verify string
	// NoScreenshots keeps every picture of the screen inside the driver.
	NoScreenshots bool
	// Pages reads and acts on a browser's pages through its extension,
	// when it answers for the window; nil for none.
	Pages Pages
}

// Driver runs the tools on one backend.
type Driver struct {
	backend Backend
	opts    Options
	snaps   snapshots       // recent reads, whose tokens work
	scales  map[int64]scale // each window's last picture's scale; 0 is the whole screen's
	tools   map[string]tool
	order   []string   // tool names, in the order tools/list gives them
	rec     *recording // the last recording started, running or stopped
}

// tool is one tool: what tools/list says about it, and how it runs.
type tool struct {
	listing map[string]any
	run     func(ctx context.Context, args json.RawMessage) (*result, error)
}

// result is one tool's answer: text for the agent, pictures (base64 PNG),
// and a structured part for Comm Head.
type result struct {
	text       string
	images     []string
	structured map[string]any
}

// New returns a driver with every tool, acting on backend as o says.
func New(backend Backend, o Options) *Driver {
	if o.Verify == "" {
		o.Verify = VerifyWarn
	}
	d := &Driver{backend: backend, opts: o, scales: map[int64]scale{}, tools: map[string]tool{}}
	expect := map[string]any{"expect": map[string]any{
		"type": "array", "maxItems": maxExpect,
		"description": "Fields as they must be when the action goes, read again just before it: any difference refuses it, with nothing done. " +
			"Each: element_token, or name (and role); and value, or checked. Give it for any action that may send or submit.",
		"items": object(map[string]any{
			"element_token": map[string]any{"type": "string"}, "name": map[string]any{"type": "string"},
			"role": map[string]any{"type": "string"}, "value": map[string]any{"type": "string"}, "checked": map[string]any{"type": "boolean"},
		}),
	}}
	d.add("find_apps", "List the running apps, with their pid, and the installed ones, with the launch_path that starts them.",
		object(map[string]any{}), d.findApps)
	d.add("open_app", "Start an app by its name or launch_path, and wait for its window. A running app gives its front window; a browser given urls opens them as tabs.",
		object(map[string]any{
			"name":        map[string]any{"type": "string"},
			"launch_path": map[string]any{"type": "string"},
			"urls":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Pages for a browser to open."},
			"window_id":   map[string]any{"type": "integer", "description": "A window of this browser to load the urls into, in its tab in front, instead of a new window; where its extension does not answer for it, a new window opens as ever."},
		}),
		d.openApp)
	d.add("find_windows",
		"List the windows, front to back: each one's window_id, app, pid, and where it is on the screen. Filter by pid or by part of the app's name.",
		object(map[string]any{
			"pid": map[string]any{"type": "integer", "description": "Only this app's windows."},
			"app": map[string]any{"type": "string", "description": "Only windows of an app whose name contains this."},
		}),
		d.findWindows)
	d.add("manage_window",
		"Focus, minimize, maximize, restore, move (x, y), resize (width, height) or close a window; or list a browser's tabs (tabs) and pick one by its title (activate_tab, title).",
		object(with(map[string]any{
			"window_id": map[string]any{"type": "integer"},
			"action":    map[string]any{"type": "string", "enum": windowActions},
			"x":         map[string]any{"type": "integer"},
			"y":         map[string]any{"type": "integer"},
			"width":     map[string]any{"type": "integer"},
			"height":    map[string]any{"type": "integer"},
			"title":     map[string]any{"type": "string", "description": "The tab's title, whole or in part."},
		}, expect)),
		d.manageWindow)
	d.add("show_tab",
		"Bring a tab of a browser window to the front, by its id from find_windows, which lists a browser window's tabs where the extension answers for it. Answers the window as it now is.",
		object(map[string]any{
			"window_id": map[string]any{"type": "integer"},
			"tab_id":    map[string]any{"type": "integer", "description": "The tab's id, from find_windows."},
		}),
		d.showTab)
	d.add("read_window",
		`Read a window's elements. Each one you can act on is numbered [N]: act on it with element_token "<snapshot>:<N>", like s4:12. Read again after the window changes.`,
		object(map[string]any{
			"pid":                map[string]any{"type": "integer", "description": "The app whose window to read: its focused window, or its front one."},
			"window_id":          map[string]any{"type": "integer", "description": "The window to read."},
			"query":              map[string]any{"type": "string", "description": "Only elements whose role, name or value contains this."},
			"max_elements":       map[string]any{"type": "integer", "description": "At most this many lines (default 300)."},
			"full_text":          map[string]any{"type": "boolean", "description": "Give names and values whole, not cut at 80 characters, up to 16 KB in all; use it with query."},
			"include_screenshot": map[string]any{"type": "boolean", "description": "Add the window's picture; x and y read off it go with its window_id."},
			"wait":               map[string]any{"type": "integer", "maximum": maxWait, "description": "Seconds to wait for query to match (with gone, to stop matching) before reading. A new window of the app ends the wait."},
			"gone":               map[string]any{"type": "boolean", "description": "With wait: wait for query's matches to go."},
		}),
		d.readWindow)
	d.add("outline_page",
		"Outline a browser window's page from its own code: each field, button, link and table part, indented as it sits, with its id, name, label and attributes. "+
			"Use it when read_window does not show enough to tell elements apart. Needs the browser extension; no values that sign in, no hidden fields.",
		object(map[string]any{
			"pid":       map[string]any{"type": "integer", "description": "The browser whose window to outline: its focused window, or its front one."},
			"window_id": map[string]any{"type": "integer", "description": "The browser window to outline."},
		}),
		d.outlinePage)
	d.add("find_browsers",
		"Name the browsers whose extension is connected to the driver, as chrome or edge: their pages are read and acted on through the page itself. "+
			"With none, pages are read through accessibility.",
		object(map[string]any{}),
		d.findBrowsers)
	d.add("read_table", "Read the table, grid, list or tree an element is in: its column headers and its rows of cells, each cell with a token.",
		object(map[string]any{
			"element_token": map[string]any{"type": "string", "description": "A cell, a row or the table, from read_window."},
			"start_row":     map[string]any{"type": "integer", "minimum": 1, "description": "The first row to give, from 1."},
			"max_rows":      map[string]any{"type": "integer", "minimum": 1, "maximum": maxTableRows, "description": "At most this many rows (default 50)."},
		}),
		d.readTable)
	d.add("read_screen", "Take a picture of the whole screen, with the window list. x and y read off it are points on the screen.",
		object(map[string]any{}), d.readScreen)

	point := map[string]any{
		"element_token": map[string]any{"type": "string", "description": "An element from read_window, like s4:12."},
		"x":             map[string]any{"type": "number", "description": "A point: x in the window (from its left edge) or on the screen."},
		"y":             map[string]any{"type": "number", "description": "A point: y in the window (from its top edge) or on the screen."},
		"window_id":     map[string]any{"type": "integer", "description": "The window x and y are in; leave out for a point on the screen."},
	}
	keyTo := map[string]any{
		"element_token": map[string]any{"type": "string", "description": "The element the keys go to: it is given the focus first."},
		"pid":           map[string]any{"type": "integer", "description": "Or the app whose window the keys go to."},
		"window_id":     map[string]any{"type": "integer", "description": "Or the window the keys go to."},
	}
	d.add("click_element",
		"Click an element, or a point. A plain left click on an element runs its own action; any other click moves the pointer there.",
		object(with(with(point, map[string]any{
			"button":    map[string]any{"type": "string", "enum": []string{"left", "right", "middle"}},
			"count":     map[string]any{"type": "integer", "minimum": 1, "maximum": 3},
			"modifiers": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Held while clicking: ctrl, shift, alt, super (cmd)."},
			"by": map[string]any{"type": "string", "enum": []string{"page"},
				"description": "page: the page presses the element itself, through the browser extension, never the pointer, as for a hidden box under its label that a click does not tick."},
		}), expect)),
		d.clickElement)
	d.add("double_click_element", "Double click an element, or a point, with the pointer.", object(with(point, expect)), d.doubleClickElement)
	d.add("hover_element", "Put the pointer on an element and leave it there, pressing nothing, as a person points at a menu or a picture to show what appears only under the pointer.",
		object(with(map[string]any{
			"element_token": map[string]any{"type": "string", "description": "An element from read_window, like s4:12."},
		}, expect)),
		d.hoverElement)
	d.add("scroll_view", "Turn the mouse wheel over an element or a point.",
		object(with(point, map[string]any{
			"direction": map[string]any{"type": "string", "enum": []string{"up", "down", "left", "right"}},
			"amount":    map[string]any{"type": "integer", "minimum": 1, "maximum": maxScroll, "description": "Notches (default 3)."},
		})),
		d.scrollView)
	d.add("drag_element", "Drag from one element or point to another with the left button held.",
		object(with(map[string]any{"from": object(point), "to": object(point)}, expect)),
		d.dragElement)
	d.add("type_keys", "Type text as keystrokes into an element or a window. A line break is an Enter.",
		object(with(with(keyTo, map[string]any{"text": map[string]any{"type": "string"}}), expect)),
		d.typeKeys)
	d.add("send_key", "Press one key, such as enter or tab, with modifiers held.",
		object(with(with(keyTo, map[string]any{
			"key":       map[string]any{"type": "string"},
			"modifiers": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		}), expect)),
		d.sendKey)
	d.add("send_shortcut", `Press a shortcut such as ["ctrl", "l"]: the last key with the others held.`,
		object(with(with(keyTo, map[string]any{"keys": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}}), expect)),
		d.sendShortcut)
	d.add("fill_field", "Replace a field's value without typing it, then read the field back: it fails when the field does not show the value. If the field cannot be set this way, use type_keys.",
		object(with(map[string]any{
			"element_token": map[string]any{"type": "string"},
			"value":         map[string]any{"type": "string"},
		}, expect)),
		d.fillField)
	d.add("paste_into", "Paste text into a field at once through the clipboard, then check the field shows it. The clipboard is emptied afterwards.",
		object(with(map[string]any{
			"element_token": map[string]any{"type": "string"},
			"text":          map[string]any{"type": "string"},
		}, expect)),
		d.pasteInto)
	d.add("fill_file_path", "Put a whole file path into an Open or Save dialog's file name field, check it, and press Enter.",
		object(with(map[string]any{
			"element_token": map[string]any{"type": "string", "description": "The dialog's file name field."},
			"path":          map[string]any{"type": "string"},
		}, expect)),
		d.fillFilePath)
	d.add("highlight_text", "Select part of an element's text, as dragging over it would: by the text (and which occurrence), or by start and end characters.",
		object(map[string]any{
			"element_token": map[string]any{"type": "string"},
			"text":          map[string]any{"type": "string"},
			"occurrence":    map[string]any{"type": "integer", "minimum": 1, "description": "Which place the text is found (default 1)."},
			"start":         map[string]any{"type": "integer", "minimum": 0},
			"end":           map[string]any{"type": "integer", "minimum": 1},
		}),
		d.highlightText)
	d.addWorkbookTools()
	d.add("start_recording", "Start recording the person's own presses and keys as the steps of a workflow.",
		object(map[string]any{}), d.startRecording)
	d.add("read_recording", "What the recording has captured after the number after, waiting up to wait seconds for more.",
		object(map[string]any{"after": map[string]any{"type": "integer"}, "wait": map[string]any{"type": "integer"}}), d.readRecording)
	d.add("stop_recording", "Stop recording, capturing the field the person is still in.", object(map[string]any{}), d.stopRecording)
	d.add("run_batch", "Run up to 50 actions in order, a short pause apart, stopping at the first that fails. Each step names an action tool and its args.",
		object(map[string]any{
			"steps": map[string]any{"type": "array", "minItems": 1, "maxItems": maxSteps, "items": object(map[string]any{
				"tool": map[string]any{"type": "string"},
				"args": map[string]any{"type": "object"},
			})},
			"delay_ms": map[string]any{"type": "integer", "minimum": 0, "maximum": 5000, "description": "The pause between steps (default 100)."},
		}),
		d.runBatch)
	return d
}

// with returns a copy of base with more properties added.
func with(base, more map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(more))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range more {
		out[k] = v
	}
	return out
}

// How an action reached the app, as the result's structured part says.
const (
	routeAccessibility = "accessibility" // the element's own action, or its value set
	routePointer       = "pointer"       // a click or the wheel at a point
	routeKeyboard      = "keyboard"      // keystrokes into what has the focus
	routeLaunch        = "launch"        // an app started
)

// acted is an action's answer: what it did, and by which route.
func acted(text, route string) *result {
	return &result{text: text, structured: map[string]any{"route": route}}
}

// add registers a tool under name, with what an agent reads about it.
func (d *Driver) add(name, description string, schema map[string]any, run func(context.Context, json.RawMessage) (*result, error)) {
	d.tools[name] = tool{
		listing: map[string]any{"name": name, "description": description, "inputSchema": schema},
		run:     run,
	}
	d.order = append(d.order, name)
}

// object is the JSON schema of a tool's arguments: an object with these
// properties.
func object(properties map[string]any) map[string]any {
	return map[string]any{"type": "object", "properties": properties}
}

// listing is what tools/list answers: every tool, in a fixed order.
func (d *Driver) listing() []map[string]any {
	out := make([]map[string]any, 0, len(d.order))
	for _, name := range d.order {
		out = append(out, d.tools[name].listing)
	}
	return out
}

// call runs one tool and returns its MCP result.
//
// A tool the driver does not have is an error the server reports as a
// protocol error, since nothing ran. A tool that ran and failed still
// answers: with isError set and the reason as its text, so the agent can
// read what went wrong and try something else, and with the structured part of
// what it did before it failed, if any. An action held for a person's
// approval (_outward "hold") gives "outward" and "held", what it is. One
// whose element is gone says so ("gone"), as a page may have put another
// element in its place, which a fresh read finds.
func (d *Driver) call(ctx context.Context, name string, args json.RawMessage) (map[string]any, error) {
	t, ok := d.tools[name]
	if !ok {
		return nil, fmt.Errorf("unknown tool %q", name)
	}
	r, err := t.run(ctx, args)
	if err != nil {
		out := map[string]any{"content": []map[string]any{{"type": "text", "text": err.Error()}}, "isError": true}
		var held *heldError
		switch {
		case errors.As(err, &held):
			out["structuredContent"] = map[string]any{"outward": true, "held": held.what}
		case r != nil && r.structured != nil: // what a failed batch's earlier steps did
			out["structuredContent"] = r.structured
		}
		if errors.Is(err, ErrGone) {
			said, _ := out["structuredContent"].(map[string]any)
			if said == nil {
				said = map[string]any{}
			}
			said["gone"] = true
			out["structuredContent"] = said
		}
		return out, nil
	}
	content := []map[string]any{{"type": "text", "text": r.text}}
	for _, img := range r.images {
		content = append(content, map[string]any{"type": "image", "data": img, "mimeType": "image/png"})
	}
	out := map[string]any{"content": content, "isError": false}
	if r.structured != nil {
		out["structuredContent"] = r.structured
	}
	return out, nil
}

// decodeArgs reads a tool's arguments into v. Arguments left out, or sent as
// null, leave v as it is.
//
// Each name is matched exactly as written, as Comm Head's guard reads the
// arguments before they come here: a batch whose steps came as "Steps"
// would otherwise run steps the guard never judged. A name given twice is
// refused for the same reason.
func decodeArgs(args json.RawMessage, v any) error {
	if len(args) == 0 || string(args) == "null" {
		return nil
	}
	if err := jsonv2.Unmarshal(args, v); err != nil {
		return fmt.Errorf("bad arguments: %w", err)
	}
	return nil
}
