// The ending of a program's file on macOS and Linux.

//go:build !windows

package main

// programEnding is what a program's file name ends with: nothing, on macOS
// and Linux.
const programEnding = ""
