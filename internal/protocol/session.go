// The session payload: what the Console sends to start a session.

package protocol

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
)

// Session is the body of POST /v1/sessions.
type Session struct {
	Version     int                 `json:"version"`
	ID          string              `json:"id"`
	Agent       Agent               `json:"agent"`
	Workflow    *Workflow           `json:"workflow,omitempty"`
	Instruction string              `json:"instruction,omitempty"`
	Inputs      map[string]string   `json:"inputs,omitempty"`
	Rows        []map[string]string `json:"rows,omitempty"`
	// Answers are a person's answers to the questions rows stopped at in
	// an earlier session, one for each row by its place, "" for none; the
	// agent is given a row's answer with each of its steps.
	Answers     []string `json:"answers,omitempty"`
	Permissions []string `json:"permissions,omitempty"`
	// From is the id of the step a workflow's session starts at, the
	// steps before it left out; "" for its first. PauseAt are the ids of
	// the steps it pauses before, the first time it comes to each (a step
	// of the rows, before the first row's), as if a person had paused it
	// there. Both are for trying a workflow out.
	From    string   `json:"from,omitempty"`
	PauseAt []string `json:"pause_at,omitempty"`
	// PermissionMode is a chat's: how its agent's actions that may send,
	// submit, save or close go, PermissionAsk ("" too) or PermissionAuto.
	PermissionMode string `json:"permission_mode,omitempty"`
	// Watch is a chat's, in the live harness or Comm Head's own loop: its
	// agent's model is given the screen as a picture before each of its
	// answers, when the screen has changed.
	Watch bool `json:"watch,omitempty"`
	// Think is a chat's, in Comm Head's own loop: its agent's model thinks
	// before each answer, slower and more careful. Without it, a chat that
	// watches the screen has its model answer at once.
	Think bool `json:"think,omitempty"`
}

// The permission modes of a chat. In both, the guard holds the agent to
// all its other rules, and refuses a delete.
const (
	// PermissionAsk has each action that may send, submit, save or close
	// wait for a person's approval. It is the default.
	PermissionAsk = "ask"
	// PermissionAuto lets such an action go without asking.
	PermissionAuto = "auto"
)

// Agent is the agent a session runs: the model that answers for it, as
// "connector:name" (SplitModel), its definition's files, by path inside
// the agent's folder, and the harness that runs it. A session that plays a
// workflow as recorded has none: its model is "".
type Agent struct {
	Model   string            `json:"model"`
	Name    string            `json:"name"`
	Version string            `json:"version"`
	Files   map[string]string `json:"files"`
	// Harness is what runs the agent on the computer: HarnessGitagent
	// ("" too), HarnessOwn or HarnessLive.
	Harness string `json:"harness,omitempty"`
}

// The harnesses an agent runs in. gitagent, a program beside Comm Head,
// is the default; a computer without it runs the agent in Comm Head's
// own, the loop Comm Head runs itself over the model's completions with
// the driver's tools, which an agent may also ask for. Live is that same
// loop over one open connection to a real-time model, which takes each
// thing a person says the moment it comes.
const (
	HarnessGitagent = "gitagent"
	HarnessOwn      = "own"
	HarnessLive     = "live"
)

// KnownHarness reports whether h names a harness an agent runs in: "" is
// gitagent, as an agent saved before there was a choice says.
func KnownHarness(h string) bool {
	return h == "" || h == HarnessGitagent || h == HarnessOwn || h == HarnessLive
}

// Workflow is the workflow a session plays: which one and which saved
// version, so the session's record names what ran, and the text of its
// YAML file exactly as it was saved, so what was reviewed is what runs. The
// runner parses the file, so this package needs no YAML.
type Workflow struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
	File    string `json:"file"`
}

// DecodeSession reads a session payload and checks it. It reads at most
// MaxSession bytes, and refuses a field it does not know: one it ignored
// could be a limit Comm Head fails to apply.
func DecodeSession(r io.Reader) (Session, error) {
	body, err := readBody(r, "session", MaxSession)
	if err != nil {
		return Session{}, err
	}
	// The version is read first and alone, so a payload of another version
	// is refused for its version, not for the first field of that version
	// this Comm Head does not know.
	var v struct {
		Version int `json:"version"`
	}
	if json.Unmarshal(body, &v) == nil && v.Version != Version {
		return Session{}, fmt.Errorf("protocol version %d: this Comm Head speaks %d", v.Version, Version)
	}
	var s Session
	if err := decodeStrict(body, "session", &s); err != nil {
		return Session{}, err
	}
	if err := s.check(); err != nil {
		return Session{}, err
	}
	return s, nil
}

