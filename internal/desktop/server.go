// The MCP conversation on the driver's stdin and stdout: one JSON-RPC message
// per line, tool calls run one at a time.

package desktop

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"slices"
	"sync"
)

// maxMessage is the longest line read from stdin.
const maxMessage = 16 << 20

// errTooLong is a message longer than maxMessage, refused on its own.
var errTooLong = fmt.Errorf("the message is longer than %d MiB", maxMessage>>20)

// inLine is one line read from stdin, or one too long to read.
type inLine struct {
	text    []byte
	tooLong bool
}

// mcpVersions are the MCP versions the driver speaks, newest first.
var mcpVersions = []string{"2025-06-18", "2025-03-26", "2024-11-05"}

// message is one JSON-RPC message from the client.
type message struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
}

// rpcError is a JSON-RPC error: a code and what went wrong.
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// pendingCall is one tools/call waiting for its turn or running.
type pendingCall struct {
	id     json.RawMessage
	name   string
	args   json.RawMessage
	ctx    context.Context
	cancel context.CancelFunc
}

// Serve answers MCP on in and out until in ends, or until ctx is done, when
// it stops at once and returns nil.
//
// Tool calls run one at a time, in the order they came: a desktop has one
// pointer and one keyboard, so two actions must never mix. Everything else
// (the handshake, the tool list, a cancellation) is answered at once, even
// while a call runs, so a cancel can stop a call that is still going.
func Serve(ctx context.Context, d *Driver, in io.Reader, out io.Writer, version string) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()

	var writing sync.Mutex
	write := func(v any) bool {
		b, err := json.Marshal(v)
		if err != nil {
			return false
		}
		writing.Lock()
		defer writing.Unlock()
		_, _ = out.Write(append(b, '\n'))
		return true
	}
	fail := func(id json.RawMessage, code int, msg string) {
		if len(id) == 0 {
			id = json.RawMessage("null")
		}
		write(map[string]any{"jsonrpc": "2.0", "id": id, "error": rpcError{Code: code, Message: msg}})
	}
	reply := func(id json.RawMessage, result any) {
		// An answer that cannot be encoded still gets a reply, so the client
		// never waits for one that will not come.
		if !write(map[string]any{"jsonrpc": "2.0", "id": id, "result": result}) {
			fail(id, -32603, "the answer could not be encoded")
		}
	}

	var mu sync.Mutex
	pending := map[string]*pendingCall{} // by request id, so a cancel finds its call
	run := func(c *pendingCall) {
		if c.ctx.Err() != nil {
			fail(c.id, -32800, "cancelled")
		} else if res, err := callSafely(c.ctx, d, c.name, c.args); err != nil {
			fail(c.id, -32602, err.Error())
		} else {
			reply(c.id, res)
		}
		c.cancel()
		mu.Lock()
		delete(pending, string(c.id))
		mu.Unlock()
	}

	queue := make(chan *pendingCall, 64)
	var worker sync.WaitGroup
	worker.Go(func() {
		for c := range queue {
			run(c)
		}
	})
	defer func() {
		stop() // cancels every waiting and running call
		close(queue)
		worker.Wait()
	}()

	// Lines are read on their own goroutine, so a stop is seen even while
	// nothing comes in. That goroutine may stay blocked on in after Serve
	// returns; the program is ending then.
	lines := make(chan inLine)
	readErr := make(chan error, 1)
	go func() {
		r := bufio.NewReaderSize(in, 64<<10)
		for {
			text, err := readLine(r)
			if err != nil && !errors.Is(err, errTooLong) {
				if errors.Is(err, io.EOF) {
					err = nil
				}
				readErr <- err
				close(lines)
				return
			}
			select {
			case lines <- inLine{text: text, tooLong: err != nil}:
			case <-ctx.Done():
				return
			}
		}
	}()
	for {
		var line []byte
		select {
		case <-ctx.Done():
			return nil
		case l, ok := <-lines:
			if !ok {
				return <-readErr
			}
			if l.tooLong {
				fail(nil, -32600, errTooLong.Error())
				continue
			}
			line = l.text
		}
		var m message
		if err := json.Unmarshal(line, &m); err != nil {
			fail(nil, -32700, "parse error")
			continue
		}
		if m.Method == "" {
			continue // a response: the driver asks the client nothing
		}
		notification := len(m.ID) == 0
		switch m.Method {
		case "initialize":
			var p struct {
				ProtocolVersion string `json:"protocolVersion"`
			}
			_ = json.Unmarshal(m.Params, &p)
			v := mcpVersions[0]
			if slices.Contains(mcpVersions, p.ProtocolVersion) {
				v = p.ProtocolVersion
			}
			reply(m.ID, map[string]any{
				"protocolVersion": v,
				"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
				"serverInfo":      map[string]string{"name": "desktop-driver", "version": version},
			})
		case "ping":
			reply(m.ID, map[string]any{})
		case "tools/list":
			reply(m.ID, map[string]any{"tools": d.listing()})
		case "tools/call":
			if notification {
				continue // nobody waits for its answer, so it is not run, nor answered
			}
			var p struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if err := json.Unmarshal(m.Params, &p); err != nil || p.Name == "" {
				fail(m.ID, -32602, "tools/call needs a tool name")
				continue
			}
			callCtx, cancel := context.WithCancel(ctx)
			c := &pendingCall{id: m.ID, name: p.Name, args: p.Arguments, ctx: callCtx, cancel: cancel}
			mu.Lock()
			pending[string(m.ID)] = c
			mu.Unlock()
			select {
			case queue <- c:
			default:
				mu.Lock()
				delete(pending, string(m.ID))
				mu.Unlock()
				cancel()
				fail(m.ID, -32000, "too many calls waiting")
			}
		case "notifications/cancelled":
			var p struct {
				RequestID json.RawMessage `json:"requestId"`
			}
			_ = json.Unmarshal(m.Params, &p)
			mu.Lock()
			if c := pending[string(p.RequestID)]; c != nil {
				c.cancel()
			}
			mu.Unlock()
		default:
			if !notification {
				fail(m.ID, -32601, "method not found: "+m.Method)
			}
		}
	}
}

// callSafely runs one tool call. A panic in it, as on an odd tree a
// backend gives, is answered as that call's failure, with its stack on
// stderr, which Comm Head logs, so it does not end the driver and every
// call queued behind it.
func callSafely(ctx context.Context, d *Driver, name string, args json.RawMessage) (res map[string]any, err error) {
	defer func() {
		if p := recover(); p != nil {
			fmt.Fprintf(os.Stderr, "desktop-driver: %s panicked: %v\n%s", name, p, debug.Stack())
			text := fmt.Sprintf("%s failed inside the driver: %v", name, p)
			res, err = map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": true}, nil
		}
	}()
	return d.call(ctx, name, args)
}

// readLine reads one line from r, without its line break ("\n" or
// "\r\n"). A line longer than maxMessage is read to its end and dropped,
// with errTooLong, so the line after it is read whole. A last line with
// no line break is given too; then io.EOF.
func readLine(r *bufio.Reader) ([]byte, error) {
	var line []byte
	long := false
	for {
		part, err := r.ReadSlice('\n')
		if !long && len(line)+len(bytes.TrimSuffix(part, []byte("\n"))) > maxMessage {
			long, line = true, nil
		}
		if !long {
			line = append(line, part...)
		}
		switch {
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case long:
			return nil, errTooLong
		case err != nil && len(line) == 0:
			return nil, err
		}
		return bytes.TrimSuffix(bytes.TrimSuffix(line, []byte("\n")), []byte("\r")), nil
	}
}
