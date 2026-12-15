// GET /v1/health: what Comm Head is, and whether the programs it runs are
// running.

package commhead

import (
	"context"
	"encoding/json"
	"net/http"
	"runtime"
	"slices"
	"sync"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// health answers the Console's health check: Comm Head's build, the
// protocol versions it speaks, its system, the driver's state with why it
// last stopped, gitagent's, which vault v is, when the computer has one,
// and the browsers whose extension is connected to the driver. gitagent runs only for a session's turn, so it is stopped when
// installed, and "" when not.
func health(d *Driver, hv *heldVault, build string, gitagent bool) http.HandlerFunc {
	browsers := &browserList{}
	return func(w http.ResponseWriter, r *http.Request) {
		v := hv.get()
		state, why := d.State()
		h := protocol.Health{
			Build:       build,
			Protocols:   []int{protocol.Version},
			System:      runtime.GOOS,
			Driver:      state,
			DriverError: why,
		}
		if gitagent {
			h.Gitagent = protocol.StateStopped
		}
		if v != nil {
			about := v.About()
			h.Vault = &about
		}
		h.Screenshots = d.Settings().Screenshots
		h.Browsers = browsers.of(r.Context(), d, state)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(h)
	}
}

const (
	// browsersLimit is the longest the health check waits for the driver
	// to name its browsers while it knows none yet.
	browsersLimit = 2 * time.Second
	// askLimit is the longest an ask of the browsers waits behind the
	// driver's other calls, which it takes one at a time, as a
	// recording's reads.
	askLimit = time.Minute
)

// browserList is the browsers whose extensions the driver last named, so
// the health check answers at once while the driver is busy with another
// call, as a recording's reads, rather than wait behind it and say none is
// connected.
type browserList struct {
	mu    sync.Mutex
	names []string
	known bool // whether the driver has named them since it last ran
	// asking is closed once the ask in flight is answered; nil when none
	// is.
	asking chan struct{}
}

// of gives the browsers of driver d, whose state is state: none when it is
// not running. Each time, d is asked again in the background, one ask at a
// time; the answer is the last d gave, at once, or, while it has given
// none since it last ran, the one asked now, waited for up to
// browsersLimit.
func (b *browserList) of(ctx context.Context, d *Driver, state string) []string {
	b.mu.Lock()
	if state != protocol.StateRunning {
		b.names, b.known = nil, false
		b.mu.Unlock()
		return nil
	}
	if b.asking == nil {
		b.asking = make(chan struct{})
		go b.ask(d, b.asking)
	}
	asking, known := b.asking, b.known
	b.mu.Unlock()
	if !known {
		select {
		case <-asking:
		case <-time.After(browsersLimit):
		case <-ctx.Done():
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.names)
}

// ask asks driver d which browsers' extensions are connected to it, keeps
// the answer, and closes done. A driver too old to be asked names none;
// one that does not answer keeps what was known.
func (b *browserList) ask(d *Driver, done chan struct{}) {
	defer close(done)
	ctx, cancel := context.WithTimeout(context.Background(), askLimit)
	defer cancel()
	res, err := d.Call(ctx, "find_browsers", map[string]any{})
	var a toolResult
	if err == nil {
		a, err = readResult(res)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.asking = nil
	if err != nil {
		return
	}
	var found struct {
		Browsers []string `json:"browsers"`
	}
	json.Unmarshal(a.Structured, &found) // an answer that names none names none
	b.names, b.known = found.Browsers, true
}
