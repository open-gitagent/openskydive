// GET /api/computers/{id}/screen: a picture of a computer's screen from its
// Comm Head, for a person watching it, each watch kept in the audit log.

package console

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/open-gitagent/openskydive/internal/store"
)

// errNoPicture is the error of a computer that gives no picture of its
// screen as its screenshots are turned off: a setting of the computer,
// answered 409, not a Comm Head that failed.
var errNoPicture = errors.New("there is no picture of the computer's screen: its screenshots are turned off (the computer's settings turn them on)")

// maxScreen is the largest picture of a screen the Console passes on. The
// driver shrinks one to 1568 pixels a side, a few MiB at most as a PNG.
const maxScreen = 16 << 20

// watchGap is how long after its last picture a watch has ended. A person
// watching asks for a picture every second or so, so one after a longer
// gap starts a new watch.
const watchGap = time.Minute

// watches are when each computer's screen was last shown, so a watch is
// kept in the audit log as it starts, not with every picture. A watch is a
// computer's: a second person watching it at the same time starts none,
// as the audit log cannot tell people apart until they sign in.
type watches struct {
	mu      sync.Mutex
	last    map[string]time.Time     // by computer id
	keeping map[string]chan struct{} // by computer id: closed once its watch's entry is kept, or not
}

// newWatches returns watches with none shown yet.
func newWatches() *watches {
	return &watches{last: map[string]time.Time{}, keeping: map[string]chan struct{}{}}
}

// shown notes a picture of computer id shown at now. A picture after
// watchGap or more with none starts a watch, and keep must keep it first:
// when keep fails, the picture is not shown, and the next one tries again.
// While a watch's entry is being kept, the computer's other pictures wait
// for it, so none is shown that the audit log does not cover; keep runs
// outside the lock, so a slow audit log holds up no other computer's
// picture. ctx ending stops the wait.
func (w *watches) shown(ctx context.Context, id string, now time.Time, keep func() error) error {
	w.mu.Lock()
	for {
		ch, ok := w.keeping[id]
		if !ok {
			break
		}
		w.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		}
		w.mu.Lock()
	}
	last, ok := w.last[id]
	if ok && now.Sub(last) < watchGap {
		w.last[id] = now
		w.mu.Unlock()
		return nil
	}
	done := make(chan struct{})
	w.keeping[id] = done
	w.mu.Unlock()
	err := keep()
	w.mu.Lock()
	if err == nil {
		w.last[id] = now
	}
	delete(w.keeping, id)
	close(done)
	w.mu.Unlock()
	return err
}

// showScreen answers GET /api/computers/{id}/screen: the picture the
// computer's Comm Head takes of its screen, a PNG the browser does not
// keep, or 502 with the computer's reason when it gives none. A picture
// that starts a watch is kept in the audit log as computer.watch before it
// is shown. tokenAsked says who watched, as the audit log says it.
func showScreen(p parts, tokenAsked bool) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		ctx := r.Context()
		c, err := p.reg.Get(ctx, r.PathValue("id"))
		if err != nil {
			return err
		}
		status, picture, err := callCommHeadUpTo(ctx, c, http.MethodGet, "/v1/screen", nil, maxScreen)
		switch {
		case err != nil:
			return err
		case status != http.StatusOK:
			if status == http.StatusConflict { // Comm Head's word for screenshots turned off
				return fmt.Errorf("%w: %s", errNoPicture, reasonIn(picture))
			}
			return &commHeadRefused{"show its screen", http.StatusText(status), reasonIn(picture)}
		}
		err = p.watched.shown(ctx, c.ID, time.Now(), func() error {
			e := store.AuditEntry{Actor: actorOf(tokenAsked), Action: "computer.watch", Subject: c.ID, Detail: cmp.Or(c.Name, c.ID)}
			return p.st.AddAudit(context.WithoutCancel(ctx), e)
		})
		if err != nil {
			return err
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(picture)
		return nil
	}
}

