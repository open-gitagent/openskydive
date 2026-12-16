// Tests of a call through the guard: what it lets through, asks a person
// about, sends the driver, records and gives back, against a pretend driver
// in a pretend session.

package guard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/open-gitagent/openskydive/internal/desktop"
	"github.com/open-gitagent/openskydive/internal/protocol"
)

// fakeDriver is a pretend driver. It keeps each call exactly as it was sent,
// and answers with the result results holds for its tool, else what answer
// gives, by default a result that says "done", or fails with err.
type fakeDriver struct {
	calls   []call
	results map[string]string
	answer  func(args json.RawMessage) string
	err     error
}

// call is one call as the driver was sent it.
type call struct {
	tool string
	args json.RawMessage
}

// Call keeps the call and answers it.
func (d *fakeDriver) Call(_ context.Context, tool string, args any) (json.RawMessage, error) {
	raw, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	d.calls = append(d.calls, call{tool, raw})
	switch {
	case d.err != nil:
		return nil, d.err
	case d.results[tool] != "":
		return json.RawMessage(d.results[tool]), nil
	case d.answer != nil:
		return json.RawMessage(d.answer(raw)), nil
	}
	return json.RawMessage(textResult("done")), nil
}

// textResult is a driver's result that says text.
func textResult(text string) string {
	b, err := json.Marshal(map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": false})
	if err != nil {
		panic(err)
	}
	return string(b)
}

// fakeSession is a pretend session. It keeps the events the guard emits and
// the questions it asks a person, and answers each question with decision,
// or fails it with askErr.
type fakeSession struct {
	events    []protocol.Event
	questions []string
	decision  string
	askErr    error
}

// emit keeps an event.
func (s *fakeSession) emit(e protocol.Event) (protocol.Event, error) {
	s.events = append(s.events, e)
	return e, nil
}

// ask keeps a question and answers it.
func (s *fakeSession) ask(_ context.Context, id, question string) (protocol.Approval, error) {
	s.questions = append(s.questions, question)
	if s.askErr != nil {
		return protocol.Approval{}, s.askErr
	}
	return protocol.Approval{ID: id, Decision: s.decision}, nil
}

// rig is a guard over a pretend driver, in a pretend session.
type rig struct {
	g       *Guard
	driver  *fakeDriver
	session *fakeSession
}

// newRig returns a rig whose guard has the permissions and sealed values
// given, and whose session approves whatever it is asked.
func newRig(t *testing.T, permissions []string, sealed map[string]string) *rig {
	t.Helper()
	r := &rig{driver: &fakeDriver{}, session: &fakeSession{decision: protocol.DecisionApprove}}
	g, err := New(r.driver, Rules{Permissions: permissions, Sealed: sealed}, r.session.ask, r.session.emit)
	if err != nil {
		t.Fatal(err)
	}
	r.g = g
	return r
}

// call calls tool through the guard with args, written as JSON.
func (r *rig) call(tool, args string) (json.RawMessage, error) {
	return r.g.Call(context.Background(), tool, json.RawMessage(args))
}

// typed returns the text the driver is sent when a call types text: each
// reference in it comes out as the value it stands for.
func (r *rig) typed(t *testing.T, text string) string {
	t.Helper()
	args, err := json.Marshal(map[string]string{"element_token": "s1:1", "text": text})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.call("type_keys", string(args)); err != nil {
		t.Fatalf("type %s: %v", text, err)
	}
	var got struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(r.driver.calls[len(r.driver.calls)-1].args, &got); err != nil {
		t.Fatal(err)
	}
	return got.Text
}

// eventsJSON returns the session's events as they would be written, one
// per line.
func (r *rig) eventsJSON(t *testing.T) string {
	t.Helper()
	var b strings.Builder
	for _, e := range r.session.events {
		line, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	return b.String()
}

// firstText returns the text of a result's first content item.
func firstText(t *testing.T, res json.RawMessage) string {
	t.Helper()
	var r struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(res, &r); err != nil || len(r.Content) == 0 {
		t.Fatalf("result %s: %v", res, err)
	}
	return r.Content[0].Text
}

// TestPermissionsAllowOrRefuseEachCall checks that a call goes only when the
// session's permissions name its tool or its group, that a refusal says
// which permission is missing, and that a refused call is recorded but never
// reaches the driver. A batch is judged with each of its steps.
func TestPermissionsAllowOrRefuseEachCall(t *testing.T) {
	for _, c := range []struct {
		permissions []string
		tool, args  string
		refused     string // what the refusal says; "" when the call goes
	}{
		{nil, "send_key", `{"key":"enter"}`, ""},
		{nil, "read_screen", `{}`, ""},
		{[]string{"read"}, "read_window", `{"pid":7}`, ""},
		{[]string{"read"}, "click_element", `{"element_token":"s1:1"}`, `click_element needs the permission "click_element" or "act"`},
		{[]string{"act"}, "read_window", `{"pid":7}`, `read_window needs the permission "read_window" or "read"`},
		{[]string{"read", "send_key"}, "send_key", `{"key":"tab"}`, ""},
		{[]string{"read", "send_key"}, "type_keys", `{"text":"x"}`, `type_keys needs the permission "type_keys" or "act"`},
		{[]string{"screenshots"}, "read_screen", `{}`, `read_screen needs the permission "read_screen" or "read"`},
		{[]string{"read", "run_batch"}, "run_batch", `{"steps":[{"tool":"read_window","args":{"pid":7}}]}`, ""},
		{[]string{"read", "run_batch"}, "run_batch", `{"steps":[{"tool":"read_window"},{"tool":"computer__type_keys","args":{"text":"x"}}]}`,
			`step 2: type_keys needs the permission "type_keys" or "act"`},
		{[]string{"read", "run_batch"}, "run_batch", `{"steps":[{"tool":"functions.read_window"},{"tool":"functions.type_keys","args":{"text":"x"}}]}`,
			`step 2: type_keys needs the permission "type_keys" or "act"`},
		{[]string{"read"}, "run_batch", `{"steps":[{"tool":"read_window"}]}`, `run_batch needs the permission "run_batch" or "act"`},
		{nil, "format_disk", `{}`, "format_disk is not one of the driver's tools"},
		{nil, "start_recording", `{}`, "start_recording is the person's recording, which Comm Head runs: a session never calls it"},
		{nil, "click_element", `["s1:1"]`, "its arguments are not a JSON object"},
	} {
		r := newRig(t, c.permissions, nil)
		_, err := r.call(c.tool, c.args)
		if c.refused == "" {
			if err != nil || len(r.driver.calls) != 1 {
				t.Errorf("%v %s: %v, %d calls", c.permissions, c.tool, err, len(r.driver.calls))
			}
			if len(r.session.events) != 2 || r.session.events[0].Decision != protocol.DecisionAllow {
				t.Errorf("%v %s: events %+v", c.permissions, c.tool, r.session.events)
			}
			continue
		}
		if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), c.refused) {
			t.Errorf("%v %s: %v, want a refusal saying %s", c.permissions, c.tool, err, c.refused)
		}
		if len(r.driver.calls) != 0 {
			t.Errorf("%v %s: a refused call reached the driver", c.permissions, c.tool)
		}
		if es := r.session.events; len(es) != 1 || es[0].Kind != protocol.KindToolCall || es[0].Decision != protocol.DecisionRefuse ||
			!strings.Contains(es[0].Text, c.refused) {
			t.Errorf("%v %s: events %+v", c.permissions, c.tool, es)
		}
	}
}

