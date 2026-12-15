// Tests for Driver: starting the driver, calls and their replies,
// cancelling, restarting and stopping, against a pretend driver.

package commhead

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/runner"
)

// TestMain runs the test program as the pretend driver when it is started
// as one ("pretend-driver <mode> <file>"), as the pretend gitagent
// ("pretend-gitagent <script> <record> --ipc"), and as the tests
// otherwise.
func TestMain(m *testing.M) {
	if len(os.Args) == 4 && os.Args[1] == "pretend-driver" {
		pretendDriver(os.Args[2], os.Args[3])
		os.Exit(0)
	}
	if len(os.Args) >= 4 && os.Args[1] == "pretend-gitagent" {
		pretendGitagent(os.Args[2], os.Args[3])
		os.Exit(0)
	}
	// Built with -race, a program sleeps a second before it exits; the
	// pretend driver must not, or it would miss every stop limit.
	os.Setenv("GORACE", "atexit_sleep_ms=0")
	os.Exit(m.Run())
}

// pastedKey is what the person typed into the Body field the pretend
// driver captures when stopped: a key, in a field the screen does not mark
// as a password.
const pastedKey = "ghp_R2d2C3poBb8Leia0Luke9Han"

// shownKey and shownCard are what the screen shows around the Title field
// the pretend driver captures: a token and a card number, in its evidence
// and in the other ways to find it.
const (
	shownKey  = "ghp_Ch3wbaccaYodaObiWan0Vader"
	shownCard = "4111 1111 1111 1111"
)

// titleEvidence is the evidence the pretend driver gives with the Title
// field: an outline longer than a captured action may hold, a secret
// within what is kept of it, and more changes than it may hold, secrets
// among them.
func titleEvidence() map[string]any {
	changes := []string{`~ textbox "Title": "" → "Report"`, `+ text "Token ` + shownKey + `"`, `+ text "Card ` + shownCard + `"`}
	for i := len(changes); i < protocol.MaxChanges+5; i++ {
		changes = append(changes, fmt.Sprintf(`+ text "line %d"`, i))
	}
	return map[string]any{
		"around":  `form "Notes"` + "\n" + `  textbox "Title"` + "\n" + `  text "Key ` + shownKey + `"` + "\n" + strings.Repeat("é", protocol.MaxAround),
		"changes": changes,
	}
}

