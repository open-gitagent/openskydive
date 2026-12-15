// Tests for the Console's server: shutting down while a browser reads a
// session's events.

package console

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// lines is a log a test reads while the Console writes it.
type lines struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

// Write keeps p.
func (l *lines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

// after waits for a line holding mark, and returns what follows mark on it.
func (l *lines) after(t *testing.T, mark string) string {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		l.mu.Lock()
		text := l.buf.String()
		l.mu.Unlock()
		if _, rest, ok := strings.Cut(text, mark); ok {
			return strings.TrimSpace(strings.SplitN(rest, "\n", 2)[0])
		}
	}
	t.Fatalf("the log never said %q", mark)
	return ""
}

// TestShuttingDownEndsTheEventStreams checks that the Console stops at
// once, and cleanly, while a browser reads a running session's events:
// the stream ends with the shutdown instead of holding it up to its limit.
func TestShuttingDownEndsTheEventStreams(t *testing.T) {
	c := startCommHead(t, false, false)
	c.mu.Lock()
	c.endless = true
	c.mu.Unlock()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	logged := &lines{}
	served := make(chan error, 1)
	go func() {
		served <- Serve(ctx, Config{Addr: "127.0.0.1:0", Web: t.TempDir()}, log.New(logged, "", 0))
	}()
	base := "http://" + logged.after(t, "is listening on")
	post := func(path, body string) string {
		res, err := http.Post(base+path, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != http.StatusCreated {
			t.Fatalf("%s: %s %s", path, res.Status, b)
		}
		return string(b)
	}
	pc := decode[computer](t, post("/api/computers", body(t, map[string]string{"name": "Bank AVD", "address": c.srv.URL})))
	wf := decode[workflow](t, post("/api/workflows", body(t, map[string]string{"file": banking})))
	s := decode[session](t, post("/api/sessions", body(t, map[string]any{"computer": pc.ID, "workflow": wf.ID, "mode": "as_recorded", "rows_csv": oneRow})))
	res, err := http.Get(base + "/api/sessions/" + s.ID + "/events")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if _, err := bufio.NewReader(res.Body).ReadString('\n'); err != nil {
		t.Fatalf("the stream: %v", err)
	}
	start := time.Now()
	cancel()
	select {
	case err := <-served:
		if err != nil || time.Since(start) > 5*time.Second {
			t.Errorf("shut down in %s: %v", time.Since(start), err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the Console never stopped")
	}
}
