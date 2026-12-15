// The computer's settings the Console sends (PUT /v1/settings): held by the
// driver they govern, kept so a restart finds them, changed only between
// sessions, and asked by every session's guard on each call.

package commhead

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/sessions"
)

// Settings are the computer's settings now.
func (d *Driver) Settings() protocol.Settings {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.settings
}

// setSettings makes s the computer's settings.
func (d *Driver) setSettings(s protocol.Settings) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.settings = s
}

// Pictures reports whether a picture of the screen may be taken now, as the
// computer's screenshots setting says. A session's guard asks it on each
// call; the setting does not change while a session runs.
func (d *Driver) Pictures() bool {
	return d.Settings().Screenshots != protocol.ScreenshotsOff
}

// unreadSettings are the settings Comm Head starts with when the file it
// keeps them in cannot be read: someone set them, and screenshots off is
// the safe guess until the Console sends them again.
var unreadSettings = protocol.Settings{Screenshots: protocol.ScreenshotsOff}

// loadSettings reads the settings the Console last set, kept in file; the
// defaults when file is "" or there is none yet. Settings that cannot be
// read are an error, with unreadSettings.
func loadSettings(file string) (protocol.Settings, error) {
	if file == "" {
		return protocol.DefaultSettings, nil
	}
	f, err := os.Open(file)
	if errors.Is(err, fs.ErrNotExist) {
		return protocol.DefaultSettings, nil
	}
	if err != nil {
		return unreadSettings, fmt.Errorf("read the settings in %s: %w", file, err)
	}
	defer f.Close()
	s, err := protocol.DecodeSettings(f)
	if err != nil {
		return unreadSettings, fmt.Errorf("read the settings in %s: %w", file, err)
	}
	return s, nil
}

// putSettings answers PUT /v1/settings: the Console's settings for this
// computer, kept in file for the next start and applied at once; 200 with
// the settings, 400 for settings Comm Head does not know. While a session
// runs they are refused, 409, so a session works with one setting from its
// start to its end. The sessions' lock is held through the change, so a
// session cannot start halfway through it, and two changes never mix.
func putSettings(d *Driver, c *sessions.Computer, file string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s, err := protocol.DecodeSettings(r.Body)
		if err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		err = c.WhileIdle(func() error {
			if err := keepJSON(file, s); err != nil {
				return fmt.Errorf("keep the settings: %w", err)
			}
			d.setSettings(s)
			return nil
		})
		switch {
		case errors.Is(err, sessions.ErrBusy):
			fail(w, http.StatusConflict, fmt.Errorf("the settings change only between sessions: %w", err))
			return
		case err != nil:
			fail(w, http.StatusInternalServerError, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(s)
	}
}