// pretendDriver is a small MCP server on stdin and stdout that stands in
// for desktop-driver. It writes to the file at record the name of every
// tool call it gets, "start" as it starts and "bye" when its stdin ends,
// one per line, so a test can follow it across restarts. As it starts it
// writes a warning to stderr, as a real driver may.
//
// It lists one tool, "echo", as tools/list asks. Its tools: "echo" answers
// with its arguments; "wait" answers only once
// cancelled, with the error the real driver gives; "cancelled" answers
// "yes" when the last "wait" was cancelled; "env" answers with every
// variable of its environment whose name starts COMMHEAD_, in any
// capitals; "crash" writes why to stderr and exits with code 3; "die"
// exits with code 4, saying nothing; "panic" writes a panic and its stack
// and exits with code 2; "read_screen" answers with the window list and
// screenPicture.
//
// Its modes: "answer" behaves; "no-screenshots" answers "read_screen"
// with no picture, as a driver with screenshots turned off; "silent"
// never answers the hello;
// "refuses-hello" answers it with an error; "fails-at-start" writes why to
// stderr and exits with code 1 before any hello; "stubborn" keeps running
// after its stdin ends; "refuses-recording" refuses start_recording, as a
// system that will not tell the person's input; "capture-stops" captures
// its two actions, then says the capture stopped, as the real driver does
// when the system stops telling it, and refuses a second start_recording,
// as its recording still runs.
func pretendDriver(mode, record string) {
	rec, err := os.OpenFile(record, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	fmt.Fprintln(rec, "start")
	if mode == "fails-at-start" {
		fmt.Fprintln(os.Stderr, "desktop-driver: no desktop backend for this system yet")
		os.Exit(1)
	}
	out := json.NewEncoder(os.Stdout)
	answer := func(id json.RawMessage, result any) {
		out.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	}
	textResult := func(s string) any {
		return map[string]any{"content": []any{map[string]string{"type": "text", "text": s}}}
	}
	var waitID string
	// browsersAsked is a find_browsers call waiting behind a wait, as the
	// real driver takes its calls one at a time; "" for none.
	var browsersAsked json.RawMessage
	var cancelled []string
	var recording, stopped bool
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
				RequestID json.RawMessage `json:"requestId"`
			} `json:"params"`
		}
		if json.Unmarshal(in.Bytes(), &m) != nil {
			continue
		}
		switch m.Method {
		case "initialize":
			switch mode {
			case "silent":
			case "refuses-hello":
				out.Encode(map[string]any{"jsonrpc": "2.0", "id": m.ID,
					"error": map[string]any{"code": -32602, "message": "this protocol version is not spoken"}})
			default:
				answer(m.ID, map[string]any{"protocolVersion": mcpVersion, "serverInfo": map[string]string{"name": "pretend"}})
				// A warning written as it starts reaches Comm Head through
				// stderr, a pipe of its own, so it can arrive after the
				// answer to the hello: written a moment after, and before
				// the next call is read, it always does.
				time.Sleep(10 * time.Millisecond)
				fmt.Fprintln(os.Stderr, "desktop-driver: a warning as it starts")
			}
		case "tools/list":
			answer(m.ID, map[string]any{"tools": []any{map[string]any{"name": "echo", "description": "Answers with its arguments.",
				"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"text": map[string]string{"type": "string"}}}},
				map[string]any{"name": "start_recording", "description": "Start recording.", "inputSchema": map[string]any{"type": "object"}}}})
		case "tools/call":
			fmt.Fprintln(rec, m.Params.Name)
			switch m.Params.Name {
			case "echo":
				answer(m.ID, textResult(string(m.Params.Arguments)))
			case "wait":
				waitID = string(m.ID)
			case "cancelled":
				answer(m.ID, textResult(map[bool]string{true: "yes", false: "no"}[slices.Contains(cancelled, waitID)]))
			case "env":
				var found []string
				for _, kv := range os.Environ() {
					if strings.HasPrefix(strings.ToUpper(kv), "COMMHEAD_") {
						found = append(found, kv)
					}
				}
				answer(m.ID, textResult(strings.Join(found, " ")))
			case "crash":
				fmt.Fprintln(os.Stderr, "the pretend driver crashed")
				os.Exit(3)
			case "die":
				os.Exit(4)
			case "find_browsers":
				if waitID != "" && !slices.Contains(cancelled, waitID) {
					browsersAsked = m.ID
					break
				}
				answer(m.ID, map[string]any{"content": []any{map[string]string{"type": "text", "text": "1 browser"}},
					"structuredContent": map[string]any{"browsers": []string{"edge"}}})
			case "find_windows":
				answer(m.ID, map[string]any{"content": []any{map[string]string{"type": "text", "text": "0 windows"}},
					"structuredContent": map[string]any{"windows": []any{}}})
			case "start_recording":
				if mode == "refuses-recording" || (mode == "capture-stops" && recording) {
					answer(m.ID, map[string]any{"content": []any{map[string]string{"type": "text",
						"text": "start recording: the system refuses to tell the person's presses and keys"}}, "isError": true})
					break
				}
				recording, stopped = true, false
				answer(m.ID, textResult("recording"))
			case "read_recording":
				// Two actions as soon as it starts; once stopped, the field
				// the person was still in. A driver that has no recording,
				// as one just restarted, says so, as the real one does.
				if !recording && !stopped {
					answer(m.ID, map[string]any{"content": []any{map[string]string{"type": "text", "text": "no recording: start one with start_recording"}}, "isError": true})
					break
				}
				var a struct{ After int }
				json.Unmarshal(m.Params.Arguments, &a)
				all := []map[string]any{
					{"seq": 1, "kind": "click", "target": map[string]any{"window": "Notes", "role": "button", "name": "Save"}, "matches": 1},
					{"seq": 2, "kind": "set", "target": map[string]any{"window": "Notes", "role": "textbox", "name": "Title", "label": "Title, not " + shownKey,
						"placeholder": "such as " + shownCard, "text": "Report " + shownKey, "near": []string{"Save", "Card " + shownCard, "Body"}},
						"matches": 1, "value": "Report", "evidence": titleEvidence()},
				}
				if stopped {
					all = append(all, map[string]any{"seq": 3, "kind": "set", "target": map[string]any{"window": "Notes", "role": "textbox", "name": "Body"}, "matches": 1, "value": pastedKey},
						map[string]any{"seq": 4, "kind": "excel", "target": map[string]any{"window": "lines - Excel", "app": "EXCEL"},
							"excel": map[string]any{"workbook": "lines.xlsx", "do": "insert_row", "cells": []map[string]any{{"column": "Note", "value": pastedKey}}}})
				}
				if a.After >= len(all) && recording && mode == "capture-stops" {
					answer(m.ID, map[string]any{"content": []any{map[string]string{"type": "text",
						"text": "the recording stopped capturing: the system stopped telling the person's presses and keys"}}, "isError": true})
					break
				}
				if a.After >= len(all) && recording {
					time.Sleep(50 * time.Millisecond)
				}
				got := all[min(a.After, len(all)):]
				answer(m.ID, map[string]any{"content": []any{map[string]string{"type": "text", "text": "captured"}},
					"structuredContent": map[string]any{"captured": got, "next": len(all)}})
			case "stop_recording":
				recording, stopped = false, true
				answer(m.ID, textResult("stopped"))
			case "panic":
				fmt.Fprint(os.Stderr, "panic: boom\n\ngoroutine 1 [running]:\nmain.main()\n\t/src/main.go:12 +0x1d\n")
				os.Exit(2)
			case "read_screen":
				// The window list, then the picture, as the driver answers;
				// in mode "no-screenshots" no picture, and why.
				text := map[string]string{"type": "text", "text": "screen 1920x1080\nNotes"}
				if mode == "no-screenshots" {
					answer(m.ID, map[string]any{"content": []any{text}, "structuredContent": map[string]any{"screenshot": "off"}})
					break
				}
				answer(m.ID, map[string]any{"content": []any{text,
					map[string]string{"type": "image", "data": base64.StdEncoding.EncodeToString(screenPicture), "mimeType": "image/png"}}})
			}
		case "notifications/cancelled":
			cancelled = append(cancelled, string(m.Params.RequestID))
			out.Encode(map[string]any{"jsonrpc": "2.0", "id": m.Params.RequestID,
				"error": map[string]any{"code": -32800, "message": "cancelled"}})
			if browsersAsked != nil && string(m.Params.RequestID) == waitID {
				answer(browsersAsked, map[string]any{"content": []any{map[string]string{"type": "text", "text": "1 browser"}},
					"structuredContent": map[string]any{"browsers": []string{"edge"}}})
				browsersAsked = nil
			}
		}
	}
	fmt.Fprintln(rec, "bye")
	if mode == "stubborn" {
		time.Sleep(time.Hour)
	}
}

