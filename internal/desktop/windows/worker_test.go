// Tests of the thread queue: calls run in turn, and an app that stops
// answering is given up on without holding up the calls after it.

package windows

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// thread is a worker with a goroutine as its thread, stopped when the test
// ends.
func thread(t *testing.T) *worker {
	queued := make(chan struct{}, 1)
	w := &worker{api: "the test API", wake: func() {
		select {
		case queued <- struct{}{}:
		default:
		}
	}}
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	go func() {
		for {
			select {
			case <-queued:
				w.drain()
			case <-stop:
				return
			}
		}
	}()
	return w
}

// TestAWorkerCallReturnsWhatItsThreadDid checks that a call gives back the
// value or the error its function gave on the thread.
func TestAWorkerCallReturnsWhatItsThreadDid(t *testing.T) {
	w := thread(t)
	v, err := call(context.Background(), w, "a sum", time.Second, func() (int, error) { return 2 + 2, nil }, nil)
	if err != nil || v != 4 {
		t.Fatalf("got %d, %v", v, err)
	}
	want := errors.New("refused")
	if err := act(context.Background(), w, "an action", func() error { return want }); !errors.Is(err, want) {
		t.Fatalf("an action's error came back as %v", err)
	}
}

// TestAWorkerFailsFastBehindACallThatDoesNotAnswer checks that a call past
// its limit says the app did not answer; that while it hangs a new call
// fails at once, naming it, and its action never runs; that a late result
// is handed back; and that once the app answers, calls work again.
func TestAWorkerFailsFastBehindACallThatDoesNotAnswer(t *testing.T) {
	w := thread(t)
	hang := make(chan struct{})
	var undone atomic.Int32
	_, err := call(context.Background(), w, "a read of window 7", 50*time.Millisecond, func() (int, error) { <-hang; return 1, nil }, func(int) { undone.Add(1) })
	if err == nil || !strings.Contains(err.Error(), "did not answer a read of window 7") {
		t.Fatalf("a hung call: %v", err)
	}

	var ran atomic.Bool
	start := time.Now()
	err = act(context.Background(), w, "a click", func() error { ran.Store(true); return nil })
	if err == nil || !strings.Contains(err.Error(), "still waiting on an app that does not answer (a read of window 7)") || time.Since(start) > time.Second { // not the 12 s an action may wait
		t.Fatalf("a call behind a hung one: %v after %v", err, time.Since(start))
	}

	// A release queued meanwhile waits its turn without holding anyone up.
	released := make(chan struct{})
	w.post(func() { close(released) })

	close(hang) // the app answers at last, and its late result is handed back
	<-released
	if undone.Load() != 1 {
		t.Fatalf("the late result was undone %d times", undone.Load())
	}
	if ran.Load() {
		t.Fatal("an action refused as busy ran later")
	}
	if v, err := call(context.Background(), w, "a sum", time.Second, func() (int, error) { return 3, nil }, nil); err != nil || v != 3 {
		t.Fatalf("after the app answered: %d, %v", v, err)
	}
}

// TestAWorkerSkipsACallWhoseCallerLeftBeforeItsTurn checks that a call
// stopped while it waits behind other work never runs.
func TestAWorkerSkipsACallWhoseCallerLeftBeforeItsTurn(t *testing.T) {
	w := thread(t)
	hold := make(chan struct{})
	w.post(func() { <-hold }) // the thread is busy with a release
	ctx, cancel := context.WithCancel(context.Background())
	var ran atomic.Bool
	errc := make(chan error, 1)
	go func() { errc <- act(ctx, w, "a click", func() error { ran.Store(true); return nil }) }()
	time.Sleep(20 * time.Millisecond)
	cancel()
	if err := <-errc; !errors.Is(err, context.Canceled) {
		t.Fatalf("a stopped call: %v", err)
	}
	close(hold)
	if _, err := call(context.Background(), w, "a sum", time.Second, func() (int, error) { return 1, nil }, nil); err != nil {
		t.Fatalf("after the stop: %v", err)
	}
	if ran.Load() {
		t.Fatal("an action ran after its caller stopped it")
	}
}

// TestALookItsCallerBoundedLeavesTheThreadUsable checks that a read cut
// short by its caller's own deadline runs on, and the next call waits its
// turn behind it rather than failing as if the app did not answer.
func TestALookItsCallerBoundedLeavesTheThreadUsable(t *testing.T) {
	w := thread(t)
	slow := make(chan struct{})
	var undone atomic.Int32
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, err := call(ctx, w, "a read of window 7", readLimit, func() (int, error) { <-slow; return 1, nil }, func(int) { undone.Add(1) })
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a bounded look: %v", err)
	}
	go func() { time.Sleep(100 * time.Millisecond); close(slow) }()
	if v, err := call(context.Background(), w, "a sum", time.Second, func() (int, error) { return 3, nil }, nil); err != nil || v != 3 {
		t.Fatalf("the call after it: %d, %v", v, err)
	}
	if undone.Load() != 1 {
		t.Fatalf("the look's late result was undone %d times", undone.Load())
	}
}

// TestAWorkerFailsFastBehindABlockedRelease checks that a release that
// blocks on an app makes later calls fail fast, naming the release.
func TestAWorkerFailsFastBehindABlockedRelease(t *testing.T) {
	w := thread(t)
	hang := make(chan struct{})
	defer close(hang)
	w.run("a release of 3 elements", func() { <-hang })
	_, err := call(context.Background(), w, "a read", 50*time.Millisecond, func() (int, error) { return 1, nil }, nil)
	if err == nil || !strings.Contains(err.Error(), "did not answer a read") {
		t.Fatalf("a call behind a blocked release: %v", err)
	}
	start := time.Now()
	err = act(context.Background(), w, "a click", func() error { return nil })
	if err == nil || !strings.Contains(err.Error(), "(a release of 3 elements)") || time.Since(start) > time.Second {
		t.Fatalf("the next call: %v after %v", err, time.Since(start))
	}
}
