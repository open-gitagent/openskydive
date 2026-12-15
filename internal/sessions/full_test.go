// A test of a full disk, with the file size limit standing in for one: a
// limit only Unix systems have.

//go:build darwin || linux

package sessions

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// limitFiles limits the files this program writes to n bytes until undo is
// called: a write past it fails, part written, as on a full disk. SIGXFSZ,
// which would stop the program, is ignored meanwhile.
func limitFiles(n int64) (undo func(), err error) {
	var was syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &was); err != nil {
		return nil, err
	}
	signal.Ignore(syscall.SIGXFSZ)
	limit := was
	limit.Cur = uint64(n)
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
		signal.Reset(syscall.SIGXFSZ)
		return nil, err
	}
	return func() {
		syscall.Setrlimit(syscall.RLIMIT_FSIZE, &was)
		signal.Reset(syscall.SIGXFSZ)
	}, nil
}

// TestAFullDiskLeavesOnlyWholeEvents checks that an event the disk takes
// only part of is refused and taken back, so the next event gets its id
// and readers read whole events; that a session whose end the full disk
// refuses still gives its readers a session_ended; and that the file holds
// whole events alone, as a restart reads it.
func TestAFullDiskLeavesOnlyWholeEvents(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "s1.jsonl")
	var refused, limited error
	var undo func()
	play := func(_ context.Context, s *Session) (string, string) {
		s.Emit(protocol.Event{Kind: protocol.KindStepStarted, Step: "open"})
		fi, err := os.Stat(path)
		if err != nil {
			limited = err
			return protocol.OutcomeFailed, err.Error()
		}
		lift, err := limitFiles(fi.Size() + 20)
		if err != nil {
			limited = err
			return protocol.OutcomeFailed, err.Error()
		}
		_, refused = s.Emit(protocol.Event{Kind: protocol.KindMessage, Text: strings.Repeat("x", 200)})
		lift()
		s.Emit(protocol.Event{Kind: protocol.KindStepDone, Step: "open"})
		if fi, err = os.Stat(path); err == nil {
			undo, err = limitFiles(fi.Size() + 20) // the end does not fit either
		}
		limited = err
		return protocol.OutcomeDone, "every step done"
	}
	c, err := Open(dir, play, quiet)
	if err != nil {
		t.Fatal(err)
	}
	c.Start(sent("s1"))
	l, _ := c.Log("s1")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for !l.Ended() && ctx.Err() == nil {
		l.Wait(ctx, 1<<62)
	}
	if undo != nil {
		undo()
	}
	if limited != nil {
		t.Fatalf("limit the files: %v", limited)
	}
	if refused == nil {
		t.Error("an event the disk took only part of was not refused")
	}
	events, done, err := l.After(0)
	want := []string{protocol.KindSessionStarted, protocol.KindStepStarted, protocol.KindStepDone, protocol.KindSessionEnded}
	if err != nil || !done || !slices.Equal(kinds(events), want) {
		t.Fatalf("the events read: %+v, %v, %v; want %v", events, done, err, want)
	}
	for i, e := range events {
		if e.ID != int64(i+1) {
			t.Errorf("event %d has id %d", i+1, e.ID)
		}
	}
	if last := events[3]; last.Outcome != protocol.OutcomeDone || !strings.Contains(last.Text, "could not be written") {
		t.Errorf("the end given from memory: %+v", last)
	}
	c.Close()

	again, err := Open(dir, steps, quiet)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	reread := ended(t, again, "s1")
	if !slices.Equal(kinds(reread), want) || reread[3].ID != 4 || reread[3].Text != cutShort {
		t.Errorf("the file read after a restart: %+v", reread)
	}
}
