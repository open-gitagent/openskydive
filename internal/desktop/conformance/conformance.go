// The session the checks share: a driver on a real backend, talked to over
// MCP as Comm Head talks to it, and the helpers that read its answers.

// Package conformance holds the desktop driver's shared real-desktop checks.
// Each drives a real Backend through the driver's tools over MCP, as Comm
// Head will, then reads every effect back from the window, so each system's
// real-desktop test checks the same things the same way.
package conformance

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image/png"
	"io"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

const (
	// readWait is how long Read waits for a window to show what it wants:
	// an app updates a moment after an action, and a hosted runner is slow.
	readWait = 20 * time.Second
	// windowWait is how long Window waits for a window to open: a browser
	// or a Java app can take this long to start on a hosted runner.
	windowWait = 60 * time.Second
	// settle is how long a check waits before reading back that a refused
	// action did nothing, so an action that went has time to show.
	settle = 500 * time.Millisecond
)

// Session is one driver on a backend, and an MCP connection to it.
type Session struct {
	t      *testing.T
	in     io.Writer
	out    *bufio.Reader
	nextID int
}

// Answer is what one tool call answered.
type Answer struct {
	// Text is what an agent reads.
	Text string
	// IsError is set when the tool failed or refused.
	IsError bool
	// Structured is the part for Comm Head, with the action's marks.
	Structured map[string]any
	// Images are the answer's pictures, base64 PNG.
	Images []string
}

// New starts a driver on b, as its program does, and opens an MCP
// connection to it on in-memory pipes. The driver stops when the test ends.
func New(t *testing.T, b desktop.Backend) *Session {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- desktop.Serve(context.Background(), desktop.New(b, desktop.Options{}), inR, outW, "conformance")
		outW.Close()
	}()
	t.Cleanup(func() {
		inW.Close()
		outR.Close() // a reply left unread by a failed test must not hold the driver
		if err := <-done; err != nil {
			t.Errorf("stop the driver: %v", err)
		}
	})
	s := &Session{t: t, in: inW, out: bufio.NewReader(outR)}
	s.request("initialize", map[string]any{
		"protocolVersion": "2025-06-18",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "conformance", "version": "1"},
	})
	s.write(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	return s
}

// Call runs one tool and returns its answer. A call the driver refuses as a
// protocol error, such as an unknown tool, fails the test, since nothing ran.
func (s *Session) Call(tool string, args map[string]any) Answer {
	s.t.Helper()
	var r struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
			Data string `json:"data"`
		} `json:"content"`
		IsError    bool           `json:"isError"`
		Structured map[string]any `json:"structuredContent"`
	}
	raw := s.request("tools/call", map[string]any{"name": tool, "arguments": args})
	if err := json.Unmarshal(raw, &r); err != nil {
		s.t.Fatalf("%s: read the answer: %v: %s", tool, err, raw)
	}
	a := Answer{IsError: r.IsError, Structured: r.Structured}
	for _, c := range r.Content {
		switch {
		case c.Type == "text" && a.Text == "":
			a.Text = c.Text
		case c.Type == "image":
			a.Images = append(a.Images, c.Data)
		}
	}
	return a
}

// OK runs one tool that must succeed, and fails the test when it does not.
func (s *Session) OK(tool string, args map[string]any) Answer {
	s.t.Helper()
	a := s.Call(tool, args)
	if a.IsError {
		s.t.Fatalf("%s %v: %s", tool, args, a.Text)
	}
	return a
}

// Read reads the app's window with read_window until its text shows want,
// and returns that read. A want that starts with ~ is a regular expression,
// for what a plain text cannot say, such as a state among others.
func (s *Session) Read(pid int, want string) string {
	s.t.Helper()
	return s.poll(map[string]any{"pid": pid}, want)
}

// readWindow is Read for one window by its id, such as a dialog of the app.
func (s *Session) readWindow(id int64, want string) string {
	s.t.Helper()
	return s.poll(map[string]any{"window_id": id}, want)
}

