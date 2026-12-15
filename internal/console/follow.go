// Following each session's events from its Comm Head into the store, and
// waking the browsers that read them.

package console

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/open-gitagent/openskydive/internal/computers"
	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/store"
)

const (
	// followRetry is how long the follower waits before asking a Comm Head
	// again, after a stream that broke or a Comm Head not reached.
	followRetry = 2 * time.Second
	// unreachedFor is how long a session's Comm Head may go unreached
	// before the Console ends the session failed: a computer turned off
	// or removed would otherwise leave it running for good, and the
	// records of a trigger waiting on it.
	unreachedFor = 15 * time.Minute
)

// errNotReached is a Comm Head that did not answer at all.
var errNotReached = errors.New("the computer's Comm Head could not be reached")

// unreachedWhy starts the reason of a session the Console ended as its
// Comm Head was not reached: one whose events are still read once it
// answers again.
const unreachedWhy = "the computer's Comm Head could not be reached for "

// follower keeps each session's events as its Comm Head sends them, from
// the last one kept on, and wakes the browsers reading them. Once a
// session has ended and every event is kept, it tells Comm Head, which
// then deletes its record. One Console follows its sessions alone.
type follower struct {
	ctx   context.Context
	reg   *computers.Registry
	st    keeper
	lg    *log.Logger
	retry time.Duration
	// unreached is how long a session's Comm Head may go unreached before
	// the session is ended needs_person; slowRetry how long the follower
	// then waits between tries.
	unreached, slowRetry time.Duration
	// notify is told of each session as it is kept on ending; nil tells
	// no one.
	notify func(store.Session)
	wg     sync.WaitGroup

	mu    sync.Mutex
	wakes map[string]chan struct{} // by session: closed at its next event
}

// newFollower returns a follower of the sessions in st, on the computers
// of reg, until ctx ends.
func newFollower(ctx context.Context, reg *computers.Registry, st keeper, lg *log.Logger) *follower {
	return &follower{ctx: ctx, reg: reg, st: st, lg: lg, retry: followRetry, unreached: unreachedFor, slowRetry: healthEvery, wakes: map[string]chan struct{}{}}
}

// resume follows every session whose Comm Head still has its record, as
// when the Console starts.
func (f *follower) resume(ctx context.Context) error {
	list, err := f.st.Following(ctx)
	if err != nil {
		return fmt.Errorf("resume following the sessions: %w", err)
	}
	for _, s := range list {
		f.start(s.ID)
	}
	return nil
}

// start follows session id in the background, until its Comm Head has
// deleted its record or the follower's context ends.
func (f *follower) start(id string) {
	f.wg.Add(1)
	go func() {
		defer f.wg.Done()
		f.follow(id)
	}()
}

// wait waits for every session followed to stop being followed, once the
// follower's context has ended.
func (f *follower) wait() {
	f.wg.Wait()
}

