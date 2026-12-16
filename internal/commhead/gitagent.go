// The session's agent: gitagent, started on this computer for a step the
// runner hands it or for a chat with a person, spoken to with its own
// protocol on its stdin and stdout.

package commhead

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/runner"
)

// endLimit is how long gitagent has to exit once its session is ended.
const endLimit = 10 * time.Second

// maxLine is the longest line read from gitagent: a read of a big window
// can be long.
const maxLine = 16 << 20

// gitagentSettings is gitagent's own settings file, written in the agent's folder:
// its sandbox, learning, memory, skills and hooks are off, as it acts only
// through the guarded tools and memory changes come later, by review.
const gitagentSettings = "sandbox: off\nlearning: off\nmemory: false\nmemory_commit: false\nskills: false\nhooks: false\n"

// gitagent is the agent of one session in gitagent, started for each step
// handed over, or once for a whole chat, in the session's agent folder.
type gitagent struct {
	agentSession
	command []string // gitagent's program; --ipc is added
	dir     string   // the session's agent folder
	env     []string // gitagent's whole environment, the model's key the only way it leaves Comm Head
	model   string   // as the definition names it: "openai:gpt-5.5"
}

// message is one line of gitagent's protocol, either way.
type message struct {
	Type    string          `json:"type"`
	Subtype string          `json:"subtype,omitempty"`
	Content string          `json:"content,omitempty"`
	ID      string          `json:"id,omitempty"`
	Kind    string          `json:"kind,omitempty"`
	Name    string          `json:"name,omitempty"`
	Input   json.RawMessage `json:"input,omitempty"`
	// Metadata is a system message's own: at a turn's end, its outcome
	// and what it used of the model.
	Metadata json.RawMessage `json:"metadata,omitempty"`
}

// Take starts gitagent, gives it the step t puts in words, answers each
// tool call it makes through the guard, writes what it says as message
// events, and reads its RESULT line once its turn ends. It stops gitagent
// past its limit; a turn that ended before then still counts.
func (a *gitagent) Take(ctx context.Context, t runner.Task) (runner.Taken, error) {
	ctx, cancel := context.WithTimeoutCause(ctx, a.limit, fmt.Errorf("gitagent ran past its %s", a.limit))
	defer cancel()
	tk, err := a.start(ctx, agentRules, a.limit)
	if err != nil {
		return runner.Taken{}, err
	}
	said, ended, err := a.turn(ctx, tk, a.task(t), t.Row, t.Step)
	werr := tk.end()
	switch {
	case ended && err == nil:
		// Done with its turn: how it then exits does not change it.
		taken := result(said)
		taken.Did = a.steps.actions
		return taken, nil
	case ctx.Err() != nil:
		return runner.Taken{}, context.Cause(ctx)
	case err != nil:
		return runner.Taken{}, err
	case werr != nil:
		return runner.Taken{}, fmt.Errorf("gitagent stopped: %w", werr)
	}
	return runner.Taken{}, errors.New("gitagent ended before its turn did")
}

// Chat is a chat with the agent in one gitagent session, so it remembers
// the turns before, as chatLoop plays it. A person's stop of the task
// refuses the agent's next tool call and ends its turn there. A call may
// wait for a person's approval up to the chat's idle time before the
// driver acts, so gitagent waits that much longer for its answer: given
// up on, the call could still be approved and act unknown to the agent.
func (a *gitagent) Chat(ctx context.Context, first string, next func(context.Context) ([]string, error)) (outcome, why string) {
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	tk, err := a.start(ctx, chatRules, a.idle+a.limit)
	if err != nil {
		return protocol.OutcomeFailed, err.Error()
	}
	defer func() {
		// The chat's outcome is decided: gitagent slow to exit changes
		// nothing, so it is stopped after a while.
		slow := time.AfterFunc(endLimit, func() { stop(errors.New("gitagent was slow to exit")) })
		if err := tk.end(); err != nil && ctx.Err() == nil {
			a.lg.Printf("gitagent exited after the chat: %v", err)
		}
		slow.Stop()
	}()
	return a.chatLoop(ctx, stop, first, next,
		func(ctx context.Context, text string) error {
			_, ended, err := a.turn(ctx, tk, text, 0, "")
			if err == nil && !ended {
				return errors.New("gitagent ended before its turn did")
			}
			return err
		})
}

