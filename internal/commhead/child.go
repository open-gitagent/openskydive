// One start of the driver as a child process: its hello, its calls and
// their replies, cancelling a call its caller gave up on, stopping it, and
// why it exited.

package commhead

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/open-gitagent/openskydive/internal/runner"
)

// mcpVersion is the MCP version Comm Head asks the driver to speak.
const mcpVersion = "2025-06-18"

// maxReply is the longest line read from the driver. An answer with a
// screenshot is a few MiB of base64.
const maxReply = 64 << 20

// reply is one answer from the driver: a result, or an error.
type reply struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// child is one start of the driver: its stdin, the calls it has not
// answered yet, and, once it has exited, why.
type child struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	out    *os.File // the read end of its stdout
	stderr *stderrLog

	write sync.Mutex // one line at a time on its stdin

	mu      sync.Mutex
	next    int64
	waiting map[string]chan reply // by request id
	gone    bool                  // set once it has exited
	why     string                // why it exited, set with gone

	read   chan struct{} // closed when reading its stdout has ended
	exited chan struct{} // closed once it has exited and every call failed
}

// driverEnv is Comm Head's environment without Comm Head's own settings
// (COMMHEAD_…), for the driver: the access token must reach neither the
// driver nor the apps it opens, which get the driver's environment in
// turn. Windows reads a variable's name in any capitals, so this does too.
func driverEnv(environ []string) []string {
	return slices.DeleteFunc(slices.Clone(environ), func(kv string) bool {
		return strings.HasPrefix(strings.ToUpper(kv), "COMMHEAD_")
	})
}

// startChild starts the driver with command and the environment env: its
// replies are read from its stdout, and what it writes to stderr goes to
// lg.
func startChild(command, env []string, lg *log.Logger) (*child, error) {
	// Its stdout is a pipe of our own, not StdoutPipe, so waiting for the
	// driver to exit never waits on reading it.
	r, w, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("make the driver's stdout: %w", err)
	}
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Env = env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		r.Close()
		w.Close()
		return nil, fmt.Errorf("make the driver's stdin: %w", err)
	}
	c := &child{cmd: cmd, stdin: stdin, out: r, stderr: &stderrLog{log: lg},
		waiting: map[string]chan reply{}, read: make(chan struct{}), exited: make(chan struct{})}
	cmd.Stdout = w
	cmd.Stderr = c.stderr
	// An app the driver starts may keep its stderr open after the driver
	// exits; Wait then stops waiting for it after a second.
	cmd.WaitDelay = time.Second
	err = cmd.Start()
	w.Close() // the driver has its own copy
	if err != nil {
		r.Close()
		return nil, fmt.Errorf("start the driver %s: %w", command[0], err)
	}
	lg.Printf("the driver started (pid %d)", cmd.Process.Pid)
	go c.readReplies(lg)
	go c.wait()
	return c, nil
}

// readReplies hands each reply the driver writes to the call waiting for
// it, until its stdout ends. A line too long to read leaves the driver of
// no more use, so it is killed and started again.
func (c *child) readReplies(lg *log.Logger) {
	defer close(c.read)
	sc := bufio.NewScanner(c.out)
	sc.Buffer(make([]byte, 64<<10), maxReply)
	for sc.Scan() {
		var m struct {
			ID json.RawMessage `json:"id"`
			reply
		}
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			lg.Printf("the driver wrote a line that is not JSON: %.120s", sc.Bytes())
			continue
		}
		c.mu.Lock()
		ch := c.waiting[string(m.ID)]
		delete(c.waiting, string(m.ID))
		c.mu.Unlock()
		if ch != nil {
			ch <- m.reply
		}
	}
	if err := sc.Err(); err != nil && !errors.Is(err, os.ErrClosed) {
		lg.Printf("read the driver's replies: %v; killing it", err)
		c.cmd.Process.Kill()
	}
}

// wait waits for the driver to exit, then fails every call it did not
// answer and notes why it exited: its own reason from stderr, and its exit
// code.
func (c *child) wait() {
	err := c.cmd.Wait()
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil // it exited cleanly; only an app it started held its stderr
	}
	// Replies written just before it exited are still read. An app the
	// driver started may hold its stdout open, so reading stops after a
	// second.
	select {
	case <-c.read:
	case <-time.After(time.Second):
		c.out.Close()
		<-c.read
	}
	c.out.Close()
	why := c.stderr.reason()
	switch {
	case why != "" && err != nil:
		why += " (" + err.Error() + ")"
	case err != nil:
		why = err.Error()
	case why == "":
		why = "it exited"
	}
	c.mu.Lock()
	c.gone, c.why = true, why
	for id, ch := range c.waiting {
		delete(c.waiting, id)
		close(ch)
	}
	c.mu.Unlock()
	close(c.exited)
}

