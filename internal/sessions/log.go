// A session's events, kept in a file on the computer.

// Package sessions keeps the sessions a computer runs: each one's events,
// in a file on the computer, and what plays it. It knows nothing of HTTP:
// Comm Head's handlers turn requests into calls on it.
package sessions

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// Log is one session's events, a line of JSON each, appended to a file
// before anything they record happens, so the record survives a crash and
// the Console's being out of reach. Each event gets the next id, from 1.
type Log struct {
	path string

	mu   sync.Mutex
	f    *os.File // nil once the session has ended: nothing more is written
	ends []int64  // where each event's line ends in the file: event n's at ends[n-1]
	// ended says session_ended is written, or the session is over without
	// it, when lost holds the session_ended the disk refused, which readers
	// are given from memory.
	ended   bool
	lost    *protocol.Event
	changed chan struct{} // closed, and made again, at each change
}

// createLog makes the file for a new session's events at path.
func createLog(path string) (*Log, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create the event file: %w", err)
	}
	return &Log{path: path, f: f, changed: make(chan struct{})}, nil
}

// openLog reads back the events of a session from an earlier run of Comm
// Head, to serve them until the Console has saved them. A last line cut
// short by a crash while it was written is dropped first.
func openLog(path string) (*Log, error) {
	if err := dropCutLine(path); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open the event file: %w", err)
	}
	events, ends, err := readEvents(f)
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	l := &Log{path: path, f: f, ends: ends, changed: make(chan struct{})}
	if n := len(events); n > 0 && events[n-1].Kind == protocol.KindSessionEnded {
		l.ended = true
		l.closeFile()
	}
	return l, nil
}

// Append gives e the next id and the time, and writes it to the file,
// synced to the disk, before it returns. It refuses any event after
// session_ended.
func (l *Log) Append(e protocol.Event) (protocol.Event, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.append(e)
}

// append is Append; callers hold l.mu. An event the disk takes only part
// of, or may not keep, is taken back, so the file holds whole events alone
// and the next event gets its id. Once session_ended is written the file
// is closed, as nothing more is.
func (l *Log) append(e protocol.Event) (protocol.Event, error) {
	if l.ended {
		return e, errors.New("the session has ended: no event is added after session_ended")
	}
	e.ID, e.At = int64(len(l.ends))+1, time.Now().UTC()
	b, err := json.Marshal(e)
	if err != nil {
		return e, fmt.Errorf("encode a %s event: %w", e.Kind, err)
	}
	if len(b) > protocol.MaxEvent {
		return e, fmt.Errorf("a %s event of %d bytes: %w", e.Kind, len(b), protocol.ErrTooLarge)
	}
	// Written at the end of the whole events, not appended: what a write
	// that failed left after them is written over, should taking it back
	// fail too.
	if _, err := l.f.WriteAt(append(b, '\n'), l.size()); err != nil {
		return e, l.takeBack(fmt.Errorf("write a %s event: %w", e.Kind, err))
	}
	if err := l.f.Sync(); err != nil {
		return e, l.takeBack(fmt.Errorf("sync the event file: %w", err))
	}
	l.ends = append(l.ends, l.size()+int64(len(b))+1)
	if e.Kind == protocol.KindSessionEnded {
		l.ended = true
		l.closeFile()
	}
	l.wake()
	return e, nil
}

// takeBack cuts the file back to its whole events after a write that
// failed, and returns why it failed. Callers hold l.mu.
func (l *Log) takeBack(failed error) error {
	if err := l.f.Truncate(l.size()); err != nil {
		return errors.Join(failed, fmt.Errorf("take the event back: %w", err))
	}
	return failed
}

// end ends the session with e, its session_ended, when the one its player
// gave could not be written: e is written as Append writes, or, when the
// disk refuses it too, kept in memory and given to readers as the last
// event, so a reader waiting for the session's end gets one. A restart of
// Comm Head then finds the session cut short and writes its end.
func (l *Log) end(e protocol.Event) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ended {
		return
	}
	if _, err := l.append(e); err == nil {
		return
	}
	e.ID, e.At = int64(len(l.ends))+1, time.Now().UTC()
	l.lost, l.ended = &e, true
	l.closeFile()
	l.wake()
}

// closeFile closes the file once nothing more is written to it, so an
// ended session holds no file open. The events are synced already, so a
// failure to close loses nothing. Callers hold l.mu.
func (l *Log) closeFile() {
	if l.f != nil {
		l.f.Close()
		l.f = nil
	}
}

// wake wakes every Wait. Callers hold l.mu.
func (l *Log) wake() {
	close(l.changed)
	l.changed = make(chan struct{})
}

// size is how many bytes of the file hold whole events. Callers hold l.mu.
func (l *Log) size() int64 {
	if len(l.ends) == 0 {
		return 0
	}
	return l.ends[len(l.ends)-1]
}

// After returns the events after id, in order, and whether the session has
// ended with the last of them. It reads those events alone, and only lines
// written whole, as it takes where they are in the file under the lock that
// Append holds while it writes; a session_ended the disk refused comes
// last, from memory.
func (l *Log) After(id int64) ([]protocol.Event, bool, error) {
	l.mu.Lock()
	ended, to := l.ended, l.size()
	from := to
	switch {
	case id <= 0:
		from = 0
	case id < int64(len(l.ends)):
		from = l.ends[id-1]
	}
	var lost []protocol.Event
	if l.lost != nil && l.lost.ID > id {
		lost = append(lost, *l.lost)
	}
	l.mu.Unlock()
	if from == to {
		return lost, ended, nil
	}
	f, err := os.Open(l.path)
	if err != nil {
		return nil, false, fmt.Errorf("open the event file: %w", err)
	}
	defer f.Close()
	events, _, err := readEvents(io.NewSectionReader(f, from, to-from))
	if err != nil {
		return nil, false, err
	}
	return append(events, lost...), ended, nil
}

// Wait returns once an event after id is written, the session has ended,
// or ctx ends, whichever comes first.
func (l *Log) Wait(ctx context.Context, id int64) {
	l.mu.Lock()
	if int64(len(l.ends)) > id || l.ended {
		l.mu.Unlock()
		return
	}
	changed := l.changed
	l.mu.Unlock()
	select {
	case <-changed:
	case <-ctx.Done():
	}
}

// Ended reports whether session_ended is written.
func (l *Log) Ended() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.ended
}

// close closes the file, unless the session's end closed it. A write
// after it fails, as on any closed file.
func (l *Log) close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return nil
	}
	return l.f.Close()
}

// dropCutLine cuts the file at path after its last whole line: one that
// does not end in a new line was being written when Comm Head stopped.
func dropCutLine(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read the event file: %w", err)
	}
	if len(b) == 0 || b[len(b)-1] == '\n' {
		return nil
	}
	if err := os.Truncate(path, int64(bytes.LastIndexByte(b, '\n')+1)); err != nil {
		return fmt.Errorf("drop the cut last line of the event file: %w", err)
	}
	return nil
}

// readEvents reads the events in r, a line each, and where each line ends,
// counted from r's start.
func readEvents(r io.Reader) ([]protocol.Event, []int64, error) {
	var out []protocol.Event
	var ends []int64
	var at int64
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), protocol.MaxEvent+1)
	for sc.Scan() {
		var e protocol.Event
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			return nil, nil, fmt.Errorf("read event %d of the file: %w", len(out)+1, err)
		}
		at += int64(len(sc.Bytes())) + 1
		out, ends = append(out, e), append(ends, at)
	}
	if err := sc.Err(); err != nil {
		return nil, nil, fmt.Errorf("read the event file: %w", err)
	}
	return out, ends, nil
}
