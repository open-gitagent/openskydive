// Tests for a computer's settings as the Console sends them.

package protocol

import (
	"strings"
	"testing"
)

// TestSettingsAreReadStrictly checks that screenshots on and off are taken,
// and that another word, a field Comm Head does not know, or a body that is
// not settings is refused.
func TestSettingsAreReadStrictly(t *testing.T) {
	for _, c := range []struct {
		body string
		want Settings
		ok   bool
	}{
		{`{"screenshots": "on"}`, Settings{Screenshots: ScreenshotsOn}, true},
		{`{"screenshots": "off"}`, Settings{Screenshots: ScreenshotsOff}, true},
		{`{"screenshots": "maybe"}`, Settings{}, false},
		{`{"screenshots": ""}`, Settings{}, false},
		{`{"screenshots": "off", "pace": "human"}`, Settings{}, false},
		{`[]`, Settings{}, false},
	} {
		got, err := DecodeSettings(strings.NewReader(c.body))
		if (err == nil) != c.ok || got != c.want {
			t.Errorf("%s: %+v, %v", c.body, got, err)
		}
	}
}