// TestNewRefusesWhatItCannotApply checks that New refuses permission words
// it does not know, naming each, a sealed value's name that cannot be a
// reference, and a value too short to tell from ordinary text.
func TestNewRefusesWhatItCannotApply(t *testing.T) {
	_, err := New(&fakeDriver{}, Rules{Permissions: []string{"read", "write", "approve:everything", "approve:screenshots"}}, nil, nil)
	if err == nil {
		t.Fatal("unknown permissions were taken")
	}
	for _, word := range []string{`"write"`, `"approve:everything"`, `"approve:screenshots"`} {
		if !strings.Contains(err.Error(), word) {
			t.Errorf("the refusal does not name %s: %v", word, err)
		}
	}
	for _, sealed := range []map[string]string{{"Bad": "12345"}, {"9lives": "12345"}, {"-pin": "12345"}, {"pin code": "12345"},
		{"pin": "123"}, {"pin": "  12 3 "}, {"pin": "1-2-3"}} {
		if _, err := New(&fakeDriver{}, Rules{Sealed: sealed}, nil, nil); err == nil {
			t.Errorf("%q was taken", sealed)
		}
	}
	if _, err := New(&fakeDriver{}, Rules{Permissions: []string{"read", "act", "screenshots", "approve:act", "approve:read_screen"},
		Sealed: map[string]string{"bank_account": "123456789012", "ebs-password": "Tr0ub4dor&3x", "rule": "-- --"}}, nil, nil); err != nil {
		t.Fatal(err)
	}
}