// follow follows session id, asking its Comm Head again a pause apart
// after each stream that broke, until it is done. A session whose Comm
// Head goes unreached for f.unreached ends needs_person, as whether the
// rows playing then were done is not known, and its Comm Head is then
// asked only every f.slowRetry: a computer turned off for good would
// otherwise be asked, and logged, every few seconds for as long as the
// Console runs. Once its Comm Head answers again, the events it missed
// are kept and its own end takes the Console's place. A failure is
// logged when it is not the one logged last.
func (f *follower) follow(id string) {
	var since time.Time // when its Comm Head stopped answering; zero while it answers
	said := ""          // the failure logged last
	for {
		done, err := f.once(id)
		if done {
			if err != nil {
				f.lg.Printf("session %s: %v", id, err)
			}
			return
		}
		wait := f.retry
		switch {
		case !errors.Is(err, errNotReached):
			since = time.Time{}
		case since.IsZero():
			since = time.Now()
		case time.Since(since) > f.unreached:
			if eerr := f.endUnreached(id); eerr != nil {
				f.lg.Printf("session %s: %v", id, eerr)
			}
			wait = f.slowRetry
		}
		switch {
		case err == nil:
			said = ""
		case errors.Is(err, errNotReached) && said != errNotReached.Error():
			said = errNotReached.Error()
			f.lg.Printf("session %s: %v; asking again until it answers", id, err)
		case !errors.Is(err, errNotReached) && said != err.Error():
			said = err.Error()
			f.lg.Printf("session %s: %v; asking again in %s", id, err, f.retry)
		}
		select {
		case <-f.ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// once follows session id once: its events, kept until session_ended,
// then Comm Head told to delete its record. It is done once that is kept,
// or when nothing more can come.
func (f *follower) once(id string) (done bool, err error) {
	ctx := f.ctx
	s, err := f.st.Session(ctx, id)
	if err != nil {
		return errors.Is(err, store.ErrNotFound), err
	}
	c, err := f.reg.Get(ctx, s.ComputerID)
	if errors.Is(err, computers.ErrNotFound) {
		return true, f.endRemoved(ctx, s)
	}
	if err != nil {
		return false, err
	}
	if cut := strings.HasPrefix(s.Reason, unreachedWhy); s.EndedAt.IsZero() || cut {
		ended, err := f.stream(ctx, s.ID, c, cut)
		if !ended {
			return false, err
		}
	}
	return f.forget(ctx, s.ID, c)
}

// stream reads session id's events from computer c's Comm Head, after the
// last one kept, keeping each and waking the session's readers. It is
// ended once session_ended is kept, or when Comm Head has no record of
// the session, which is then ended failed, unless the Console ended it
// already as cut short, when its end stays.
func (f *follower) stream(ctx context.Context, id string, c computers.Computer, cut bool) (ended bool, err error) {
	after, err := f.st.LastEventID(ctx, id)
	if err != nil {
		return false, err
	}
	req, err := commHeadRequest(ctx, c, http.MethodGet, "/v1/sessions/"+id+"/events", nil)
	if err != nil {
		return false, fmt.Errorf("follow the events: %w", err)
	}
	req.Header.Set("Last-Event-ID", strconv.FormatInt(after, 10))
	res, err := doCommHead(c, req)
	if err != nil {
		return false, fmt.Errorf("follow the events: %w: %w", errNotReached, err)
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		if cut {
			return true, nil
		}
		err := f.st.EndSession(ctx, id, protocol.OutcomeFailed,
			"the computer's Comm Head has no record of the session: it never started there, or its record was deleted")
		f.wakeUp(id)
		f.announce(ctx, id, err)
		return true, err
	case http.StatusUnauthorized:
		return false, errors.New("follow the events: the computer's Comm Head refused the access token")
	default:
		return false, fmt.Errorf("follow the events: the computer's Comm Head answered %s", res.Status)
	}
	events := protocol.NewEventReader(res.Body)
	for {
		e, raw, err := events.Next()
		switch {
		case errors.Is(err, io.EOF):
			return false, nil // the stream ended before the session: ask again
		case err != nil:
			return false, err
		}
		if err := f.st.AddEvent(ctx, id, store.Event{ID: e.ID, Kind: e.Kind, Raw: raw}); err != nil {
			return false, err
		}
		if e.Kind == protocol.KindSessionEnded {
			err := f.st.EndSession(ctx, id, e.Outcome, e.Text)
			f.wakeUp(id)
			f.announce(ctx, id, err)
			return err == nil, err
		}
		f.wakeUp(id)
	}
}

// forget tells computer c's Comm Head that every event of ended session id
// is kept, so it deletes its record, and keeps that it did. A record Comm
// Head no longer has counts as deleted.
func (f *follower) forget(ctx context.Context, id string, c computers.Computer) (done bool, err error) {
	status, reply, err := callCommHead(ctx, c, http.MethodDelete, "/v1/sessions/"+id, nil)
	switch {
	case err != nil:
		return false, err // errNotReached when it was not reached
	case status != http.StatusNoContent && status != http.StatusNotFound:
		return false, &commHeadRefused{"delete its record of the session", http.StatusText(status), reasonIn(reply)}
	}
	return true, f.st.ForgetSession(ctx, id)
}

// endUnreached ends session id needs_person as its Comm Head has not been
// reached for f.unreached, unless it has ended already: whether the rows
// playing then were done is not known, and a person must look before they
// play again. A trigger's records then say so to their caller, who would
// otherwise send a failed one again.
func (f *follower) endUnreached(id string) error {
	s, err := f.st.Session(f.ctx, id)
	if err != nil || !s.EndedAt.IsZero() {
		return err
	}
	why := fmt.Sprintf(unreachedWhy+"%s: whether the rows not yet ended were done is not known, so a person must check before they play again", f.unreached)
	err = f.st.EndSession(f.ctx, id, protocol.OutcomeNeedsPerson, why)
	f.wakeUp(id)
	f.announce(f.ctx, id, err)
	return err
}

// endRemoved ends session s, whose computer was removed, needs_person
// unless it has ended already, and stops following it. Its computer may
// still be playing its rows, so whether they were done is not known: a
// person must look before they play again, or they could play twice.
func (f *follower) endRemoved(ctx context.Context, s store.Session) error {
	if s.EndedAt.IsZero() {
		err := f.st.EndSession(ctx, s.ID, protocol.OutcomeNeedsPerson,
			"the computer was removed while the session ran: whether the rows not yet ended were done is not known, so a person must check before they play again")
		f.wakeUp(s.ID)
		f.announce(ctx, s.ID, err)
		if err != nil {
			return err
		}
	}
	return f.st.ForgetSession(ctx, s.ID)
}

// announce tells f.notify of session id as it was kept on ending, unless
// keeping its end failed (err) or no one is told. A session that never
// started, as on a busy computer, is not announced: a trigger's would be
// at each try.
func (f *follower) announce(ctx context.Context, id string, err error) {
	if f.notify == nil || err != nil {
		return
	}
	if s, err := f.st.Session(ctx, id); err == nil {
		f.notify(s)
	}
}

// endUnsent ends session id failed for why, as one its Comm Head never
// took or can no longer tell of, so no one follows it, and returns why.
func (f *follower) endUnsent(ctx context.Context, id string, why error) error {
	err := errors.Join(f.st.EndSession(ctx, id, protocol.OutcomeFailed, why.Error()), f.st.ForgetSession(ctx, id))
	f.wakeUp(id)
	if err != nil {
		return err
	}
	return why
}

// waiter is a channel closed when the next event of session id is kept,
// or the session ends.
func (f *follower) waiter(id string) <-chan struct{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	ch, ok := f.wakes[id]
	if !ok {
		ch = make(chan struct{})
		f.wakes[id] = ch
	}
	return ch
}

// wakeUp wakes every reader waiting on session id.
func (f *follower) wakeUp(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if ch, ok := f.wakes[id]; ok {
		close(ch)
		delete(f.wakes, id)
	}
}
