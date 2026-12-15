// Tests for the wait between starts of a driver that keeps stopping.

package commhead

import (
	"testing"
	"time"
)

// TestTheWaitDoublesUpToHalfAMinuteAndResetsAfterAGoodRun checks the waits
// the note gives: 1, 2, 4, 8, 16 and then 30 seconds while the driver keeps
// failing, and 1 second again after a run of a minute or more.
func TestTheWaitDoublesUpToHalfAMinuteAndResetsAfterAGoodRun(t *testing.T) {
	var got []time.Duration
	var wait time.Duration
	for range 7 {
		wait = nextWait(wait, time.Second)
		got = append(got, wait)
	}
	want := []time.Duration{1, 2, 4, 8, 16, 30, 30}
	for i := range want {
		if got[i] != want[i]*time.Second {
			t.Fatalf("waits %v; want %v seconds", got, want)
		}
	}
	if w := nextWait(30*time.Second, time.Minute); w != time.Second {
		t.Errorf("after a minute's run the wait is %s; want 1s", w)
	}
}