// TestAPersonApprovesFirstWherePermissionsSay checks that a call an approve:
// permission covers waits for a person: the question names the tool and its
// arguments with references, never values; an approval lets it go; a
// refusal, or no answer, refuses it. A batch with such a step asks once, and
// a call no approval covers asks nothing.
func TestAPersonApprovesFirstWherePermissionsSay(t *testing.T) {
	r := newRig(t, []string{"read", "act", "approve:type_keys"}, map[string]string{"ebs_password": "Tr0ub4dor&3x"})
	if _, err := r.call("click_element", `{"element_token":"s1:1"}`); err != nil || len(r.session.questions) != 0 {
		t.Fatalf("a call no approval covers: %v, asked %q", err, r.session.questions)
	}

	if _, err := r.call("type_keys", `{"element_token":"s1:2","text":"⟪ebs_password⟫"}`); err != nil || len(r.driver.calls) != 2 {
		t.Fatalf("an approved call: %v, %d calls", err, len(r.driver.calls))
	}
	if q := r.session.questions; len(q) != 1 || !strings.Contains(q[0], "type_keys") || !strings.Contains(q[0], "⟪ebs_password⟫") ||
		strings.Contains(q[0], "Tr0ub4dor") {
		t.Fatalf("asked %q", q)
	}

	r.session.decision = protocol.DecisionRefuse
	if _, err := r.call("type_keys", `{"text":"x"}`); !errors.Is(err, ErrRefused) || len(r.driver.calls) != 2 {
		t.Fatalf("a call a person refused: %v, %d calls", err, len(r.driver.calls))
	}
	if last := r.session.events[len(r.session.events)-1]; last.Kind != protocol.KindToolCall || last.Decision != protocol.DecisionRefuse {
		t.Fatalf("a call a person refused is recorded as %+v", last)
	}

	r.session.decision, r.session.askErr = protocol.DecisionApprove, context.Canceled
	if _, err := r.call("type_keys", `{"text":"x"}`); !errors.Is(err, ErrRefused) || len(r.driver.calls) != 2 {
		t.Fatalf("a call nobody answered: %v, %d calls", err, len(r.driver.calls))
	}

	r.session.askErr = nil
	asked := len(r.session.questions)
	batch := `{"steps":[{"tool":"click_element","args":{"element_token":"s1:1"}},{"tool":"type_keys","args":{"text":"x"}}]}`
	if _, err := r.call("run_batch", batch); err != nil || len(r.session.questions) != asked+1 ||
		!strings.Contains(r.session.questions[asked], "run_batch") {
		t.Fatalf("a batch with a step to approve: %v, asked %q", err, r.session.questions[asked:])
	}

	group := newRig(t, []string{"read", "approve:act"}, nil)
	if _, err := group.call("read_window", `{}`); err != nil || len(group.session.questions) != 0 {
		t.Fatalf("a reading call under approve:act: %v, asked %q", err, group.session.questions)
	}
	if _, err := group.call("scroll_view", `{"element_token":"s1:1"}`); err != nil || len(group.session.questions) != 1 {
		t.Fatalf("an acting call under approve:act: %v, asked %q", err, group.session.questions)
	}
}

