// The thread queue: each element technology's objects belong to one OS
// thread, and every call to that technology waits its turn on it.

package windows

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// worker is the one OS thread a technology's objects belong to, such as UI
// Automation's apartment or the Java Access Bridge's window, and the queue
// of calls to it.
//
// A call into an app that stops answering cannot be cancelled. Its caller
// is told the app is not answering and goes on; until the thread is free
// again, new calls fail at once rather than queue behind it.
type worker struct {
	api  string // the technology, as errors name it
	wake func() // tells the thread that work is queued

	mu      sync.Mutex
	queue   []func()
	running string // the call on the thread now
	stuck   string // a call its caller gave up on, still on the thread
}

// How long one call may take before its caller is told the app is not
// answering. An action's limit is longer than UI Automation's own
// transaction timeout, which normally ends the call first and frees the
// thread.
const (
	readLimit   = 20 * time.Second
	actionLimit = 12 * time.Second
)

// post queues f for the thread without waiting for it.
func (w *worker) post(f func()) {
	w.mu.Lock()
	w.queue = append(w.queue, f)
	w.mu.Unlock()
	w.wake()
}

// run queues f for the thread without waiting, named what while it runs.
// Work no caller waits for, like handing elements back, can still block on
// an app, and then later calls must fail fast and say what holds the
// thread.
func (w *worker) run(what string, f func()) {
	w.post(func() {
		w.set(what)
		f()
		w.set("")
	})
}

// drain runs everything queued, in order. It runs on the thread.
func (w *worker) drain() {
	for {
		w.mu.Lock()
		q := w.queue
		w.queue = nil
		w.mu.Unlock()
		if len(q) == 0 {
			return
		}
		for _, f := range q {
			f()
		}
	}
}

// set names the call now on the thread, "" for none, and clears a stuck
// call: the thread has moved on from it.
func (w *worker) set(what string) {
	w.mu.Lock()
	w.running, w.stuck = what, ""
	w.mu.Unlock()
}

// leave marks the call on the thread as stuck, as its caller stopped
// waiting for it.
func (w *worker) leave() {
	w.mu.Lock()
	if w.running != "" {
		w.stuck = w.running
	}
	w.mu.Unlock()
}

// busy says the thread is still in a call its caller gave up on, or nil.
func (w *worker) busy() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stuck != "" {
		return fmt.Errorf("%s is still waiting on an app that does not answer (%s): use a screenshot and points until it does", w.api, w.stuck)
	}
	return nil
}

// call runs f on the worker's thread and returns its result, unless ctx
// ends or limit passes first. what names the call in errors.
//
// A call whose caller left before its turn never runs, so no action
// happens after a stop. A result that comes back after its caller left is
// given to undo, to hand back what it holds.
func call[T any](ctx context.Context, w *worker, what string, limit time.Duration, f func() (T, error), undo func(T)) (T, error) {
	var zero T
	if err := w.busy(); err != nil {
		return zero, err
	}
	in, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	type result struct {
		v   T
		err error
	}
	out, left := make(chan result), make(chan struct{})
	w.post(func() {
		if in.Err() != nil {
			return
		}
		w.set(what)
		v, err := f()
		w.set("")
		select {
		case out <- result{v, err}:
		case <-left:
			if err == nil && undo != nil {
				w.set(what + ", handing back its late result")
				undo(v)
				w.set("")
			}
		}
	})
	select {
	case r := <-out:
		return r.v, r.err
	case <-in.Done():
		close(left)
		err := ctx.Err()
		if !errors.Is(err, context.DeadlineExceeded) {
			// Past the call's own limit, or stopped: until the thread is
			// free, later calls fail at once. A deadline of the caller's
			// own bounds a look it chose to cut short; the look runs on,
			// and later calls wait their turn behind it.
			w.leave()
		}
		if err != nil {
			return zero, err
		}
		return zero, fmt.Errorf("the app did not answer %s within %v: if it was an action it may still happen, so look before repeating it", what, limit)
	}
}

// act runs an action, which returns only an error, on the worker's
// thread.
func act(ctx context.Context, w *worker, what string, f func() error) error {
	_, err := call(ctx, w, what, actionLimit, func() (struct{}, error) { return struct{}{}, f() }, nil)
	return err
}