// streamScreen answers GET /api/computers/{id}/screen/stream: the
// computer's screen as it changes, passed on from its Comm Head as it
// comes, one JPEG after another in an answer that stays open until the
// person stops watching; 502 with the computer's reason when it gives no
// picture. The watch is kept in the audit log before anything is shown,
// as showScreen keeps one.
func streamScreen(p parts, tokenAsked bool) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		ctx := r.Context()
		c, err := p.reg.Get(ctx, r.PathValue("id"))
		if err != nil {
			return err
		}
		req, err := commHeadRequest(ctx, c, http.MethodGet, "/v1/screen/stream", nil)
		if err != nil {
			return fmt.Errorf("ask the computer's Comm Head: %w", err)
		}
		res, err := doCommHead(c, req)
		switch {
		case errors.Is(err, errNotSent):
			return &commHeadFailed{err}
		case err != nil:
			return &commHeadFailed{fmt.Errorf("%w: %w", errNotReached, err)}
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			why, _ := io.ReadAll(io.LimitReader(res.Body, maxBody))
			if res.StatusCode == http.StatusConflict {
				return fmt.Errorf("%w: %s", errNoPicture, reasonIn(why))
			}
			return &commHeadRefused{"show its screen", http.StatusText(res.StatusCode), reasonIn(why)}
		}
		keep := func() error {
			e := store.AuditEntry{Actor: actorOf(tokenAsked), Action: "computer.watch", Subject: c.ID, Detail: cmp.Or(c.Name, c.ID)}
			return p.st.AddAudit(context.WithoutCancel(ctx), e)
		}
		if err := p.watched.shown(ctx, c.ID, time.Now(), keep); err != nil {
			return err
		}
		// The stream's end is the watch's last picture, so a picture asked
		// for soon after belongs to the same watch.
		defer func() { p.watched.shown(context.WithoutCancel(ctx), c.ID, time.Now(), keep) }()
		w.Header().Set("Content-Type", res.Header.Get("Content-Type"))
		w.Header().Set("Cache-Control", "no-store")
		out := http.NewResponseController(w)
		part := make([]byte, 64<<10)
		for {
			n, err := res.Body.Read(part)
			if n > 0 {
				if _, err := w.Write(part[:n]); err != nil {
					return nil
				}
				out.Flush()
			}
			if err != nil {
				return nil
			}
		}
	}
}

// maxOffer is the most bytes of a browser's offer of a WebRTC connection,
// or of a computer's answer to one, the Console passes on.
const maxOffer = 64 << 10

// offerScreen answers POST /api/computers/{id}/screen/rtc: the browser's
// offer of a WebRTC connection, {"sdp": "..."}, passed to the computer's
// Comm Head, and its answer passed back. The screen's video then goes
// straight from the computer to the browser, not through the Console.
//
// The watch is kept in the audit log before the answer is given, as
// showScreen keeps one; a browser that gets no answer never connects, and
// the computer gives the connection up. A computer that has no video to
// give is answered as a Comm Head that refused, and the page shows the
// stream of pictures in its place.
func offerScreen(p parts, tokenAsked bool) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		ctx := r.Context()
		c, err := p.reg.Get(ctx, r.PathValue("id"))
		if err != nil {
			return err
		}
		var offer struct {
			SDP string `json:"sdp"`
		}
		if err := readBodyUpTo(w, r, &offer, maxOffer); err != nil {
			return err
		}
		status, answer, err := callCommHeadUpTo(ctx, c, http.MethodPost, "/v1/screen/rtc", offer, maxOffer)
		switch {
		case err != nil:
			return err
		case status == http.StatusConflict:
			return fmt.Errorf("%w: %s", errNoPicture, reasonIn(answer))
		case status != http.StatusOK:
			return &commHeadRefused{"show its screen as video", http.StatusText(status), reasonIn(answer)}
		}
		err = p.watched.shown(ctx, c.ID, time.Now(), func() error {
			e := store.AuditEntry{Actor: actorOf(tokenAsked), Action: "computer.watch", Subject: c.ID, Detail: cmp.Or(c.Name, c.ID)}
			return p.st.AddAudit(context.WithoutCancel(ctx), e)
		})
		if err != nil {
			return err
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(answer)
		return nil
	}
}