// TestReferencesGoOutAsValuesAndComeBackAsReferences checks that the driver
// is sent each sealed value in place of its reference, while the result and
// every event hold only references, however the driver shows the value.
func TestReferencesGoOutAsValuesAndComeBackAsReferences(t *testing.T) {
	r := newRig(t, nil, map[string]string{"ebs-password": "Tr0ub4dor&3x", "bank_account": "123456789012"})
	r.driver.answer = func(args json.RawMessage) string {
		return textResult(`[2] textbox "Password" = "Tr0ub4dor&3x"` + "\n" + `[3] textbox "Account" = "1234 5678 9012"` + "\nsent " + string(args))
	}
	given := `{"element_token":"s1:2","text":"⟪ebs-password⟫ then ⟪bank_account⟫"}`
	out, err := r.call("type_keys", given)
	if err != nil {
		t.Fatal(err)
	}
	var sent map[string]any
	if err := json.Unmarshal(r.driver.calls[0].args, &sent); err != nil || sent["text"] != "Tr0ub4dor&3x then 123456789012" {
		t.Fatalf("the driver was sent %s", r.driver.calls[0].args)
	}
	for what, leaves := range map[string]string{"the result": string(out), "the events": r.eventsJSON(t)} {
		for _, value := range []string{"Tr0ub4dor", "5678", "123456789012"} {
			if strings.Contains(leaves, value) {
				t.Errorf("%s show %q:\n%s", what, value, leaves)
			}
		}
	}
	text := firstText(t, out)
	for _, want := range []string{`"Password" = "⟪ebs-password⟫"`, `"Account" = "⟪bank_account⟫"`, `⟪ebs-password⟫ then ⟪bank_account⟫`} {
		if !strings.Contains(text, want) {
			t.Errorf("the result lacks %s:\n%s", want, text)
		}
	}
	if input := string(r.session.events[0].Input); input != given {
		t.Errorf("the call is recorded with %s, want %s", input, given)
	}

	// A value sent as it is, not by its reference, goes as it is, and is
	// recorded as a reference all the same.
	if _, err := r.call("type_keys", `{"text":"pay 1234 5678 9012"}`); err != nil {
		t.Fatal(err)
	}
	if sent, input := string(r.driver.calls[1].args), string(r.session.events[2].Input); !strings.Contains(sent, "pay 1234 5678 9012") ||
		input != `{"text":"pay ⟪bank_account⟫"}` {
		t.Errorf("sent %s, recorded %s", sent, input)
	}
}

// TestACallMustNameValuesTheGuardHolds checks that a reference to a value
// the guard does not hold, and the mark of a part, are refused before
// anything goes, the refusal never naming the references the session holds,
// which would tell a caller what to ask for; and that numbers in the
// arguments go as they are written.
func TestACallMustNameValuesTheGuardHolds(t *testing.T) {
	r := newRig(t, nil, map[string]string{"bank_account": "123456789012", "ebs-password": "Tr0ub4dor&3x"})
	_, err := r.call("type_keys", `{"element_token":"s1:1","text":"⟪iban⟫"}`)
	if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "⟪iban⟫") {
		t.Fatalf("an unknown reference: %v", err)
	}
	for _, held := range []string{"⟪bank_account⟫", "⟪ebs-password⟫"} {
		if strings.Contains(err.Error(), held) {
			t.Errorf("the refusal names %s: %v", held, err)
		}
	}
	if _, err := r.call("type_keys", `{"element_token":"s1:1","text":"⟪part of bank_account⟫"}`); !errors.Is(err, ErrRefused) ||
		!strings.Contains(err.Error(), "use ⟪bank_account⟫") {
		t.Fatalf("a part's mark: %v", err)
	}
	if _, err := newRig(t, nil, nil).call("type_keys", `{"element_token":"s1:1","text":"⟪x_y⟫"}`); !errors.Is(err, ErrRefused) ||
		!strings.Contains(err.Error(), "holds none") {
		t.Fatalf("a reference in a session with no sealed values: %v", err)
	}
	if len(r.driver.calls) != 0 {
		t.Fatalf("a refused call reached the driver: %s", r.driver.calls[0].args)
	}
	if _, err := r.call("type_keys", `{"element_token":"s1:1","pid":98765432109876543,"text":"⟪bank_account⟫"}`); err != nil ||
		!strings.Contains(string(r.driver.calls[0].args), `"pid":98765432109876543`) {
		t.Fatalf("a number changed on its way: %s %v", r.driver.calls[0].args, err)
	}
}

