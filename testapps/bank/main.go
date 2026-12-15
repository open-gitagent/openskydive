// The test bank app's program: it serves the copy of a web ERP's
// bank-account setup that end-to-end runs play the bank workflow on.

// Command bank serves a copy of a web ERP's bank-account setup at /bank/:
//
//	go run ./testapps/bank -addr 127.0.0.1:8787
//
// Manage Bank Accounts lists the accounts saved and searches them; Create
// Bank Account picks its Country, Bank Name and Branch Name in "Search and
// Select" popups, then fills a five-step train whose GL accounts are picked
// segment by segment in popups within popups. Plain HTML with labels and
// roles, as such an ERP renders; the accounts live in memory, and
// POST /bank/reset forgets them. A computer playing the workflow reaches it
// at the address given, so -addr 0.0.0.0:8787 serves a test VM.
package main

import (
	"flag"
	"log"
	"net/http"
)

// main serves the app at -addr until the program is stopped.
func main() {
	addr := flag.String("addr", "127.0.0.1:8787", "the address to serve the app at")
	flag.Parse()
	log.Printf("the bank app at http://%s/bank/", *addr)
	log.Fatal(http.ListenAndServe(*addr, (&app{}).handler("/bank")))
}