// quick is the timing the tests run with: short enough for a test, long
// enough for a slow CI computer to start a program.
var quick = timing{hello: 5 * time.Second, stop: 300 * time.Millisecond, quiet: 100 * time.Millisecond,
	restart: func(time.Duration, time.Duration) time.Duration { return 20 * time.Millisecond }}

// pretend starts a Driver on the pretend driver in mode, with timing tm, and
// stops it when the test ends. It returns the Driver and the file the
// pretend driver keeps its record in.
func pretend(t *testing.T, mode string, tm timing) (*Driver, string) {
	t.Helper()
	record := filepath.Join(t.TempDir(), "record")
	d := startDriver([]string{os.Args[0], "pretend-driver", mode, record}, "test", log.New(io.Discard, "", 0), tm)
	t.Cleanup(func() { stopsWithin(t, d, 15*time.Second) })
	return d, record
}

// recorded is what the pretend driver wrote to its record, a word per line.
func recorded(t *testing.T, record string) string {
	t.Helper()
	b, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(strings.Fields(string(b)), " ")
}

// call makes one tool call that must succeed within 10 seconds, and
// returns the first text of its result.
func call(t *testing.T, d *Driver, tool string, args any) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := d.Call(ctx, tool, args)
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(res, &r); err != nil || len(r.Content) == 0 {
		t.Fatalf("%s answered %s: %v", tool, res, err)
	}
	return r.Content[0].Text
}

