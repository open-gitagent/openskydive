// The macOS backend, for the driver built for macOS.

package main

import (
	"github.com/open-gitagent/openskydive/internal/desktop"
	"github.com/open-gitagent/openskydive/internal/desktop/macos"
)

// init makes the driver drive the Mac's desktop.
func init() {
	newBackend = func() (desktop.Backend, error) {
		b, err := macos.New()
		if err != nil {
			return nil, err // not a nil *macos.Backend inside a non-nil desktop.Backend
		}
		return b, nil
	}
}