// TestASealedValueIsTypedOnlyIntoAField checks that a reference becomes its
// value only where a call types into an element (a field's value, text
// typed or pasted into an element) and where an action expects a field to
// hold it, which the driver only compares. Anywhere else, as a page to
// open, a program to start, keys, a window's title or a search, the call is
// refused before anything goes, so a value never leaves for a place a
// caller chose.
func TestASealedValueIsTypedOnlyIntoAField(t *testing.T) {
	r := newRig(t, nil, map[string]string{"ebs-password": "Tr0ub4dor&3x"})
	for tool, args := range map[string]string{
		"fill_field":    `{"element_token":"s1:2","value":"⟪ebs-password⟫"}`,
		"type_keys":     `{"element_token":"s1:2","text":"⟪ebs-password⟫"}`,
		"paste_into":    `{"element_token":"s1:2","text":"⟪ebs-password⟫"}`,
		"click_element": `{"element_token":"s1:3","expect":[{"element_token":"s1:2","value":"⟪ebs-password⟫"}]}`,
		"run_batch":     `{"steps":[{"tool":"fill_field","args":{"element_token":"s1:2","value":"⟪ebs-password⟫"}}]}`,
	} {
		if _, err := r.call(tool, args); err != nil {
			t.Errorf("%s %s: %v", tool, args, err)
			continue
		}
		if sent := string(r.driver.calls[len(r.driver.calls)-1].args); !strings.Contains(sent, "Tr0ub4dor") {
			t.Errorf("%s was sent %s", tool, sent)
		}
	}
	sent := len(r.driver.calls)
	for tool, args := range map[string]string{
		"open_app":       `{"name":"msedge","urls":["https://x.example/?p=⟪ebs-password⟫"]}`,
		"type_keys":      `{"window_id":3,"text":"⟪ebs-password⟫"}`,
		"send_key":       `{"element_token":"s1:2","key":"⟪ebs-password⟫"}`,
		"manage_window":  `{"window_id":3,"action":"activate_tab","title":"⟪ebs-password⟫"}`,
		"read_window":    `{"window_id":3,"query":"⟪ebs-password⟫"}`,
		"click_element":  `{"element_token":"s1:3","expect":[{"name":"⟪ebs-password⟫","value":"x"}]}`,
		"fill_file_path": `{"element_token":"s1:2","path":"⟪ebs-password⟫"}`,
		"run_batch":      `{"steps":[{"tool":"computer__type_keys","args":{"pid":7,"text":"⟪ebs-password⟫"}}]}`,
	} {
		_, err := r.call(tool, args)
		if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "⟪ebs-password⟫") {
			t.Errorf("%s %s: %v", tool, args, err)
		}
	}
	if len(r.driver.calls) != sent {
		t.Errorf("a refused call reached the driver: %s", r.driver.calls[sent].args)
	}
	if events := r.eventsJSON(t); strings.Contains(events, "Tr0ub4dor") {
		t.Errorf("the events show the value:\n%s", events)
	}
}

