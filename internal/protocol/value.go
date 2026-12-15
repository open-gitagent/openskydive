// How a value read from the screen is judged against the value wanted.

package protocol

import "strings"

// SameValue reports whether a field's value read is the value wanted, as a
// person reads them: each run of spaces and line breaks one space, none at
// either end. A field that turns "\n" into "\r\n", or reads it as "\r" as
// Windows' Notepad does, still holds the lines it was given.
//
// The driver judges its sets and expect checks with it, and the runner its
// checks, so a check one passes the other passes too. A backend that picks
// an option by its name compares with it as well, so it picks what the read
// back will find.
func SameValue(read, want string) bool {
	return strings.Join(strings.Fields(read), " ") == strings.Join(strings.Fields(want), " ")
}