// eventually waits up to 10 seconds for ok to hold, and fails the test
// with what as the reason when it never does.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); {
		if time.Now().After(end) {
			t.Fatalf("after 10s: %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// stopsWithin calls Stop and fails the test if it has not returned within
// limit.
func stopsWithin(t *testing.T, d *Driver, limit time.Duration) {
	t.Helper()
	stopped := make(chan struct{})
	go func() { d.Stop(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(limit):
		t.Fatalf("Stop had not returned after %s", limit)
	}
}

// TestACallReachesTheDriverAndItsAnswerComesBack checks that Call waits
// for the driver to start and say hello, sends the tool call, and returns
// the driver's answer exactly as it sent it, and that the driver is then
// running.
func TestACallReachesTheDriverAndItsAnswerComesBack(t *testing.T) {
	d, _ := pretend(t, "answer", quick)
	if got := call(t, d, "echo", map[string]any{"text": "hello"}); got != `{"text":"hello"}` {
		t.Errorf("the driver answered %q", got)
	}
	if state, why := d.State(); state != "running" || why != "" {
		t.Errorf("state %q, %q; want running", state, why)
	}
}

// TestACrashFailsEveryWaitingCallOnceAndTheDriverComesBack checks that when
// the driver exits, every call it had and had not answered fails with
// runner.ErrDriverStopped and the driver's own reason, that none is sent
// again, and that a call made right after waits for the driver's next
// start.
func TestACrashFailsEveryWaitingCallOnceAndTheDriverComesBack(t *testing.T) {
	d, record := pretend(t, "answer", quick)
	call(t, d, "echo", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	waiting := make(chan error, 1)
	go func() {
		_, err := d.Call(ctx, "wait", nil)
		waiting <- err
	}()
	eventually(t, "the driver got the call that waits", func() bool {
		return strings.HasSuffix(recorded(t, record), "wait")
	})
	_, err := d.Call(ctx, "crash", nil)
	for _, err := range []error{err, <-waiting} {
		if !errors.Is(err, runner.ErrDriverStopped) || !strings.Contains(err.Error(), "the pretend driver crashed (exit status 3)") {
			t.Errorf("a call the driver had when it crashed: %v", err)
		}
	}
	call(t, d, "echo", "again")
	if got := recorded(t, record); got != "start echo wait crash start echo" {
		t.Errorf("the driver's record %q; want each call once, the echo after its restart", got)
	}
}

// TestWhyTheDriverStoppedIsItsOwnReason checks that the reason given for a
// stopped driver is what it said last, with its exit code; for a panic,
// the panic's first line rather than its stack; and never a warning it
// wrote as it started.
func TestWhyTheDriverStoppedIsItsOwnReason(t *testing.T) {
	d, _ := pretend(t, "answer", quick)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for tool, want := range map[string]string{
		"crash": "the pretend driver crashed (exit status 3)",
		"die":   "exit status 4",
		"panic": "panic: boom (exit status 2)",
	} {
		_, err := d.Call(ctx, tool, nil)
		if !errors.Is(err, runner.ErrDriverStopped) || !strings.HasSuffix(err.Error(), ": "+want) {
			t.Errorf("%s: %v; want the reason %q", tool, err, want)
		}
	}
}

// TestADriverThatNeverSaysHelloIsNeverRunning checks that a driver that
// does not answer the hello stays starting, is then stopped with the
// reason, and that a call waiting for it ends with runner.ErrNotSent and
// that reason, never sent.
func TestADriverThatNeverSaysHelloIsNeverRunning(t *testing.T) {
	tm := quick
	tm.hello = 200 * time.Millisecond
	d, record := pretend(t, "silent", tm)
	if state, _ := d.State(); state != "starting" {
		t.Errorf("state %q at first; want starting", state)
	}
	eventually(t, "the silent driver stopped with why", func() bool {
		_, why := d.State()
		return why == "it did not answer the hello within 200ms"
	})
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	_, err := d.Call(ctx, "echo", nil)
	if !errors.Is(err, runner.ErrNotSent) || !strings.Contains(err.Error(), "did not answer the hello") {
		t.Errorf("a call to a silent driver: %v", err)
	}
	if strings.Contains(recorded(t, record), "echo") {
		t.Errorf("the silent driver got the call: %q", recorded(t, record))
	}
}

// TestADriverThatRefusesTheHelloSaysWhy checks that a driver that answers
// the hello with an error is stopped with that error as the reason.
func TestADriverThatRefusesTheHelloSaysWhy(t *testing.T) {
	d, _ := pretend(t, "refuses-hello", quick)
	eventually(t, "the driver stopped with its refusal", func() bool {
		_, why := d.State()
		return why == "it refused the hello: the driver answered with an error: this protocol version is not spoken"
	})
}

// TestACallItsCallerGaveUpOnIsCancelled checks that a call whose context
// ends before the driver answers returns the context's error, that the
// driver is told to cancel that call, and that the driver keeps running.
func TestACallItsCallerGaveUpOnIsCancelled(t *testing.T) {
	d, record := pretend(t, "answer", quick)
	call(t, d, "echo", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := d.Call(ctx, "wait", nil); !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, runner.ErrNotSent) {
		t.Fatalf("a call given up on: %v", err)
	}
	if got := call(t, d, "cancelled", nil); got != "yes" {
		t.Error("the driver was not told to cancel the call")
	}
	if got := recorded(t, record); got != "start echo wait cancelled" {
		t.Errorf("the driver's record %q; want one start getting all three", got)
	}
}

// TestACallWhoseCallerHasGivenUpIsNotSent checks that a call whose context
// has ended already fails with runner.ErrNotSent and never reaches the
// driver.
func TestACallWhoseCallerHasGivenUpIsNotSent(t *testing.T) {
	d, record := pretend(t, "answer", quick)
	call(t, d, "echo", nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := d.Call(ctx, "echo", "late"); !errors.Is(err, runner.ErrNotSent) {
		t.Errorf("a call given up on before it was sent: %v", err)
	}
	if got := recorded(t, record); got != "start echo" {
		t.Errorf("the driver's record %q; want the first echo alone", got)
	}
}

// TestTheDriverDoesNotGetCommHeadsSettings checks that the driver's
// environment holds none of Comm Head's own settings, the access token and
// the vaults' secret keys among them, in any capitals.
func TestTheDriverDoesNotGetCommHeadsSettings(t *testing.T) {
	t.Setenv("COMMHEAD_TOKEN", "s3cret")
	t.Setenv("COMMHEAD_AZURE_CLIENT_SECRET", "s3cret~value")
	t.Setenv("COMMHEAD_AWS_SECRET_ACCESS_KEY", "aws-s3cret")
	t.Setenv("commhead_addr", "0.0.0.0:8080")
	t.Setenv("DRIVER_VERIFY", "required")
	d, _ := pretend(t, "answer", quick)
	if got := call(t, d, "env", nil); got != "" {
		t.Errorf("the driver got %q", got)
	}
}

// TestStopStopsTheDriverCleanlyAndForGood checks that Stop closes the
// driver's stdin, so it exits by itself, returns once it has, leaves it
// stopped by Comm Head, and that a later call fails at once with
// runner.ErrNotSent.
func TestStopStopsTheDriverCleanlyAndForGood(t *testing.T) {
	d, record := pretend(t, "answer", quick)
	call(t, d, "echo", nil)
	stopsWithin(t, d, 3*time.Second)
	if got := recorded(t, record); got != "start echo bye" {
		t.Errorf("the driver's record %q; want it to see its stdin end", got)
	}
	if state, why := d.State(); state != "stopped" || why != "Comm Head stopped it" {
		t.Errorf("after Stop: %q, %q", state, why)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	began := time.Now()
	if _, err := d.Call(ctx, "echo", nil); !errors.Is(err, runner.ErrNotSent) || time.Since(began) > time.Second {
		t.Errorf("a call after Stop: %v, after %s", err, time.Since(began))
	}
}

// TestADriverThatWillNotExitIsKilled checks that a driver still running
// after its stdin ended is killed once the stop limit has passed, so Stop
// never waits on it.
func TestADriverThatWillNotExitIsKilled(t *testing.T) {
	d, _ := pretend(t, "stubborn", quick)
	call(t, d, "echo", nil)
	stopsWithin(t, d, 5*time.Second)
}

// TestADriverThatFailsAtStartSaysWhy checks that a driver that exits as it
// starts is stopped with the last line it wrote and its exit code, as a
// Mac shows before its backend is moved in, and is started again.
func TestADriverThatFailsAtStartSaysWhy(t *testing.T) {
	d, record := pretend(t, "fails-at-start", quick)
	want := "desktop-driver: no desktop backend for this system yet (exit status 1)"
	eventually(t, "the driver stopped with its own words", func() bool {
		state, why := d.State()
		return state == "stopped" && why == want
	})
	eventually(t, "the driver started again", func() bool {
		return strings.Count(recorded(t, record), "start") >= 2
	})
}

// TestTheDriverListsItsTools checks that Tools gives the driver's tools as
// it lists them, each with its name, description and input schema, for the
// agent to be offered, without the recording tools, which are the
// person's.
func TestTheDriverListsItsTools(t *testing.T) {
	d, _ := pretend(t, "answer", quick)
	tools, err := d.Tools(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 1 || tools[0].Name != "echo" || tools[0].Description != "Answers with its arguments." ||
		!strings.Contains(string(tools[0].InputSchema), `"text"`) {
		t.Errorf("tools %+v", tools)
	}
}
