// Driver: the desktop driver Comm Head runs, started, kept running and
// stopped here, with its calls passed on to it.

package commhead

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/open-gitagent/openskydive/internal/guard"
	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/runner"
)

// timing is how long Driver waits for the driver. Tests make it short.
type timing struct {
	hello time.Duration // for its answer to the hello
	stop  time.Duration // for it to exit once its stdin is closed
	// quiet is how long its stderr is quiet after the hello before what it
	// wrote as it started is taken to have arrived (stderrLog.quiet).
	quiet time.Duration
	// restart is the wait before starting it again, from the last wait and
	// how long it ran.
	restart func(last, ranFor time.Duration) time.Duration
}

// realTiming is the timing Comm Head runs with.
var realTiming = timing{hello: 10 * time.Second, stop: 5 * time.Second, quiet: 100 * time.Millisecond, restart: nextWait}

// nextWait is how long to wait before starting the driver again: twice the
// last wait, from 1 second up to 30, while it keeps failing; 1 second again
// once it ran for a minute.
func nextWait(last, ranFor time.Duration) time.Duration {
	if last == 0 || ranFor >= time.Minute {
		return time.Second
	}
	return min(2*last, 30*time.Second)
}

// Driver is the desktop driver Comm Head runs as a child process. It starts
// it, says hello, passes it tool calls, and starts it again when it stops.
type Driver struct {
	command []string
	env     []string
	build   string
	log     *log.Logger
	timing  timing

	quit    context.CancelFunc
	stopped <-chan struct{} // closed when Stop is called
	done    chan struct{}   // closed once the driver has stopped for good

	mu       sync.Mutex
	state    string
	why      string
	child    *child        // the running driver; nil unless state is running
	ready    chan struct{} // closed when a driver is running, or Stop was called
	settings protocol.Settings
	starts   int // how many times a driver has started running
}

// StartDriver starts the driver with command, and keeps it running until
// Stop; build is the version Comm Head gives in its hello. It returns at
// once, the driver starting meanwhile.
func StartDriver(command []string, build string, lg *log.Logger) *Driver {
	return startDriver(command, build, lg, realTiming)
}

// startDriver is StartDriver with the waits of tm.
func startDriver(command []string, build string, lg *log.Logger, tm timing) *Driver {
	ctx, quit := context.WithCancel(context.Background())
	d := &Driver{command: command, env: driverEnv(os.Environ()), build: build, log: lg, timing: tm,
		quit: quit, stopped: ctx.Done(), done: make(chan struct{}),
		state: protocol.StateStarting, ready: make(chan struct{}), settings: protocol.DefaultSettings}
	go d.keepRunning(ctx)
	return d
}

// keepRunning runs the driver, and starts it again each time it stops,
// waiting longer between tries while it keeps failing, until ctx ends.
func (d *Driver) keepRunning(ctx context.Context) {
	defer close(d.done)
	var wait time.Duration
	for ctx.Err() == nil {
		d.mu.Lock()
		d.state = protocol.StateStarting // why it last stopped is kept
		d.mu.Unlock()
		began := time.Now()
		why := d.runOnce(ctx)
		if ctx.Err() != nil {
			break
		}
		wait = d.timing.restart(wait, time.Since(began))
		d.mu.Lock()
		d.state, d.why = protocol.StateStopped, why
		d.mu.Unlock()
		d.log.Printf("the driver stopped: %s; starting it again in %s", why, wait)
		select {
		case <-time.After(wait):
		case <-ctx.Done():
		}
	}
	// Stopped for good: a call still waiting for a driver is let go.
	d.mu.Lock()
	defer d.mu.Unlock()
	d.state, d.why = protocol.StateStopped, "Comm Head stopped it"
	close(d.ready)
}

// runOnce starts the driver, says hello, and serves it until it exits or
// ctx ends. It returns why the driver stopped.
func (d *Driver) runOnce(ctx context.Context) string {
	c, err := startChild(d.command, d.env, d.log)
	if err != nil {
		return err.Error()
	}
	hctx, cancel := context.WithTimeout(ctx, d.timing.hello)
	err = c.hello(hctx, d.build)
	cancel()
	if err != nil {
		c.stop(d.timing.stop, d.log)
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			return fmt.Sprintf("it did not answer the hello within %s", d.timing.hello)
		case errors.Is(err, runner.ErrNotSent), errors.Is(err, runner.ErrDriverStopped):
			return c.whyExited()
		}
		return "it refused the hello: " + err.Error()
	}
	c.stderr.quiet(d.timing.quiet)
	c.stderr.forget()
	d.mu.Lock()
	d.state, d.why, d.child = protocol.StateRunning, "", c
	d.starts++
	close(d.ready)
	d.mu.Unlock()
	d.log.Printf("the driver is running")
	select {
	case <-c.exited:
	case <-ctx.Done():
		c.stop(d.timing.stop, d.log)
	}
	d.mu.Lock()
	d.child, d.ready = nil, make(chan struct{})
	d.mu.Unlock()
	return c.whyExited()
}

