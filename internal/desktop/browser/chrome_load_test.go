// Pages loaded into a real Chrome's window, in the tab it shows, rather
// than in a new window.

//go:build !windows

package browser

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

// TestChromeLoadsAPageIntoTheTabInFront checks that Load puts a page in
// the tab a window shows, answering once it has loaded, and opens no tab
// or window more.
func TestChromeLoadsAPageIntoTheTabInFront(t *testing.T) {
	l, _, send := withChrome(t)
	srv := httptest.NewServer(http.FileServer(http.Dir("testdata")))
	t.Cleanup(srv.Close)
	var made struct{ TargetID string }
	json.Unmarshal(send("Target.createTarget", map[string]string{"url": srv.URL + "/dates.html"}), &made)
	var attached struct{ SessionID string }
	json.Unmarshal(send("Target.attachToTarget", map[string]any{"targetId": made.TargetID, "flatten": true}), &attached)
	who := person{t: t, send: send, page: attached.SessionID}
	waitFor(t, who, "Dates")
	pages := NewPages(l, nil)
	ctx := context.Background()
	w := desktop.Window{App: "chrome", Title: "Dates"}
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		if _, ok, _ := pages.Tabs(ctx, w); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the extension never answered for the window")
		}
	}
	pageTargets := func() int {
		var got struct{ TargetInfos []struct{ Type string } }
		json.Unmarshal(send("Target.getTargets", map[string]any{}), &got)
		n := 0
		for _, ti := range got.TargetInfos {
			if ti.Type == "page" {
				n++
			}
		}
		return n
	}
	before := pageTargets()
	if err := pages.Load(ctx, w, []string{srv.URL + "/next.html"}); err != nil {
		t.Fatalf("load: %v", err)
	}
	if title := who.say(`document.title`); title != "Next" {
		t.Errorf("the tab shows %q once loaded, want Next", title)
	}
	if after := pageTargets(); after != before {
		t.Errorf("%d pages before the load, %d after: a tab or window was opened", before, after)
	}
}
