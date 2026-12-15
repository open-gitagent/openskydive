// Waiting inside a read: read_window's wait reads the window again and again
// until something shows or goes, or the app opens another window.

package desktop

import (
	"context"
	"fmt"
	"strings"
	"time"
)

const (
	// maxWait is the longest wait, in seconds. A call to the driver gets two
	// minutes in all, and the read after the wait needs its share.
	maxWait = 60
	// pollGap is the least time between two reads. The gap is at least as
	// long as the last read took, so a slow app is read at most half the
	// time.
	pollGap = 300 * time.Millisecond
)

// waiting is what a wait saw.
type waiting struct {
	query  string
	gone   bool
	met    bool
	closed bool // the window closed meanwhile
	took   time.Duration
	opened []string // the app's windows that opened meanwhile
}

// waitFor reads a window until the query matches one of its elements (or,
// with gone, none); until the app opens another window, such as an error
// popup; or until limit has passed. It returns the window and its last
// read, or no read when the window closed. A read that fails is tried again
// until the limit.
func (d *Driver) waitFor(ctx context.Context, id int64, pid int, query string, gone bool, limit time.Duration) (Window, *Element, *waiting, error) {
	start := time.Now()
	wt := &waiting{query: query, gone: gone}
	ws, err := d.backend.Windows(ctx)
	if err != nil {
		return Window{}, nil, nil, err
	}
	before := map[int64]bool{}
	for _, w := range ws {
		before[w.ID] = true
	}
	var w, picked Window
	var last *Element
	var failed error
	for {
		began := time.Now()
		ws, err := d.backend.Windows(ctx)
		var root *Element
		var cur Window
		if err == nil {
			if cur, err = pickWindow(ws, id, pid); err != nil {
				if picked.ID == 0 {
					return Window{}, nil, nil, err
				}
				d.release(last, nil, nil) // it was there before, so it closed
				wt.closed, wt.met, wt.took = true, gone, time.Since(start)
				return picked, nil, wt, nil
			}
			picked = cur
			root, err = d.tree(ctx, cur)
		}
		if failed = err; err == nil {
			d.release(last, nil, nil)
			last, w = root, cur
			for _, x := range ws {
				if x.PID == w.PID && !before[x.ID] {
					before[x.ID] = true
					wt.opened = append(wt.opened, fmt.Sprintf("window %d %s (pid %d)", x.ID, clip(x.Title, 60), x.PID))
				}
			}
		}
		wt.took = time.Since(start)
		if last != nil && failed == nil && (len(readTree(last, query, 1, false).lines) > 0) != gone {
			wt.met = true
			return w, last, wt, nil
		}
		if (last != nil && len(wt.opened) > 0) || wt.took >= limit {
			if last == nil {
				return Window{}, nil, nil, failed
			}
			return w, last, wt, nil
		}
		gap := min(max(pollGap, time.Since(began)), max(limit-time.Since(start), 0))
		select {
		case <-ctx.Done():
			d.release(last, nil, nil)
			return Window{}, nil, nil, fmt.Errorf("stopped waiting: %w", ctx.Err())
		case <-time.After(gap):
		}
	}
}

// line says what the wait saw, for the read's first line or its error.
func (wt *waiting) line(w Window) string {
	q, took := clip(wt.query, 60), fmt.Sprintf("%.1f s", wt.took.Seconds())
	opened := strings.Join(wt.opened, " and ")
	switch {
	case wt.met && wt.closed:
		return fmt.Sprintf("waited %s: window %d closed, and %s with it", took, w.ID, q)
	case wt.met && wt.gone:
		return fmt.Sprintf("waited %s: %s is gone", took, q)
	case wt.met:
		return fmt.Sprintf("waited %s: %s shows", took, q)
	case wt.closed:
		return fmt.Sprintf("window %d closed after %s, before %s showed", w.ID, took, q)
	case len(wt.opened) > 0 && wt.gone:
		return fmt.Sprintf("%s opened after %s, while %s still shows: read it", opened, took, q)
	case len(wt.opened) > 0:
		return fmt.Sprintf("%s opened after %s, before %s showed: read it", opened, took, q)
	case wt.gone:
		return fmt.Sprintf("%s still shows after %s", q, took)
	}
	return fmt.Sprintf("%s did not show within %s", q, took)
}

// summary is the wait as the read's structured part gives it.
func (wt *waiting) summary() map[string]any {
	out := map[string]any{"seconds": float64(wt.took.Milliseconds()) / 1000, "met": wt.met, "gone": wt.gone}
	if len(wt.opened) > 0 {
		out["opened"] = wt.opened
	}
	if wt.closed {
		out["closed"] = true
	}
	return out
}