// talk is one gitagent process speaking its protocol: given its settings,
// then a turn for each user message, until it is ended.
type talk struct {
	cmd    *exec.Cmd
	in     io.WriteCloser
	enc    *json.Encoder
	lines  *bufio.Scanner
	logged *scrubbedLog
}

// start starts gitagent in the session's agent folder, ending with ctx,
// and gives it its settings: the agent's model, rules added to its own
// instructions, and the driver's tools, each call answered within limit.
//
// gitagent may use the driver's tools alone (allowedTools), whatever else
// its settings or the computer offer it, and none of its own
// (replaceBuiltinTools).
func (a *gitagent) start(ctx context.Context, rules string, limit time.Duration) (*talk, error) {
	tools, err := a.tools(ctx)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, a.command[0], append(a.command[1:], "--ipc")...)
	cmd.Dir, cmd.Env = a.dir, a.env
	cmd.WaitDelay = 2 * time.Second
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("connect gitagent's input: %w", err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("connect gitagent's output: %w", err)
	}
	logged := &scrubbedLog{lg: a.lg, hide: a.hide}
	cmd.Stderr = logged
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start gitagent: %w", err)
	}
	t := &talk{cmd: cmd, in: in, enc: json.NewEncoder(in), lines: bufio.NewScanner(out), logged: logged}
	t.lines.Buffer(make([]byte, 64<<10), maxLine)
	names := make([]string, len(tools))
	for i, tool := range tools {
		names[i] = tool.Name
	}
	settings := map[string]any{"type": "initialize", "protocol": 1, "tools": tools,
		"options": map[string]any{"model": a.model, "replaceBuiltinTools": true, "allowedTools": names,
			"systemPromptSuffix": rules, "callbackTimeoutMs": limit.Milliseconds()}}
	if err := t.enc.Encode(settings); err != nil {
		t.end()
		return nil, fmt.Errorf("send gitagent its settings: %w", err)
	}
	return t, nil
}

// turn gives gitagent the user message text and answers each tool call it
// makes through the guard, writing what it says as message events of row
// and step, until its turn ends. It returns the agent's last words, and
// whether its turn ended; a turn gitagent reports failed is an error.
func (a *gitagent) turn(ctx context.Context, tk *talk, text string, row int, step string) (said string, ended bool, err error) {
	if err := tk.enc.Encode(message{Type: "user", Content: text}); err != nil {
		return "", false, fmt.Errorf("give gitagent its task: %w", err)
	}
	failed := ""
	for tk.lines.Scan() {
		// gitagent writes only its protocol's messages to stdout; a line
		// that is not one is skipped, as gitagent skips one from us.
		var m message
		if json.Unmarshal(tk.lines.Bytes(), &m) != nil {
			continue
		}
		switch {
		case m.Type == "callback_request" && m.Kind == "tool":
			ans, stopped, err := a.stopped(ctx, m.Name)
			switch {
			case err != nil:
				return "", false, err
			case stopped:
				// The call is not made, and gitagent ends its turn at its
				// next step: told first, so it stops as it reads why.
				if err := tk.enc.Encode(message{Type: "abort"}); err != nil {
					return "", false, fmt.Errorf("stop gitagent's task: %w", err)
				}
			default:
				ans = a.answer(ctx, m.Name, m.Input)
			}
			result := gitagentResult(ans)
			if err := tk.enc.Encode(map[string]any{"type": "callback_response", "id": m.ID, "result": result}); err != nil {
				return "", false, fmt.Errorf("answer gitagent's call of %s: %w", m.Name, err)
			}
		case m.Type == "assistant" && m.Content != "":
			said = m.Content
			if _, err := a.guard.Emit(protocol.Event{Kind: protocol.KindMessage, Row: row, Step: step, Text: a.hide(m.Content)}); err != nil {
				return "", false, err
			}
		case m.Type == "system" && m.Subtype == "error":
			failed = m.Content
		case m.Type == "system" && m.Subtype == "turn_end":
			if err := a.used(row, step, m.Metadata); err != nil {
				return "", false, err
			}
			if failed != "" {
				return said, false, fmt.Errorf("gitagent: %s", a.hide(failed))
			}
			return said, true, nil
		}
	}
	if err := tk.lines.Err(); err != nil {
		return "", false, fmt.Errorf("read gitagent: %w", err)
	}
	return "", false, nil
}

