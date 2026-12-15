// Tests for Comm Head's health reply.

package protocol

import (
	"encoding/json"
	"testing"
)

// TestHealthExampleRoundTrips decodes the example health reply and expects
// it to encode back to the same bytes.
func TestHealthExampleRoundTrips(t *testing.T) {
	assertRoundTrip(t, "testdata/health.json", func(b []byte) (Health, error) {
		var h Health
		return h, json.Unmarshal(b, &h)
	})
}

// TestHealthFromANewerCommHead reads a reply with a field this build does not
// know and a protocol it does not speak, and expects the reply read and only
// the shared version spoken.
func TestHealthFromANewerCommHead(t *testing.T) {
	newer := `{"build":"v0.3.0","protocols":[1,2],"system":"linux","driver":"running","gitagent":"running","uptime":"3h"}`
	var h Health
	if err := json.Unmarshal([]byte(newer), &h); err != nil {
		t.Fatalf("a newer reply: %v", err)
	}
	if h.System != "linux" || h.Build != "v0.3.0" {
		t.Errorf("read as %+v, want a linux Comm Head v0.3.0", h)
	}
	if !h.Speaks(1) || !h.Speaks(2) || h.Speaks(3) {
		t.Errorf("speaks 1: %v, 2: %v, 3: %v; want true, true, false", h.Speaks(1), h.Speaks(2), h.Speaks(3))
	}
}
