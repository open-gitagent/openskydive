// The permission words of a session, and which of the driver's tools each
// allows.

package guard

import (
	"fmt"
	"slices"
	"strings"
)

// readTools are the driver's tools that only read the desktop. They press
// and type nothing, so the driver's check before an action that may submit
// has nothing to judge in them.
var readTools = []string{"find_apps", "find_windows", "read_window", "read_table", "read_screen", "outline_page", "find_browsers",
	"read_workbook", "wait_workbook"}

// actTools are the driver's tools that act on the desktop.
var actTools = []string{"open_app", "manage_window", "show_tab", "click_element", "double_click_element", "hover_element", "drag_element", "scroll_view",
	"fill_field", "fill_file_path", "type_keys", "send_key", "send_shortcut", "highlight_text", "paste_into", "run_batch",
	"insert_sheet_row", "set_sheet_cells", "save_workbook"}

// recordingTools are the driver's tools for recording: the person's,
// which Comm Head runs itself, so a session's call of one is always
// refused.
var recordingTools = []string{"start_recording", "read_recording", "stop_recording"}

// RecordingTool reports whether tool is one of the driver's recording
// tools, which Comm Head runs itself for a person's recording: never
// offered to an agent, and refused to any session.
func RecordingTool(tool string) bool {
	return slices.Contains(recordingTools, tool)
}

// ReadTool reports whether tool only reads the desktop, as the read
// permission names them: Comm Head keeps what the agent did, and a read
// does nothing to keep.
func ReadTool(tool string) bool {
	return groupOf(tool) == permRead
}

// The permission words that are not a tool's name.
const (
	permRead        = "read"        // every reading tool
	permAct         = "act"         // every acting tool
	permScreenshots = "screenshots" // pictures of the screen may leave the computer
	permApprove     = "approve:"    // before a tool or a group: allowed, once a person approves each call
)

// permissions are what a session's permission words allow.
type permissions struct {
	allow       map[string]bool // the tools that may be called
	approve     map[string]bool // the tools a person approves each call of first
	screenshots bool
}

// readPermissions reads a session's permission words. An empty list allows
// every reading and acting tool and pictures, and asks for no approval: a
// session that narrows nothing, though an agent's calls still keep to the
// agent's own rules. Otherwise the list names all that is allowed. A word it does not
// know is refused, never ignored, as a word ignored could be a limit not
// applied.
func readPermissions(words []string) (permissions, error) {
	p := permissions{allow: map[string]bool{}, approve: map[string]bool{}}
	if len(words) == 0 {
		for _, t := range slices.Concat(readTools, actTools) {
			p.allow[t] = true
		}
		p.screenshots = true
		return p, nil
	}
	var unknown []string
	for _, w := range words {
		if w == permScreenshots {
			p.screenshots = true
			continue
		}
		name, approve := strings.CutPrefix(w, permApprove)
		tools := toolsNamed(name)
		if tools == nil {
			unknown = append(unknown, fmt.Sprintf("%q", w))
			continue
		}
		for _, t := range tools {
			p.allow[t] = true
			p.approve[t] = p.approve[t] || approve
		}
	}
	if len(unknown) > 0 {
		return permissions{}, fmt.Errorf("unknown permissions %s: a tool's name, read, act, screenshots, or approve: before a tool or a group",
			strings.Join(unknown, ", "))
	}
	return p, nil
}

// toolsNamed returns the tools a word names: a group's, or one tool; nil
// for a word that names none.
func toolsNamed(word string) []string {
	switch {
	case word == permRead:
		return readTools
	case word == permAct:
		return actTools
	case groupOf(word) != "":
		return []string{word}
	}
	return nil
}

// groupOf returns the group a tool is in, read or act, or "" for a tool the
// driver does not have.
func groupOf(tool string) string {
	switch {
	case slices.Contains(readTools, tool):
		return permRead
	case slices.Contains(actTools, tool):
		return permAct
	}
	return ""
}

// refusal says why p does not allow a call of tool, or "" when it does. A
// tool the guard does not know is refused whatever the permissions, as the
// guard cannot tell whether it acts.
func (p permissions) refusal(tool string) string {
	group := groupOf(tool)
	switch {
	case RecordingTool(tool):
		return fmt.Sprintf("%s is the person's recording, which Comm Head runs: a session never calls it", tool)
	case group == "":
		return fmt.Sprintf("%s is not one of the driver's tools", tool)
	case !p.allow[tool]:
		return fmt.Sprintf("%s needs the permission %q or %q", tool, tool, group)
	}
	return ""
}

// takesPicture reports whether a call of tool with the arguments doc would
// take a picture of the screen: read_screen, or read_window asked for its
// screenshot; for run_batch, any of its steps.
func takesPicture(tool string, doc any) bool {
	args, _ := doc.(map[string]any)
	switch tool {
	case "read_screen":
		return true
	case "read_window":
		return args["include_screenshot"] == true
	case "run_batch":
		return slices.ContainsFunc(batchSteps(doc), func(s batchStep) bool { return takesPicture(s.tool, s.args) })
	}
	return false
}

// batchStep is one step of a run_batch call: the tool it names and its
// arguments.
type batchStep struct {
	tool string
	args any
}

// batchSteps returns a run_batch call's steps as the driver reads them: a
// name with a prefix, such as "computer__click_element", is the tool after
// its last "__".
func batchSteps(doc any) []batchStep {
	args, _ := doc.(map[string]any)
	steps, _ := args["steps"].([]any)
	list := make([]batchStep, 0, len(steps))
	for _, s := range steps {
		step, _ := s.(map[string]any)
		name, _ := step["tool"].(string)
		list = append(list, batchStep{tool: StepTool(name), args: step["args"]})
	}
	return list
}

// StepTool is the tool a run_batch step names, as the driver reads it: a
// name with a prefix, such as "computer__click_element" or
// "functions.click_element", is the tool after its last "__" or ".".
func StepTool(name string) string {
	if groupOf(name) != "" {
		return name
	}
	for _, mark := range []string{"__", "."} {
		if i := strings.LastIndex(name, mark); i >= 0 && groupOf(name[i+len(mark):]) != "" {
			return name[i+len(mark):]
		}
	}
	return name
}