// used writes what a turn used of the model, as gitagent says at its end,
// as a usage event of the step's row; a turn that used nothing writes
// none.
func (a *gitagent) used(row int, step string, metadata json.RawMessage) error {
	var turn struct {
		Usage struct {
			Input    int64   `json:"inputTokens"`
			Output   int64   `json:"outputTokens"`
			Requests int64   `json:"requests"`
			Cost     float64 `json:"costUsd"`
		} `json:"usage"`
	}
	if len(metadata) == 0 || json.Unmarshal(metadata, &turn) != nil {
		return nil // an end with no usage, or one in another shape, says nothing of it
	}
	u := turn.Usage
	if u.Input == 0 && u.Output == 0 && u.Requests == 0 {
		return nil
	}
	_, err := a.guard.Emit(protocol.Event{Kind: protocol.KindUsage, Row: row, Step: step,
		Usage: &protocol.Usage{InputTokens: u.Input, OutputTokens: u.Output, Requests: u.Requests, CostUSD: u.Cost}})
	return err
}

// end ends gitagent's session and closes its input, so it ends even in the
// middle of a turn, then reads what it writes until it exits and returns
// how it exited. gitagent may have exited already, so a failed end message
// changes nothing.
func (t *talk) end() error {
	t.enc.Encode(message{Type: "end"})
	t.in.Close()
	for t.lines.Scan() {
	}
	err := t.cmd.Wait()
	t.logged.flush()
	return err
}

// gitagentResult is a tool call's answer as gitagent reads it: the
// driver's words, its pictures as gitagent's own images, and whether the
// call failed.
func gitagentResult(ans toolAnswer) map[string]any {
	images := []map[string]string{}
	for _, p := range ans.pictures {
		images = append(images, map[string]string{"media_type": p.mediaType, "data": p.data})
	}
	return map[string]any{"content": ans.text, "isError": ans.failed, "images": images}
}

// agentEnv is gitagent's environment: from environ, only what a program
// needs to run on each system (its path, temp and system folders,
// language), never Comm Head's settings; home as its home folder, so it
// reads no settings of the person's (~/.gitagent among them); and the key
// of the model service connector, with its address when it is not at its
// usual place, in the variables gitagent reads them from, such as
// OPENAI_API_KEY and OPENAI_BASE_URL. Windows reads a variable's name in
// any capitals, so this does too.
func agentEnv(environ []string, home, connector, address, key string) []string {
	keep := []string{"PATH", "TMPDIR", "TEMP", "TMP", "LANG", "SYSTEMROOT", "WINDIR"}
	var env []string
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		for _, k := range keep {
			if strings.EqualFold(name, k) {
				env = append(env, kv)
			}
		}
	}
	service := strings.ToUpper(connector)
	env = append(env, "HOME="+home, "USERPROFILE="+home, "APPDATA="+filepath.Join(home, "AppData", "Roaming"),
		"LOCALAPPDATA="+filepath.Join(home, "AppData", "Local"), service+"_API_KEY="+key)
	if address != "" {
		env = append(env, service+"_BASE_URL="+address)
	}
	return env
}

// scrubbedLog writes gitagent's stderr to Comm Head's log, a line at a
// time, each hidden first as text that leaves the computer is.
type scrubbedLog struct {
	lg   *log.Logger
	hide func(string) string
	mu   sync.Mutex
	part []byte
}

// Write logs each whole line of p, keeping a part line for the next write.
func (l *scrubbedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.part = append(l.part, p...)
	for {
		i := bytes.IndexByte(l.part, '\n')
		if i < 0 {
			break
		}
		l.lg.Printf("gitagent: %s", l.hide(string(l.part[:i])))
		l.part = l.part[i+1:]
	}
	return len(p), nil
}

// flush logs a last line gitagent wrote without its new line.
func (l *scrubbedLog) flush() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.part) > 0 {
		l.lg.Printf("gitagent: %s", l.hide(string(l.part)))
		l.part = nil
	}
}
