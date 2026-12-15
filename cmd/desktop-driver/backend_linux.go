// The Linux backend, for the driver built for Linux.

package main

import (
	"github.com/open-gitagent/openskydive/internal/desktop"
	"github.com/open-gitagent/openskydive/internal/desktop/linux"
)

// init makes the driver drive the Linux desktop on X11.
func init() {
	newBackend = func() (desktop.Backend, error) {
		b, err := linux.New()
		if err != nil {
			return nil, err // not a nil *linux.Backend inside a non-nil desktop.Backend
		}
		return b, nil
	}
}
