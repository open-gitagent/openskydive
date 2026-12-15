// The Windows backend, for the driver built for Windows.

package main

import (
	"github.com/open-gitagent/openskydive/internal/desktop"
	"github.com/open-gitagent/openskydive/internal/desktop/windows"
)

// init makes the driver drive the Windows desktop.
func init() {
	newBackend = func() (desktop.Backend, error) {
		b, err := windows.New()
		if err != nil {
			return nil, err // not a nil *windows.Backend inside a non-nil desktop.Backend
		}
		return b, nil
	}
}
