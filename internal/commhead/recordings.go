// The computer's one recording: started on the driver, what it captures
// read from it and kept for the Console's stream, and stopped.

package commhead

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/open-gitagent/openskydive/internal/guard"
	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/sessions"
)

// recordingID is the rule for a recording's id, which the Console gives.
var recordingID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// errRecording is the error of a session or a second recording while one
// runs: a computer has one person's desktop.
var errRecording = errors.New("a recording is running on this computer")

// unfollowedFor is how long a recording runs with no stream following it
// before Comm Head ends it: the Console that started it is gone, as after
// a restart, and nothing else could stop it, so the computer would refuse
// every session. A variable, so a test can shorten it.
var unfollowedFor = 2 * time.Minute

// recorder holds the computer's last recording: its events, an action
// captured each, then its end.
type recorder struct {
	d        *Driver
	sessions *sessions.Computer
	mu       sync.Mutex
	id       string
	events   []protocol.Event
	running  bool
	wake     chan struct{} // closed and replaced when an event is added
	stop     context.CancelFunc
	done     chan struct{}
	// base is how many events were kept before the driver last started
	// the recording: a driver that restarted counts its actions from 0.
	base int
	// streams is how many streams follow the recording now, and followed
	// when the last of them ended, or the recording started.
	streams  int
	followed time.Time
	// ending is a finish under way, which a second finish leaves to it.
	ending bool
	// run is the driver's run the recording was last started on
	// (Driver.runs): a driver that has run since holds none.
	run int
}

// newRecorder returns the recorder of a computer whose driver is d and
// whose sessions are c.
func newRecorder(d *Driver, c *sessions.Computer) *recorder {
	return &recorder{d: d, sessions: c, wake: make(chan struct{})}
}

// startSession starts session s on the computer's sessions, as
// sessions.Computer.Start does, unless a recording runs. The recorder's
// lock is held through both the check and the start: a recording asked for
// at the same moment checks the sessions under that lock too, so the two
// can never both start.
func (r *recorder) startSession(s protocol.Session) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.running {
		return false, fmt.Errorf("%w: %s", errRecording, r.id)
	}
	return r.sessions.Start(s)
}

// inUse is why the computer's desktop is not free now: a recording or a
// session runs on it; nil when neither does.
func (r *recorder) inUse() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.running {
		return fmt.Errorf("%w: %s", errRecording, r.id)
	}
	if id := r.sessions.Running(); id != "" {
		return fmt.Errorf("%w: %s", sessions.ErrBusy, id)
	}
	return nil
}

