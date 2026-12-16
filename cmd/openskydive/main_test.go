// Tests for unpacking the programs a person's download holds.

package main

import (
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

// TestThePayloadIsUnpackedOnce checks unpack: every file lands under the
// folder as it is laid out, and a folder already unpacked is left as it
// is, so a second start does not write over programs that run.
func TestThePayloadIsUnpackedOnce(t *testing.T) {
	files := fstest.MapFS{"launch.ps1": {Data: []byte("start")}, "bin/console.exe": {Data: []byte("program")}}
	dir := filepath.Join(t.TempDir(), "app-1")
	if err := unpack(files, dir); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "bin", "console.exe")); err != nil || string(b) != "program" {
		t.Fatalf("the program: %q, %v", b, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "launch.ps1"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := unpack(files, dir); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "launch.ps1")); string(b) != "changed" {
		t.Errorf("a folder already unpacked was written over: %q", b)
	}
}

// TestAnUnpackingCutShortIsDoneAgain checks that a folder without the
// mark of a whole unpacking is filled again.
func TestAnUnpackingCutShortIsDoneAgain(t *testing.T) {
	files := fstest.MapFS{"launch.ps1": {Data: []byte("start")}}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "launch.ps1"), []byte("half"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := unpack(files, dir); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "launch.ps1")); string(b) != "start" {
		t.Errorf("the file was left half written: %q", b)
	}
}
