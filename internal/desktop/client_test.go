// A test client that talks to the driver the way Comm Head will: MCP messages,
// one JSON line each, over the driver's stdin and stdout.

package desktop

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"testing"
)

// client is one MCP connection to a driver running in the test.
type client struct {
	t      *testing.T
	in     io.WriteCloser
	out    *bufio.Scanner
	nextID int
}

// toolResult is what a tool call answered.
type toolResult struct {
	Content []struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		MimeType string `json:"mimeType"`
		Data     string `json:"data"`
	} `json:"content"`
	IsError    bool           `json:"isError"`
	Structured map[string]any `json:"structuredContent"`
}

// text is the first text part of a tool's answer, what an agent reads.
func (r toolResult) text() string {
	for _, c := range r.Content {
		if c.Type == "text" {
			return c.Text
		}
	}
	return ""
}

// images counts the pictures in a tool's answer.
func (r toolResult) images() int {
	n := 0
	for _, c := range r.Content {
		if c.Type == "image" && c.MimeType == "image/png" && c.Data != "" {
			n++
		}
	}
	return n
}

// rpcReply is one answer from the driver: a result or an error.
type rpcReply struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

// serveFake starts a driver on backend b with the default options and
// returns a client to it. The driver stops when the test ends.
func serveFake(t *testing.T, b Backend) *client {
	t.Helper()
	return serveFakeWith(t, b, Options{})
}

// serveFakeWith starts a driver on backend b with options o.
func serveFakeWith(t *testing.T, b Backend, o Options) *client {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- Serve(context.Background(), New(b, o), inR, outW, "test")
		outW.Close()
	}()
	t.Cleanup(func() {
		inW.Close()
		if err := <-done; err != nil {
			t.Errorf("serve: %v", err)
		}
	})
	return &client{t: t, in: inW, out: bufio.NewScanner(outR)}
}

// request sends one JSON-RPC request and returns the driver's reply.
func (c *client) request(method string, params any) rpcReply {
	c.t.Helper()
	c.send(method, params)
	return c.reply()
}

// send sends one JSON-RPC request without waiting for its reply, and
// returns its id.
func (c *client) send(method string, params any) int {
	c.t.Helper()
	c.nextID++
	c.write(map[string]any{"jsonrpc": "2.0", "id": c.nextID, "method": method, "params": params})
	return c.nextID
}

// notify sends a JSON-RPC notification, which has no id and gets no reply.
func (c *client) notify(method string, params any) {
	c.t.Helper()
	c.write(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

// write sends one message as a line.
func (c *client) write(msg map[string]any) {
	c.t.Helper()
	b, err := json.Marshal(msg)
	if err != nil {
		c.t.Fatal(err)
	}
	if _, err := c.in.Write(append(b, '\n')); err != nil {
		c.t.Fatalf("send %v: %v", msg["method"], err)
	}
}

// reply reads the driver's next reply.
func (c *client) reply() rpcReply {
	c.t.Helper()
	if !c.out.Scan() {
		c.t.Fatalf("no reply: %v", c.out.Err())
	}
	var r rpcReply
	if err := json.Unmarshal(c.out.Bytes(), &r); err != nil {
		c.t.Fatalf("reply: %v: %s", err, c.out.Bytes())
	}
	return r
}

// result decodes a reply to tools/call.
func (c *client) result(r rpcReply) toolResult {
	c.t.Helper()
	if r.Error != nil {
		c.t.Fatalf("tools/call: %s", r.Error.Message)
	}
	var res toolResult
	if err := json.Unmarshal(r.Result, &res); err != nil {
		c.t.Fatalf("tool result: %v", err)
	}
	return res
}

// rawJSON passes hand-written JSON arguments through to a tool unchanged.
func rawJSON(s string) json.RawMessage { return json.RawMessage(s) }

// tool calls one tool and returns its answer, failing the test if the call
// itself was refused as a protocol error.
func (c *client) tool(name string, args any) toolResult {
	c.t.Helper()
	return c.result(c.request("tools/call", map[string]any{"name": name, "arguments": args}))
}