// poll reads the window args name until its text shows want, within
// readWait.
func (s *Session) poll(args map[string]any, want string) string {
	s.t.Helper()
	match := func(text string) bool { return strings.Contains(text, want) }
	if re, ok := strings.CutPrefix(want, "~"); ok {
		match = regexp.MustCompile(re).MatchString
	}
	deadline := time.Now().Add(readWait)
	for {
		a := s.Call("read_window", args)
		if !a.IsError && match(a.Text) {
			return a.Text
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("read_window %v never showed %q; the last read:\n%s", args, want, a.Text)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

var (
	// snapshotID finds a read's snapshot in its first line.
	snapshotID = regexp.MustCompile(`snapshot (s\d+)`)
	// elementNum finds an element's number on its line, as in "[7] button".
	elementNum = regexp.MustCompile(`\[(\d+)\]`)
)

// Token is the token, such as s3:7, of the first line in a read's text that
// contains what and has a number. It fails the test when there is none.
func (s *Session) Token(read, what string) string {
	s.t.Helper()
	if id := snapshotID.FindStringSubmatch(read); id != nil {
		for line := range strings.SplitSeq(read, "\n") {
			if m := elementNum.FindStringSubmatch(line); m != nil && strings.Contains(line, what) {
				return id[1] + ":" + m[1]
			}
		}
	}
	s.t.Fatalf("no element %q with a token in:\n%s", what, read)
	return ""
}

// Window waits for a window whose title contains title, through
// find_windows, and returns its app's pid and its id.
func (s *Session) Window(title string) (pid int, id int64) {
	s.t.Helper()
	deadline := time.Now().Add(windowWait)
	for {
		ws, text := s.windows()
		for _, w := range ws {
			if strings.Contains(w.Title, title) {
				return w.PID, w.ID
			}
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("no window titled %q within %s:\n%s", title, windowWait, text)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// windows lists the windows as find_windows gives them, with its text.
func (s *Session) windows() ([]desktop.Window, string) {
	s.t.Helper()
	a := s.OK("find_windows", nil)
	var ws []desktop.Window
	s.decode(a.Structured["windows"], &ws)
	return ws, a.Text
}

// listed is window id as find_windows lists it now, and whether it is
// listed at all.
func (s *Session) listed(id int64) (desktop.Window, bool) {
	s.t.Helper()
	ws, _ := s.windows()
	for _, w := range ws {
		if w.ID == id {
			return w, true
		}
	}
	return desktop.Window{}, false
}

// windowNow is window id as find_windows lists it now. It fails the test
// when the window is not open.
func (s *Session) windowNow(id int64) desktop.Window {
	s.t.Helper()
	w, ok := s.listed(id)
	if !ok {
		s.t.Fatalf("window %d is not open", id)
	}
	return w
}

// decode reads part of an answer's structured content into v, through
// JSON, as Comm Head reads it.
func (s *Session) decode(part, v any) {
	s.t.Helper()
	b, err := json.Marshal(part)
	if err == nil {
		err = json.Unmarshal(b, v)
	}
	if err != nil {
		s.t.Fatalf("decode %v: %v", part, err)
	}
}

// request sends one JSON-RPC request and returns its result. An error reply
// fails the test.
func (s *Session) request(method string, params any) json.RawMessage {
	s.t.Helper()
	s.nextID++
	s.write(map[string]any{"jsonrpc": "2.0", "id": s.nextID, "method": method, "params": params})
	line, err := s.out.ReadBytes('\n')
	if err != nil {
		s.t.Fatalf("%s: no reply: %v", method, err)
	}
	var r struct {
		ID     int             `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(line, &r); err != nil {
		s.t.Fatalf("%s: read the reply: %v: %s", method, err, line)
	}
	switch {
	case r.Error != nil:
		s.t.Fatalf("%s: %s", method, r.Error.Message)
	case r.ID != s.nextID:
		s.t.Fatalf("%s: a reply to request %d, not %d", method, r.ID, s.nextID)
	}
	return r.Result
}

// write sends one JSON-RPC message as a line.
func (s *Session) write(msg map[string]any) {
	s.t.Helper()
	b, err := json.Marshal(msg)
	if err != nil {
		s.t.Fatalf("encode %v: %v", msg["method"], err)
	}
	if _, err := s.in.Write(append(b, '\n')); err != nil {
		s.t.Fatalf("send %v: %v", msg["method"], err)
	}
}

// Route is the answer's route mark: how an action reached the app
// (accessibility, keyboard, pointer or launch), or "" when nothing was done.
func Route(a Answer) string {
	r, _ := a.Structured["route"].(string)
	return r
}

// refused reports an answer that refused an action before touching
// anything: the check's refusal, with no route, since nothing was done.
func refused(a Answer) bool {
	return a.IsError && Route(a) == "" && strings.HasPrefix(a.Text, "refused, nothing done")
}

// hasState reports whether the first line of a read that contains what
// lists state, such as checked, among the states in its last brackets.
func hasState(read, what, state string) bool {
	for line := range strings.SplitSeq(read, "\n") {
		if !strings.Contains(line, what) {
			continue
		}
		i := strings.LastIndex(line, " (")
		if i < 0 || !strings.HasSuffix(line, ")") {
			return false
		}
		for s := range strings.SplitSeq(line[i+2:len(line)-1], ", ") {
			if s == state {
				return true
			}
		}
		return false
	}
	return false
}

// submittedCount matches the count a fixture's Submit button keeps.
var submittedCount = regexp.MustCompile(`"submitted (\d+)"`)

// submissions is how many times a fixture's Submit button was pressed, as a
// read shows it: "submitted 3", or 0 while it says "not submitted".
func submissions(read string) int {
	m := submittedCount.FindStringSubmatch(read)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// PNGSize decodes a base64 PNG picture from an answer and returns its width
// and height.
func PNGSize(t *testing.T, b64 string) (int, int) {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		t.Fatalf("decode the picture: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("decode the picture: %v", err)
	}
	return img.Bounds().Dx(), img.Bounds().Dy()
}