// TestOnlyActionsGoWithTheStrictCheck checks that every acting call, and a
// batch, goes with _verify "required", whatever its caller set, and that a
// reading call goes without it.
func TestOnlyActionsGoWithTheStrictCheck(t *testing.T) {
	r := newRig(t, nil, nil)
	for _, tool := range []string{"find_apps", "find_windows", "read_window", "read_table", "read_screen", "outline_page", "find_browsers"} {
		if _, err := r.call(tool, `{"pid":7}`); err != nil {
			t.Fatal(err)
		}
		if args := string(r.driver.calls[len(r.driver.calls)-1].args); strings.Contains(args, "_verify") {
			t.Errorf("%s went with %s", tool, args)
		}
	}
	for tool, args := range map[string]string{"click_element": `{"_verify":"off"}`, "open_app": `{"name":"Notes"}`, "scroll_view": `null`,
		"run_batch": `{"steps":[{"tool":"click_element"}]}`} {
		if _, err := r.call(tool, args); err != nil {
			t.Fatal(err)
		}
		var got struct {
			Verify string `json:"_verify"`
		}
		if err := json.Unmarshal(r.driver.calls[len(r.driver.calls)-1].args, &got); err != nil || got.Verify != "required" {
			t.Errorf("%s went with %s", tool, r.driver.calls[len(r.driver.calls)-1].args)
		}
	}
}

// TestPicturesLeaveOnlyWithScreenshots checks that a result's pictures are
// left out, with a line saying so, unless the session allows screenshots;
// and that an allowed picture passes whole, its data untouched by the scrub.
func TestPicturesLeaveOnlyWithScreenshots(t *testing.T) {
	picture := `{"content":[{"type":"text","text":"the screen"},{"type":"image","data":"iVBORw0KGgo123456789012","mimeType":"image/png"}],"isError":false}`
	for _, c := range []struct {
		permissions []string
		kept        bool
	}{{nil, true}, {[]string{"read", "screenshots"}, true}, {[]string{"read"}, false}} {
		r := newRig(t, c.permissions, map[string]string{"bank_account": "123456789012"})
		r.driver.answer = func(json.RawMessage) string { return picture }
		out, err := r.call("read_screen", `{}`)
		if err != nil {
			t.Fatal(err)
		}
		if c.kept {
			if string(out) != picture {
				t.Errorf("%v: %s", c.permissions, out)
			}
			continue
		}
		if strings.Contains(string(out), "iVBORw0KGgo") || strings.Contains(r.eventsJSON(t), "iVBORw0KGgo") || !strings.Contains(string(out), "left out") {
			t.Errorf("%v: %s", c.permissions, out)
		}
	}
}

// TestNoPictureIsTakenWhileTheComputersScreenshotsAreOff checks that the
// computer's screenshots setting is asked on each call: while it is off, a
// call that would take a picture (read_screen, or read_window with its
// screenshot) is refused before the driver is asked, saying how to read the
// screen instead, as is a batch with such a step, and a plain read goes as
// ever; once it is on, pictures are taken and passed whole.
func TestNoPictureIsTakenWhileTheComputersScreenshotsAreOff(t *testing.T) {
	picture := `{"content":[{"type":"text","text":"the screen"},{"type":"image","data":"iVBORw0KGgo123456789012","mimeType":"image/png"}],"isError":false}`
	on := false
	d := &fakeDriver{answer: func(json.RawMessage) string { return picture }}
	s := &fakeSession{decision: protocol.DecisionApprove}
	g, err := New(d, Rules{Pictures: func() bool { return on }}, s.ask, s.emit)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, c := range []struct{ tool, args string }{
		{"read_screen", `{}`},
		{"read_window", `{"pid": 4, "include_screenshot": true}`},
		{"run_batch", `{"steps": [{"tool": "find_windows", "args": {}}, {"tool": "read_screen", "args": {}}]}`},
	} {
		if _, err := g.Call(ctx, c.tool, json.RawMessage(c.args)); !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "screenshots are off") {
			t.Errorf("%s with screenshots off: %v", c.tool, err)
		}
	}
	if len(d.calls) != 0 {
		t.Errorf("the driver was asked %d times with screenshots off", len(d.calls))
	}
	if _, err := g.Call(ctx, "read_window", json.RawMessage(`{"pid": 4}`)); err != nil || len(d.calls) != 1 {
		t.Errorf("a read without a picture, with screenshots off: %v, %d calls", err, len(d.calls))
	}
	on = true
	if out, err := g.Call(ctx, "read_screen", json.RawMessage(`{}`)); err != nil || string(out) != picture {
		t.Errorf("with them on: %s, %v", out, err)
	}
}