// check says which rule of the payload s breaks, or nil.
func (s Session) check() error {
	hasWorkflow := s.Workflow != nil
	switch {
	case s.ID == "":
		return errors.New("session has no id")
	case !plainID(s.ID):
		return fmt.Errorf("session id %q: use lower-case letters, digits, - and _, at most 64", s.ID)
	case hasWorkflow && s.Instruction != "":
		return errors.New("session has both a workflow and an instruction")
	case !hasWorkflow && s.Agent.Model == "":
		// A workflow plays as recorded with no agent; a chat is the
		// agent's alone. Its instruction, its first task, may be left
		// out: the agent then waits for the person's first message.
		return errors.New("a session with no workflow is a chat, which needs an agent: give its model")
	case s.Agent.Model != "" && !PlainModel(s.Agent.Model):
		return fmt.Errorf("the agent's model %q: %s", s.Agent.Model, ModelForm)
	case !hasWorkflow && len(s.Rows) > 0:
		return errors.New("rows need a workflow")
	case !hasWorkflow && len(s.Inputs) > 0:
		return errors.New("inputs need a workflow")
	case !hasWorkflow && (s.From != "" || len(s.PauseAt) > 0):
		return errors.New("from and pause_at name a workflow's steps, and need a workflow")
	case hasWorkflow && s.PermissionMode != "":
		return errors.New("permission_mode is a chat's: leave it out for a workflow")
	case s.Watch && (hasWorkflow || s.Agent.Harness != HarnessLive && s.Agent.Harness != HarnessOwn):
		return errors.New("watch is a chat's, in the live harness or Comm Head's own loop: leave it out for a workflow or gitagent")
	case s.PermissionMode != "" && s.PermissionMode != PermissionAsk && s.PermissionMode != PermissionAuto:
		return fmt.Errorf("permission_mode %q: give %s or %s", s.PermissionMode, PermissionAsk, PermissionAuto)
	case len(s.Answers) > 0 && len(s.Answers) != len(s.Rows):
		return fmt.Errorf(`answers: %d, rows: %d; give one answer for each row, "" for none`, len(s.Answers), len(s.Rows))
	case hasWorkflow && s.Workflow.ID == "":
		return errors.New("workflow has no id")
	case hasWorkflow && s.Workflow.Version < 1:
		return fmt.Errorf("workflow %q has no version", s.Workflow.ID)
	case hasWorkflow && strings.TrimSpace(s.Workflow.File) == "":
		return fmt.Errorf("workflow %q version %d has no file", s.Workflow.ID, s.Workflow.Version)
	}
	for p := range s.Agent.Files {
		if !insideFolder(p) {
			return fmt.Errorf("agent file %q is not inside the agent's folder", p)
		}
	}
	return nil
}

// plainID reports whether id is 1 to 64 lower-case letters, digits, - and
// _. Comm Head names the session's event file after it, so an id like
// "../x" must never reach the disk, and "S1" and "s1" would name one file
// on Windows and macOS, whose file names ignore case.
func plainID(id string) bool {
	if len(id) == 0 || len(id) > 64 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// ModelForm says how an agent's model is written, for the error of one
// that is not.
const ModelForm = `give it as "connector:name", such as "openai:gpt-5.5": the connector in lower-case letters and digits, the name in letters, digits, - _ . and /`

// SplitModel splits an agent's model, "connector:name", into its
// connector, such as "openai", and the name the connector's service knows
// what answers by: a model's, such as "gpt-5.5", or the id of an agent
// that stands in for one.
// ok is false for any other form: the connector is 1 to 32 lower-case
// letters and digits, the name 1 to 128 letters, digits, - _ . and /.
//
// gitagent is given the model as it is, and reads one as provider, name
// and, after an "@", the address to send the request to with the
// computer's key for that provider: "openai:x@https://h/v1" would send the
// key to h. So the Console refuses such a model when an agent is saved,
// and Comm Head when a session comes.
func SplitModel(model string) (connector, name string, ok bool) {
	connector, name, found := strings.Cut(model, ":")
	if !found || len(connector) == 0 || len(connector) > 32 || len(name) == 0 || len(name) > 128 {
		return "", "", false
	}
	for _, c := range connector {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9') {
			return "", "", false
		}
	}
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c == '/') {
			return "", "", false
		}
	}
	return connector, name, true
}

// PlainModel reports whether model is written as SplitModel reads one.
func PlainModel(model string) bool {
	_, _, ok := SplitModel(model)
	return ok
}

// insideFolder reports whether p, a slash-separated path, names a file inside
// the agent's folder that every system can write. Comm Head writes the
// agent's files to disk, so a path that climbs out would write anywhere; and
// the rule is the same on every system, so a Console never sends what a
// Comm Head on another system refuses. Windows sets most of it: no drive or
// stream colon, none of its forbidden characters or reserved names, no name
// ending in a dot or a space.
func insideFolder(p string) bool {
	if p == "" || path.IsAbs(p) || path.Clean(p) != p {
		return false
	}
	for _, name := range strings.Split(p, "/") {
		if name == "." || name == ".." || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") ||
			strings.ContainsFunc(name, forbiddenInName) || reservedOnWindows(name) {
			return false
		}
	}
	return true
}

// forbiddenInName reports whether a file name on some system may not hold c.
func forbiddenInName(c rune) bool {
	return c < 0x20 || strings.ContainsRune(`\:*?"<>|`, c)
}

// reservedOnWindows reports whether Windows keeps name for a device, whatever
// its capitals or extension: con, prn, aux, nul, com0 to com9, lpt0 to lpt9.
func reservedOnWindows(name string) bool {
	base, _, _ := strings.Cut(strings.ToLower(name), ".")
	switch base {
	case "con", "prn", "aux", "nul":
		return true
	}
	return len(base) == 4 && (strings.HasPrefix(base, "com") || strings.HasPrefix(base, "lpt")) &&
		base[3] >= '0' && base[3] <= '9'
}
