// How the driver ends on Windows.

package main

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

// exit ends the driver at once, without the Java Access Bridge's own
// unload step. That step messages every Java app it knows and waits for
// each, so a Java app that has stopped answering would keep the driver from
// ever exiting. Should Windows refuse, the driver exits the usual way.
func exit(code int) {
	if err := windows.TerminateProcess(windows.CurrentProcess(), uint32(code)); err != nil {
		fmt.Fprintln(os.Stderr, "desktop-driver: end the process at once:", err)
	}
	os.Exit(code)
}