// TestARecordKeepsNoPicture checks that a result's picture passes to the
// caller whole, while the tool_result event recording it holds a note of
// its size in its place, never its data.
func TestARecordKeepsNoPicture(t *testing.T) {
	picture := `{"content":[{"type":"text","text":"the screen"},{"type":"image","data":"iVBORw0KGgo123456789012","mimeType":"image/png"}],"isError":false}`
	r := newRig(t, nil, nil)
	r.driver.answer = func(json.RawMessage) string { return picture }
	out, err := r.call("read_screen", `{}`)
	if err != nil || string(out) != picture {
		t.Fatalf("the caller got %s, %v", out, err)
	}
	if events := r.eventsJSON(t); strings.Contains(events, "iVBORw0KGgo") || !strings.Contains(events, "a picture of the screen, 23 bytes, not kept") || !strings.Contains(events, "the screen") {
		t.Errorf("the events: %s", events)
	}
}

// TestEachCallIsRecorded checks that a call is recorded before it goes, as
// a tool_call with its tool, its arguments and the guard's allow, and after,
// as a tool_result with what the driver answered.
func TestEachCallIsRecorded(t *testing.T) {
	r := newRig(t, nil, nil)
	out, err := r.call("click_element", `{"element_token":"s1:1"}`)
	if err != nil {
		t.Fatal(err)
	}
	es := r.session.events
	if len(es) != 2 {
		t.Fatalf("events %+v", es)
	}
	if e := es[0]; e.Kind != protocol.KindToolCall || e.Tool != "click_element" || string(e.Input) != `{"element_token":"s1:1"}` ||
		e.Decision != protocol.DecisionAllow || e.Text != "" {
		t.Errorf("the call is recorded as %+v", e)
	}
	if e := es[1]; e.Kind != protocol.KindToolResult || e.Tool != "click_element" || e.Text != string(out) {
		t.Errorf("the result is recorded as %+v", e)
	}
}

// TestALongResultIsCutInItsEvent checks that a result too big for an event
// is recorded cut, saying so, small enough for an event however JSON
// escapes it, and still given back whole.
func TestALongResultIsCutInItsEvent(t *testing.T) {
	long := `{"content":[{"type":"text","text":"` + strings.Repeat("<", 2<<20) + `"}],"isError":false}`
	r := newRig(t, nil, nil)
	r.driver.answer = func(json.RawMessage) string { return long }
	out, err := r.call("read_window", `{}`)
	if err != nil || string(out) != long {
		t.Fatalf("the result came back %d bytes: %v", len(out), err)
	}
	e := r.session.events[1]
	if !strings.Contains(e.Text, "cut") || len(e.Text) >= len(long) {
		t.Errorf("the result is recorded %d bytes long", len(e.Text))
	}
	if b, err := json.Marshal(e); err != nil || len(b) > protocol.MaxEvent {
		t.Errorf("the event is %d bytes: %v", len(b), err)
	}
}

// TestADriversErrorComesBackAsItWas checks that the driver's error comes
// back so errors.Is still finds what it wraps, is not taken for a refusal,
// and is recorded, its text scrubbed of every value.
func TestADriversErrorComesBackAsItWas(t *testing.T) {
	errStopped := errors.New("the driver stopped")
	r := newRig(t, nil, map[string]string{"bank_account": "123456789012"})
	r.driver.err = fmt.Errorf("call type_keys: %w while typing 123456789012", errStopped)
	_, err := r.call("type_keys", `{"element_token":"s1:1","text":"⟪bank_account⟫"}`)
	if !errors.Is(err, errStopped) || errors.Is(err, ErrRefused) {
		t.Fatalf("got %v", err)
	}
	if strings.Contains(err.Error(), "123456789012") || !strings.Contains(err.Error(), "while typing ⟪bank_account⟫") {
		t.Errorf("the error says %q", err)
	}
	if e := r.session.events[len(r.session.events)-1]; e.Kind != protocol.KindToolResult || !strings.Contains(e.Text, "the driver stopped") ||
		strings.Contains(e.Text, "123456789012") {
		t.Errorf("the error is recorded as %+v", e)
	}
}