// startRecording answers POST /v1/recordings: it starts the recording the
// body names on the driver, 201, and reads what it captures until it is
// stopped; 200 for the recording already running. While a session or
// another recording runs, it answers 409.
func startRecording(r *recorder) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		var body struct {
			ID string `json:"id"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, 4096)).Decode(&body); err != nil || !recordingID.MatchString(body.ID) {
			fail(w, http.StatusBadRequest, errors.New("the body names the recording's id: letters, digits, - and _, at most 64"))
			return
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		switch {
		case r.running && r.id == body.ID:
			answerJSON(w, http.StatusOK, map[string]string{"id": body.ID})
			return
		case r.running:
			fail(w, http.StatusConflict, fmt.Errorf("%w: %s", errRecording, r.id))
			return
		case r.sessions.Running() != "":
			fail(w, http.StatusConflict, fmt.Errorf("%w: %s", sessions.ErrBusy, r.sessions.Running()))
			return
		}
		ctx, cancel := context.WithTimeout(req.Context(), 30*time.Second)
		defer cancel()
		run, err := r.startOnDriver(ctx)
		if err != nil {
			fail(w, http.StatusBadGateway, fmt.Errorf("start the recording: %w", err))
			return
		}
		follow, stop := context.WithCancel(context.Background())
		r.id, r.events, r.running, r.stop, r.done = body.ID, nil, true, stop, make(chan struct{})
		r.base, r.followed, r.ending, r.run = 0, time.Now(), false, run
		go r.follow(follow, r.done)
		answerJSON(w, http.StatusCreated, map[string]string{"id": body.ID})
	}
}

// follow reads what the driver captures, a few seconds at a time, and
// keeps each action as an event, until ctx ends, or until no stream has
// followed the recording for unfollowedFor, when it ends the recording
// itself. A driver that restarted, which has no recording, starts it
// again; what the person did meanwhile is lost. A driver that says its
// own recording stopped capturing, or refuses to start one again, ends
// it, saying why: starting it again would only be refused the same way.
func (r *recorder) follow(ctx context.Context, done chan struct{}) {
	defer close(done)
	for ctx.Err() == nil {
		r.mu.Lock()
		gone := r.streams == 0 && time.Since(r.followed) > unfollowedFor
		run := r.run
		r.mu.Unlock()
		if gone {
			r.finish(ctx, fmt.Sprintf("no stream followed the recording for %s", unfollowedFor))
			return
		}
		err := r.read(ctx, min(5, int(unfollowedFor/time.Second)))
		var refused *toolFailed
		switch {
		case err == nil || ctx.Err() != nil:
		case errors.As(err, &refused) && r.d.runs() == run:
			r.finish(ctx, refused.text)
			return
		case errors.As(err, &refused):
			again, serr := r.startOnDriver(ctx)
			switch {
			case errors.As(serr, &refused):
				r.finish(ctx, refused.text)
				return
			case serr != nil:
				time.Sleep(time.Second) // the driver restarting again: read again
				continue
			}
			r.mu.Lock()
			r.base, r.run = len(r.events), again
			r.mu.Unlock()
		default:
			time.Sleep(time.Second) // the driver restarting: read again
		}
	}
}

// startOnDriver starts recording on the driver and returns the driver's
// run it started on. A driver that refuses, as one whose system will not
// tell the person's input, gives a *toolFailed with its reason.
func (r *recorder) startOnDriver(ctx context.Context) (int, error) {
	raw, err := r.d.Call(ctx, "start_recording", map[string]any{})
	if err != nil {
		return 0, err
	}
	res, err := readResult(raw)
	if err != nil {
		return 0, err
	}
	if res.IsError {
		return 0, &toolFailed{res.text(" ")}
	}
	return r.d.runs(), nil
}

// toolFailed is a driver tool's own failure, as its result says, such as
// a read_recording on a driver that has no recording, or whose capture
// stopped.
type toolFailed struct{ text string }

// Error is what the tool said.
func (e *toolFailed) Error() string { return e.text }

// read asks the driver for what it captured after the last action kept,
// waiting up to wait seconds, and keeps it: a value that looks like a
// secret as protected (guard.LooksSecret), and its evidence and the other
// ways to find its target with no secret in them, within the protocol's
// sizes (safeEvidence, safeTarget).
func (r *recorder) read(ctx context.Context, wait int) error {
	r.mu.Lock()
	after := len(r.events) - r.base
	r.mu.Unlock()
	raw, err := r.d.Call(ctx, "read_recording", map[string]any{"after": after, "wait": wait})
	if err != nil {
		return err
	}
	res, err := readResult(raw)
	if err != nil {
		return err
	}
	if res.IsError {
		return &toolFailed{res.text(" ")}
	}
	var got struct {
		Captured []protocol.Captured `json:"captured"`
	}
	if err := json.Unmarshal(res.Structured, &got); err != nil {
		return fmt.Errorf("read what the recording captured: %w", err)
	}
	for _, c := range got.Captured {
		if c.Value != "" && guard.LooksSecret(c.Value) {
			// A key or a card number typed into a field the screen does
			// not mark as a password is still a secret: the Console gets
			// it as a password field's, with no value.
			c.Value, c.Protected = "", true
		}
		c.Target, c.Evidence, c.Excel = safeTarget(c.Target), safeEvidence(c.Evidence), safeExcel(c.Excel)
		r.add(protocol.Event{Kind: protocol.KindCaptured, At: c.At, Captured: &c})
	}
	return nil
}

// hiddenMark stands where a captured action's evidence, or one of the
// other ways to find its target, showed a value that looks like a secret.
// It names no value, unlike a session's references: a recording passes no
// guard that could hold one.
const hiddenMark = "⟪hidden⟫"

// withoutSecrets is text with each value in it that looks like a secret
// (guard.SecretsIn) as hiddenMark: the screen around an action may show a
// key or a card number nobody typed, and the Console gives what it gets to
// a model.
func withoutSecrets(text string) string {
	found := guard.SecretsIn(text)
	// The longest first, so a value that holds another is hidden whole.
	slices.SortFunc(found, func(a, b string) int { return len(b) - len(a) })
	for _, v := range found {
		text = strings.ReplaceAll(text, v, hiddenMark)
	}
	return text
}

// safeExcel is what a person did in a workbook with each value that looks
// like a secret, in a cell, a key or a path, as hiddenMark: a sheet has no
// password field, yet a key may be typed into a cell. nil stays nil.
func safeExcel(x *protocol.ExcelAction) *protocol.ExcelAction {
	if x == nil {
		return nil
	}
	safe := *x
	hide := func(v string) string {
		if guard.LooksSecret(v) {
			return hiddenMark
		}
		return v
	}
	for _, k := range []**protocol.SheetCell{&safe.After, &safe.Row} {
		if *k != nil {
			cell := **k
			cell.Value = hide(cell.Value)
			*k = &cell
		}
	}
	safe.Cells = slices.Clone(safe.Cells)
	for i := range safe.Cells {
		safe.Cells[i].Value = hide(safe.Cells[i].Value)
	}
	safe.Path = hide(safe.Path)
	return &safe
}

// safeTarget is t with no secret in the other ways to find it: its label,
// its placeholder, its own words and the words near it.
func safeTarget(t protocol.Target) protocol.Target {
	t.Label, t.Placeholder, t.Text = withoutSecrets(t.Label), withoutSecrets(t.Placeholder), withoutSecrets(t.Text)
	if len(t.Near) > 0 {
		near := make([]string, len(t.Near))
		for i, n := range t.Near {
			near[i] = withoutSecrets(n)
		}
		t.Near = near
	}
	return t
}

// safeEvidence is an action's evidence as the Console gets it: no secret
// in its outline or in any change, the outline cut to protocol.MaxAround
// characters and the changes to protocol.MaxChanges lines. Too much is
// cut, never refused, as the action itself is still what the person did.
// Secrets are hidden before the cut, so none is cut in two and left as a
// part nothing takes for one.
func safeEvidence(e *protocol.Evidence) *protocol.Evidence {
	if e == nil {
		return nil
	}
	safe := protocol.Evidence{Around: withoutSecrets(e.Around)}
	if utf8.RuneCountInString(safe.Around) > protocol.MaxAround {
		safe.Around = string([]rune(safe.Around)[:protocol.MaxAround])
	}
	for _, line := range e.Changes[:min(len(e.Changes), protocol.MaxChanges)] {
		safe.Changes = append(safe.Changes, withoutSecrets(line))
	}
	return &safe
}

// add keeps one event, numbered after the last, and wakes the streams.
func (r *recorder) add(e protocol.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e.ID = int64(len(r.events) + 1)
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}
	r.events = append(r.events, e)
	close(r.wake)
	r.wake = make(chan struct{})
}

// stopRecording answers POST /v1/recordings/{id}/stop: the driver stops,
// what it captured last is kept, and the recording's stream ends with
// recording_ended.
func stopRecording(r *recorder) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		if r.id != req.PathValue("id") || !r.running {
			r.mu.Unlock()
			fail(w, http.StatusNotFound, fmt.Errorf("no recording %q is running", req.PathValue("id")))
			return
		}
		stop, done := r.stop, r.done
		r.mu.Unlock()
		stop()
		<-done
		ctx, cancel := context.WithTimeout(req.Context(), 30*time.Second)
		defer cancel()
		n, err := r.finish(ctx, "")
		if err != nil {
			fail(w, http.StatusBadGateway, fmt.Errorf("stop the recording: %w", err))
			return
		}
		answerJSON(w, http.StatusOK, map[string]int{"captured": n})
	}
}

// finish stops the driver's recording, keeps what it captured last, and
// ends the stream with recording_ended, saying why when the person did
// not stop it (why ""); it says how many actions were kept. A recording already finished, or finishing, is left as it is:
// follow finishes one nobody follows, which a stop asked at that moment
// then finds ended, and two stops at once end it once.
func (r *recorder) finish(ctx context.Context, why string) (int, error) {
	r.mu.Lock()
	if !r.running || r.ending {
		n := len(r.events) - 1
		r.mu.Unlock()
		return n, nil
	}
	r.ending = true
	r.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	_, err := r.d.Call(ctx, "stop_recording", map[string]any{})
	if err == nil {
		err = r.read(ctx, 0)
	}
	r.add(protocol.Event{Kind: protocol.KindRecordingEnded, Text: why})
	r.mu.Lock()
	r.running = false
	n := len(r.events) - 1
	r.mu.Unlock()
	return n, err
}

// streamRecording answers GET /v1/recordings/{id}/events with the
// recording's events as Server-Sent Events, after the Last-Event-ID the
// client sends, as they come, until recording_ended.
func streamRecording(r *recorder) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		known := r.id == req.PathValue("id") && r.id != ""
		r.mu.Unlock()
		if !known {
			fail(w, http.StatusNotFound, fmt.Errorf("no recording %q", req.PathValue("id")))
			return
		}
		after, err := resumeFrom(req)
		if err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		r.mu.Lock()
		r.streams++
		r.mu.Unlock()
		defer func() {
			r.mu.Lock()
			r.streams--
			r.followed = time.Now()
			r.mu.Unlock()
		}()
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		for {
			r.mu.Lock()
			events := slices.Clone(r.events[min(int(after), len(r.events)):])
			wake := r.wake
			r.mu.Unlock()
			for _, e := range events {
				if protocol.WriteEvent(w, e) != nil {
					return
				}
				after = e.ID
				if e.Kind == protocol.KindRecordingEnded {
					flush(w)
					return
				}
			}
			flush(w)
			select {
			case <-req.Context().Done():
				return
			case <-wake:
			case <-time.After(keepalive):
				if protocol.WriteKeepalive(w) != nil {
					return
				}
			}
		}
	}
}

// flush sends what w holds to the client now.
func flush(w http.ResponseWriter) {
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}
