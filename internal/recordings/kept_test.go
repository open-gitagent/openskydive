// Tests for a recording kept in a store and made again from it: its
// actions kept with no sealed value, and the recording rebuilt from them
// giving the same draft.

package recordings

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// TestARecordingRebuiltFromWhatIsKeptGivesTheSameDraft checks that a
// recording's draft never names an element by a sealed sample value, as
// a field named by what it holds; that its actions, as Stored keeps them,
// hold no sealed sample value, in a value, an element's name or the
// evidence; and that a recording made again from them (Restored), with
// the same marks, gives the very draft the first one gave, the sealed
// value still bound to its column.
func TestARecordingRebuiltFromWhatIsKeptGivesTheSameDraft(t *testing.T) {
	on := func(role, name string) protocol.Target {
		return protocol.Target{Window: "Practice form", App: "msedge", Role: role, Name: name}
	}
	ev := func(c protocol.Captured, changes ...string) protocol.Captured {
		c.Evidence = &protocol.Evidence{Around: `form "Practice form"` + "\n  textbox \"Account\" = \"4410003\"", Changes: changes}
		return c
	}
	submit := one(protocol.CapturedClick, on("button", "Submit"), "")
	submit.Submits = true
	actions := []protocol.Captured{
		ev(one(protocol.CapturedSet, on("textbox", "Name"), "Ravi"), `~ textbox "Name": "" → "Ravi"`),
		ev(one(protocol.CapturedSet, on("textbox", "Account"), "4410003"), `~ textbox "Account": "" → "4410003"`),
		ev(one(protocol.CapturedPress, on("textbox", "4410003"), "tab")),
		ev(one(protocol.CapturedSet, on("textbox", "City"), "Pune"), `~ textbox "City": "" → "Pune"`),
		ev(submit, `+ text "Saved 4410003 for Ravi"`),
	}

	first, err := Start([]string{"name", "account_number"}, []string{"account_number"}, map[string]string{"name": "Ravi", "account_number": "4410003"})
	if err != nil {
		t.Fatal(err)
	}
	var kept []protocol.Captured
	for _, c := range actions {
		first.Add(c)
		kept = append(kept, first.Stored(c))
	}
	city := slices.IndexFunc(first.Steps(), func(s Step) bool { return s.Set != nil && s.Set.Name == "City" })
	marks := []Mark{{Kind: MarkValue, Step: city, Value: "Mumbai"}, {Kind: MarkDelete, Step: 0}}
	for _, m := range marks {
		if err := first.Mark(m); err != nil {
			t.Fatal(err)
		}
	}
	want, err := first.Finish("Practice form", "windows")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(want.Text, "${{ row.account_number }}") || strings.Contains(want.Text, "4410003") {
		t.Fatalf("the first draft binds no sealed column, or holds its value:\n%s", want.Text)
	}
	b, _ := json.Marshal(kept)
	if strings.Contains(string(b), "4410003") {
		t.Errorf("a sealed value is in what is kept:\n%s", b)
	}

	again := Restored(first.Columns(), first.Sealed(), first.Sample())
	for _, c := range kept {
		again.Add(c)
	}
	for _, m := range marks {
		if err := again.Mark(m); err != nil {
			t.Fatal(err)
		}
	}
	got, err := again.Finish("Practice form", "windows")
	if err != nil || got.Text != want.Text {
		t.Errorf("the rebuilt draft: %v\n%s\nwant\n%s", err, got.Text, want.Text)
	}
	if len(got.Problems) != len(want.Problems) || len(got.Suggestions) != len(want.Suggestions) {
		t.Errorf("the rebuilt draft's problems %+v and suggestions %+v; want %+v, %+v", got.Problems, got.Suggestions, want.Problems, want.Suggestions)
	}
	if s := again.Sample(); s["name"] != "Ravi" || strings.Contains(strings.Join(again.Sealed(), ""), "4410003") {
		t.Errorf("the rebuilt sample: %+v", s)
	}
	if evidence, _ := json.Marshal(again.Evidence()); strings.Contains(string(evidence), "4410003") {
		t.Errorf("the rebuilt evidence holds the sealed value: %s", evidence)
	}
}