// whyExited is why the driver exited, once it has.
func (c *child) whyExited() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.why
}

// hello says hello to the driver as MCP asks, before any call: initialize,
// then notifications/initialized.
func (c *child) hello(ctx context.Context, build string) error {
	_, err := c.request(ctx, "initialize", map[string]any{
		"protocolVersion": mcpVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]string{"name": "commhead", "version": build},
	})
	if err != nil {
		return err
	}
	return c.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
}

// request sends one request and waits for its reply. A request not sent,
// as ctx had ended or the driver had exited, fails with
// runner.ErrNotSent. When ctx ends after it was sent, the driver is told to
// cancel it, and its reply, if one comes, is dropped.
func (c *child) request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("%w: %v", runner.ErrNotSent, err)
	}
	c.mu.Lock()
	if c.gone {
		c.mu.Unlock()
		return nil, fmt.Errorf("%w: the driver had exited", runner.ErrNotSent)
	}
	c.next++
	id := c.next
	key := strconv.FormatInt(id, 10)
	ch := make(chan reply, 1)
	c.waiting[key] = ch
	c.mu.Unlock()
	if err := c.send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		c.mu.Lock()
		delete(c.waiting, key)
		c.mu.Unlock()
		return nil, fmt.Errorf("%w: %v", runner.ErrNotSent, err)
	}
	select {
	case r, ok := <-ch:
		switch {
		case !ok:
			return nil, fmt.Errorf("%w: %s", runner.ErrDriverStopped, c.whyExited())
		case r.Error != nil:
			return nil, fmt.Errorf("the driver answered with an error: %s", r.Error.Message)
		}
		return r.Result, nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.waiting, key)
		gone := c.gone
		c.mu.Unlock()
		// MCP lets a client cancel any request but its hello.
		if !gone && method != "initialize" {
			c.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/cancelled",
				"params": map[string]any{"requestId": id, "reason": "the caller gave up"}})
		}
		return nil, ctx.Err()
	}
}

// send writes one message to the driver's stdin as a line of JSON.
func (c *child) send(m map[string]any) error {
	b, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("encode a message to the driver: %w", err)
	}
	c.write.Lock()
	defer c.write.Unlock()
	_, err = c.stdin.Write(append(b, '\n'))
	return err
}

// stop stops this start of the driver: it closes its stdin, so the driver
// hands back what it holds in the apps and exits, and kills it if it has
// not within limit. Only the driver is stopped, never the apps it opened,
// which must outlive it.
func (c *child) stop(limit time.Duration, lg *log.Logger) {
	c.stdin.Close()
	select {
	case <-c.exited:
	case <-time.After(limit):
		lg.Printf("the driver did not exit within %s of being told to; killing it", limit)
		c.cmd.Process.Kill()
		<-c.exited
	}
}

// stderrLog passes what the driver writes to stderr to the log, a line at
// a time, and keeps the line that says why it stopped: its last line, as
// in "desktop-driver: no desktop backend for darwin yet", or the first line
// of a panic, which the stack printed after it must not replace.
type stderrLog struct {
	log *log.Logger

	mu       sync.Mutex
	part     []byte // a line not ended yet
	last     string
	panicked bool      // last is a panic's first line
	wrote    time.Time // when the driver last wrote
}

// Write logs each whole line in p, and keeps it as the reason unless a
// panic's first line is kept already.
func (l *stderrLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.wrote = time.Now()
	l.part = append(l.part, p...)
	for {
		line, rest, found := strings.Cut(string(l.part), "\n")
		if !found {
			break
		}
		l.part = []byte(rest)
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		l.log.Printf("driver: %s", line)
		if !l.panicked {
			l.last = line
			l.panicked = strings.Contains(line, "panic: ") || strings.HasPrefix(line, "fatal error: ")
		}
	}
	return len(p), nil
}

// quiet waits until the driver has written nothing for d, counted from
// now at the earliest, and for ten times d at most. Its stderr is a pipe
// of its own, so a warning it wrote as it started can reach Comm Head after
// its answer to the hello on stdout; once stderr is quiet, it has.
func (l *stderrLog) quiet(d time.Duration) {
	start := time.Now()
	for time.Since(start) < 10*d {
		l.mu.Lock()
		from := l.wrote
		l.mu.Unlock()
		if from.Before(start) {
			from = start
		}
		left := d - time.Since(from)
		if left <= 0 {
			return
		}
		time.Sleep(left)
	}
}

// forget drops what the driver wrote while it started, such as a warning,
// so it is never taken later as why the running driver stopped.
func (l *stderrLog) forget() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.last, l.panicked = "", false
}

// reason is the line that says why the driver stopped; a last line it did
// not end counts, unless a panic's first line is kept.
func (l *stderrLog) reason() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if s := strings.TrimSpace(string(l.part)); s != "" && !l.panicked {
		return s
	}
	return l.last
}
