// Pages of the web's harder patterns, in testdata, each recorded once by a
// scripted person in a real Chrome and played with other rows by the real
// runner, as the practice set is: look-alike buttons in plain cards, a select
// made of custom elements, a virtualized list, a date field of sections, a rich-text editor, a
// progress bar waited for.

//go:build !windows

package browser

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

// edges are the testdata pages played as the practice set's pages are.
var edges = []practice{
	{
		// Cards that are plain divs, each with the same "Add to cart", told
		// apart by the title each shows.
		page:    "cards.html",
		columns: []string{"item_1", "item_2"},
		rows:    [3][]string{{"Bike Light", "Onesie"}, {"Bolt T-Shirt", "Fleece Jacket"}, {"Backpack", "Bike Light"}},
		do: func(who person, row map[string]string) {
			for _, c := range []string{"item_1", "item_2"} {
				who.pressOn(`[...document.querySelectorAll(".item")].find((i) => i.querySelector(".title").textContent === ` + strconv.Quote(row[c]) + `).querySelector("button")`)
			}
			who.press("#save")
		},
		holds: func(row map[string]string) string { return row["item_1"] + ", " + row["item_2"] },
	},
	{
		// A select made of custom elements: its box and list in its shadow
		// root, each option a custom element of the option role whose own
		// shadow root's part takes the press.
		page:    "webselect.html",
		columns: []string{"size"},
		rows:    [3][]string{{"Medium"}, {"Extra large"}, {"Small"}},
		do: func(who person, row map[string]string) {
			who.pressOn(`document.querySelector("x-select").shadowRoot.querySelector(".combobox")`)
			time.Sleep(300 * time.Millisecond)
			who.pressOn(`[...document.querySelectorAll("x-option")].find((o) => o.textContent === ` + strconv.Quote(row["size"]) + `).shadowRoot.querySelector(".option")`)
			who.press("#save")
		},
		holds: func(row map[string]string) string { return row["size"] },
	},
	{
		// A virtualized list: a row is in the page only once the list is
		// scrolled to it, and shows its place ("40 of 1000").
		page:    "virtual.html",
		columns: []string{"person"},
		rows:    [3][]string{{"Person 0040"}, {"Person 0310"}, {"Person 0712"}},
		do: func(who person, row map[string]string) {
			pick := `[...document.querySelectorAll("#list [role=listitem]")].find((r) => r.firstChild.textContent === ` + strconv.Quote(row["person"]) + `)`
			for range 100 {
				if who.say(`String(!!(`+pick+`) && (`+pick+`).getBoundingClientRect().bottom < document.getElementById("list").getBoundingClientRect().bottom)`) == "true" {
					break
				}
				who.send("Input.dispatchMouseEvent", map[string]any{"type": "mouseWheel", "x": 100, "y": 120, "deltaX": 0, "deltaY": 100}, who.page)
				time.Sleep(50 * time.Millisecond)
			}
			who.pressOn(pick + `.querySelector("button")`)
			who.press("#save")
		},
		holds: func(row map[string]string) string { return row["person"] },
	},
	{
		// A date field made of sections, month, day and year, each a spin
		// button the keys type into, the focus moving on by itself.
		page:    "sections.html",
		columns: []string{"date"},
		rows:    [3][]string{{"08/15/1995"}, {"02/03/2001"}, {"11/28/1988"}},
		do: func(who person, row map[string]string) {
			who.pressOn(`document.querySelector("[aria-label=Month]")`)
			who.typeText(strings.ReplaceAll(row["date"], "/", ""))
			who.key("Tab", 9)
			who.press("#save")
		},
		holds: func(row map[string]string) string { return row["date"] },
	},
	{
		// A rich-text editor that holds a line already: two lines added at
		// its end, the second's part bold by the keys that bold, each line
		// begun with Enter.
		page:    "editor.html",
		columns: []string{"line", "name", "task"},
		rows:    [3][]string{{"Note for ", "Asha", "Call the bank"}, {"Note for ", "Bilal", "Pay the rent"}, {"Note for ", "Chen", "Book the hall"}},
		do: func(who person, row map[string]string) {
			who.pressOn(`document.getElementById("editor")`)
			enter := func() {
				who.send("Input.dispatchKeyEvent", map[string]any{"type": "keyDown", "key": "Enter", "code": "Enter", "windowsVirtualKeyCode": 13, "text": "\r"}, who.page)
				who.send("Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": "Enter", "code": "Enter", "windowsVirtualKeyCode": 13}, who.page)
			}
			bold := func() {
				for _, kind := range []string{"keyDown", "keyUp"} {
					who.send("Input.dispatchKeyEvent", map[string]any{"type": kind, "key": "b", "code": "KeyB", "windowsVirtualKeyCode": 66, "modifiers": 4}, who.page)
				}
			}
			enter()
			who.typeText(row["line"])
			bold()
			who.typeText(row["name"])
			bold()
			enter()
			who.typeText(row["task"])
			who.press("#save")
		},
		holds: func(row map[string]string) string {
			return "To do: | " + row["line"] + row["name"] + " | " + row["task"] + " [" + row["name"] + "]"
		},
	},
	{
		// A progress bar a press sets going: the person waits for it to
		// show 75 % before the press that stops it. The task takes no
		// value: it plays once.
		page: "progress.html",
		do: func(who person, _ map[string]string) {
			who.press("#start")
			for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
				if v, _ := strconv.Atoi(who.say(`document.getElementById("bar").getAttribute("aria-valuenow")`)); v >= 75 {
					break
				}
			}
			who.press("#stop")
		},
		holds: func(map[string]string) string { return "stopped near 75" },
	},
}

// TestEdgePagesPlayWithOtherRows records each of the edge pages with its
// first row, drafts the workflow by the recording's rules alone, and plays
// it with the other two rows through the real driver and runner; each
// page must end holding both rows' values, the session done.
func TestEdgePagesPlayWithOtherRows(t *testing.T) {
	d, who, scr, base := practiceDriver(t, "testdata")
	for _, p := range edges {
		t.Run(p.page, func(t *testing.T) {
			text, err := record(t, d, who, base+"/"+p.page, p)
			if err != nil {
				t.Fatalf("record: %v", err)
			}
			t.Logf("the draft:\n%s", text)
			if why := play(t, d, scr, text, p); why != "" {
				t.Errorf("did not play: %s", why)
			}
		})
	}
}
