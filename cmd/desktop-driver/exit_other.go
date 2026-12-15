// How the driver ends on every system but Windows.

//go:build !windows

package main

import "os"

// exit ends the driver with code.
func exit(code int) { os.Exit(code) }