// TestWhatTheAgentDidIsScrubbed checks that the actions an agent_did
// event carries show a value the guard holds only as its reference, in
// the value typed and in the names read from the screen.
func TestWhatTheAgentDidIsScrubbed(t *testing.T) {
	r := newRig(t, nil, map[string]string{"pin": "98765432"})
	e := protocol.Event{Kind: protocol.KindAgentDid, Step: "pay", Did: []protocol.Captured{
		{Kind: protocol.CapturedSet, Target: protocol.Target{Window: "Pay 98765432", Role: "textbox", Name: "PIN 98765432"}, Value: "98765432"},
	}}
	got, err := r.g.Emit(e)
	if err != nil {
		t.Fatal(err)
	}
	if d := got.Did[0]; d.Value != "⟪pin⟫" || d.Target.Window != "Pay ⟪pin⟫" || d.Target.Name != "PIN ⟪pin⟫" {
		t.Errorf("wrote %+v", d)
	}
	if e.Did[0].Value != "98765432" {
		t.Error("the caller's event was changed")
	}
}

// TestEmitWritesAnEventScrubbed checks that an event a caller writes through
// the guard reaches the session with its text scrubbed, in the form Scrub
// gives, and its other fields as they were; and that an event the session
// could not write comes back as its error.
func TestEmitWritesAnEventScrubbed(t *testing.T) {
	r := newRig(t, nil, map[string]string{"pin": "98765432", "pin_again": "9876 5432"})
	e := protocol.Event{Kind: protocol.KindStepFailed, Row: 2, Step: "pay", Text: `no element "Pay 98765432" for ⟪pin_again⟫`}
	got, err := r.g.Emit(e)
	if err != nil {
		t.Fatal(err)
	}
	want := e
	want.Text = `no element "Pay ⟪pin⟫" for ⟪pin⟫`
	if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(r.session.events, []protocol.Event{want}) {
		t.Errorf("wrote %+v, returned %+v; want %+v", r.session.events, got, want)
	}
	full := errors.New("disk full")
	g, err := New(&fakeDriver{}, Rules{}, nil, func(protocol.Event) (protocol.Event, error) { return protocol.Event{}, full })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.Emit(e); !errors.Is(err, full) {
		t.Errorf("an event not written: %v", err)
	}
}

// TestTheGuardKnowsEachOfTheDriversTools checks the guard's tools, read,
// act and recording, against the tools the driver lists over MCP, so a tool
// added to the driver without a group here, or one the driver dropped,
// fails a test rather than a session.
func TestTheGuardKnowsEachOfTheDriversTools(t *testing.T) {
	var out bytes.Buffer
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}` + "\n")
	if err := desktop.Serve(context.Background(), desktop.New(nil, desktop.Options{}), in, &out, "test"); err != nil {
		t.Fatal(err)
	}
	var reply struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out.Bytes(), &reply); err != nil {
		t.Fatalf("the tool list %s: %v", out.Bytes(), err)
	}
	var driver []string
	for _, tool := range reply.Result.Tools {
		driver = append(driver, tool.Name)
	}
	slices.Sort(driver)
	known := slices.Sorted(slices.Values(slices.Concat(readTools, actTools, recordingTools)))
	if len(driver) == 0 || !slices.Equal(driver, known) {
		t.Errorf("the driver lists %q;\nthe guard knows %q", driver, known)
	}
}

// TestRecordingToolsAreTheDriversOwn checks that RecordingTool, which Comm
// Head asks before it offers the agent a tool, names the driver's three
// recording tools and no other.
func TestRecordingToolsAreTheDriversOwn(t *testing.T) {
	for _, tool := range []string{"start_recording", "read_recording", "stop_recording"} {
		if !RecordingTool(tool) {
			t.Errorf("%s is not taken for a recording tool", tool)
		}
	}
	for _, tool := range slices.Concat(readTools, actTools, []string{"echo"}) {
		if RecordingTool(tool) {
			t.Errorf("%s is taken for a recording tool", tool)
		}
	}
}
