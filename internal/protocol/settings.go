// A computer's settings, as the Console keeps them for it and sends them to
// its Comm Head (PUT /v1/settings).

package protocol

import (
	"fmt"
	"io"
)

// The screenshots settings.
const (
	ScreenshotsOn  = "on"
	ScreenshotsOff = "off"
)

// Settings are how a computer works for its sessions, as the Console keeps
// them and sends them to its Comm Head.
type Settings struct {
	// Screenshots is ScreenshotsOn or ScreenshotsOff: whether a session's
	// agent may take a screenshot of the computer's screen, which then
	// reaches its model. Off, none is taken for it: it reads the screen as
	// text alone. A person watching the screen live still sees it.
	Screenshots string `json:"screenshots"`
}

// DefaultSettings are a computer's settings until the Console sends any.
var DefaultSettings = Settings{Screenshots: ScreenshotsOn}

// Check is the one rule for settings, on both sides: each one of its
// words.
func (s Settings) Check() error {
	if s.Screenshots != ScreenshotsOn && s.Screenshots != ScreenshotsOff {
		return fmt.Errorf("screenshots is %q: use on or off", s.Screenshots)
	}
	return nil
}

// DecodeSettings reads a computer's settings, at most MaxSettings bytes,
// refusing a field Comm Head does not know and a word that is none of a
// setting's.
func DecodeSettings(r io.Reader) (Settings, error) {
	body, err := readBody(r, "settings", MaxSettings)
	if err != nil {
		return Settings{}, err
	}
	var s Settings
	if err := decodeStrict(body, "settings", &s); err != nil {
		return Settings{}, err
	}
	if err := s.Check(); err != nil {
		return Settings{}, fmt.Errorf("settings: %w", err)
	}
	return s, nil
}