// Call sends the driver one tool call and returns its result exactly as the
// driver sent it. It waits for a driver that is starting, up to the end of
// ctx. A call that reached the driver is never sent again, as it may have
// pressed a button: when ctx ends first, the driver is told to cancel it;
// when the driver stops first, Call returns runner.ErrDriverStopped. A
// call that never reached it fails with runner.ErrNotSent.
func (d *Driver) Call(ctx context.Context, tool string, args any) (json.RawMessage, error) {
	params := map[string]any{"name": tool, "arguments": args}
	for {
		c, err := d.running(ctx)
		if err != nil {
			return nil, fmt.Errorf("call %s: %w", tool, err)
		}
		res, err := c.request(ctx, "tools/call", params)
		switch {
		case err == nil:
			return res, nil
		case errors.Is(err, runner.ErrNotSent) && ctx.Err() == nil:
			// The driver had just exited: the call goes to its next start.
			select {
			case <-c.exited:
			case <-ctx.Done():
			}
			continue
		}
		return nil, fmt.Errorf("call %s: %w", tool, err)
	}
}

// toolResult is a tool call's answer as the driver gives it, in MCP's
// shape: its texts and pictures, whether the tool failed, and its
// structured part, for a program to read.
type toolResult struct {
	Content []struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		Data     string `json:"data"`
		MimeType string `json:"mimeType"`
	} `json:"content"`
	IsError    bool            `json:"isError"`
	Structured json.RawMessage `json:"structuredContent"`
}

// readResult reads the driver's answer raw.
func readResult(raw json.RawMessage) (toolResult, error) {
	var r toolResult
	if err := json.Unmarshal(raw, &r); err != nil {
		return toolResult{}, fmt.Errorf("read the driver's answer: %w", err)
	}
	return r, nil
}

// text is the answer's texts, sep between them.
func (r toolResult) text(sep string) string {
	var text []string
	for _, c := range r.Content {
		if c.Type == "text" {
			text = append(text, c.Text)
		}
	}
	return strings.Join(text, sep)
}

// Tool is one of the driver's tools as it lists them: what the agent is
// offered.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

// Tools lists the driver's tools (tools/list), once a driver is running,
// as the agent is offered them: without the recording tools.
func (d *Driver) Tools(ctx context.Context) ([]Tool, error) {
	c, err := d.running(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the driver's tools: %w", err)
	}
	res, err := c.request(ctx, "tools/list", map[string]any{})
	if err != nil {
		return nil, fmt.Errorf("list the driver's tools: %w", err)
	}
	var list struct {
		Tools []Tool `json:"tools"`
	}
	if err := json.Unmarshal(res, &list); err != nil {
		return nil, fmt.Errorf("read the driver's tools: %w", err)
	}
	return slices.DeleteFunc(list.Tools, func(t Tool) bool { return guard.RecordingTool(t.Name) }), nil
}

// running waits until a driver is running and returns it, or until ctx
// ends or Stop is called.
func (d *Driver) running(ctx context.Context) (*child, error) {
	for {
		select {
		case <-d.stopped:
			return nil, fmt.Errorf("%w: Comm Head stopped the driver", runner.ErrNotSent)
		default:
		}
		d.mu.Lock()
		c, ready, why := d.child, d.ready, d.why
		d.mu.Unlock()
		if c != nil {
			return c, nil
		}
		select {
		case <-ready:
		case <-ctx.Done():
			if why == "" {
				why = "it is starting"
			}
			return nil, fmt.Errorf("%w: the driver is not running (%s): %v", runner.ErrNotSent, why, ctx.Err())
		}
	}
}

// runs is how many times a driver has started running: what one driver
// holds, as a recording, is gone once it changes.
func (d *Driver) runs() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.starts
}

// State is the driver's state, protocol.StateRunning, StateStarting or
// StateStopped, and while it is not running, why it last stopped.
func (d *Driver) State() (state, why string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.state, d.why
}

// Stop stops the driver for good, and returns once it has.
func (d *Driver) Stop() {
	d.quit()
	<-d.done
}
