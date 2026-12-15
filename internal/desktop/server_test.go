// Tests for the MCP conversation itself: the handshake, the tool list, and
// what happens to a call the driver cannot run.

package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestInitializeSaysWhoTheDriverIs checks the MCP handshake. The driver
// answers with its name and version, and with the client's protocol version
// when it speaks it, so Comm Head and the driver agree before any tool runs.
func TestInitializeSaysWhoTheDriverIs(t *testing.T) {
	c := serveFake(t, newFake())
	r := c.request("initialize", map[string]any{"protocolVersion": "2025-06-18"})
	var got struct {
		ProtocolVersion string `json:"protocolVersion"`
		ServerInfo      struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
	}
	if err := json.Unmarshal(r.Result, &got); err != nil {
		t.Fatal(err)
	}
	if got.ProtocolVersion != "2025-06-18" || got.ServerInfo.Name != "desktop-driver" || got.ServerInfo.Version != "test" {
		t.Errorf("initialize answered %+v", got)
	}
}

// TestToolListNamesEveryTool checks that tools/list names the driver's
// tools, each with a description and an input schema an agent can follow.
func TestToolListNamesEveryTool(t *testing.T) {
	c := serveFake(t, newFake())
	var got struct {
		Tools []struct {
			Name        string         `json:"name"`
			Description string         `json:"description"`
			InputSchema map[string]any `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(c.request("tools/list", nil).Result, &got); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range got.Tools {
		names = append(names, tool.Name)
		if tool.Description == "" || tool.InputSchema["type"] != "object" {
			t.Errorf("tool %s has no description or no object schema", tool.Name)
		}
	}
	want := []string{"find_apps", "open_app", "find_windows", "manage_window", "show_tab", "read_window", "outline_page", "find_browsers", "read_table", "read_screen",
		"click_element", "double_click_element", "hover_element", "scroll_view", "drag_element",
		"type_keys", "send_key", "send_shortcut", "fill_field", "paste_into", "fill_file_path", "highlight_text",
		"read_workbook", "wait_workbook", "insert_sheet_row", "set_sheet_cells", "save_workbook",
		"start_recording", "read_recording", "stop_recording", "run_batch"}
	if !slices.Equal(names, want) {
		t.Errorf("tools %v, want %v", names, want)
	}
}

// TestAnUnknownToolOrMethodIsRefused checks that a tool or a method the
// driver does not have is refused as a protocol error, never run.
func TestAnUnknownToolOrMethodIsRefused(t *testing.T) {
	c := serveFake(t, newFake())
	if r := c.request("tools/call", map[string]any{"name": "format_disk"}); r.Error == nil {
		t.Error("an unknown tool was not refused")
	}
	if r := c.request("resources/list", nil); r.Error == nil || r.Error.Code != -32601 {
		t.Errorf("an unknown method answered %+v, want error -32601", r.Error)
	}
}

// TestServeStopsWhenItsContextEnds checks that the driver stops when it is
// told to (Ctrl+C, or Comm Head stopping it), even while its input stays
// open, rather than waiting for the input to close.
func TestServeStopsWhenItsContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	in, _ := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, New(newFake(), Options{}), in, io.Discard, "test") }()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Serve returned %v after its context ended, want nil", err)
		}
	case <-time.After(2 * time.Second):
		t.Error("Serve was still running 2 s after its context ended")
	}
}

// TestAMalformedNotificationGetsNoReply checks that a notification, which
// has no id, is never answered, even when it is malformed: JSON-RPC answers
// requests only.
func TestAMalformedNotificationGetsNoReply(t *testing.T) {
	c := serveFake(t, newFake())
	c.notify("tools/call", map[string]any{})
	id := c.send("ping", nil)
	if r := c.reply(); string(r.ID) != fmt.Sprint(id) {
		t.Errorf("the first reply was to %s, want the ping's %d", r.ID, id)
	}
}

// TestAPanicInACallFailsThatCallAlone checks that a call that panics, as
// on an odd tree a backend gives, is answered as that call's failure and
// the driver serves the next call, rather than end with every call queued.
func TestAPanicInACallFailsThatCallAlone(t *testing.T) {
	f := newFake()
	f.at = func(x, y int) (Window, []*Element) { panic("an odd tree") }
	c := serveFake(t, f)
	c.read()
	r := c.tool("send_key", map[string]any{"element_token": "s1:2", "key": "enter"})
	if !r.IsError || !strings.Contains(r.text(), "an odd tree") {
		t.Errorf("a call that panicked answered %q", r.text())
	}
	if r := c.tool("find_windows", map[string]any{}); r.IsError {
		t.Errorf("the call after a panic answered %q", r.text())
	}
}

// TestAMessageTooLongIsRefusedAlone checks that a message longer than the
// driver reads is refused on its own, and the message after it is read
// and answered, rather than the driver stopping.
func TestAMessageTooLongIsRefusedAlone(t *testing.T) {
	c := serveFake(t, newFake())
	long := `{"jsonrpc":"2.0","id":99,"method":"ping","params":{"pad":"` + strings.Repeat("x", maxMessage) + `"}}` + "\n"
	go io.WriteString(c.in, long) // a driver that stops reading must not hold the test
	if r := c.reply(); r.Error == nil || !strings.Contains(r.Error.Message, "longer than") {
		t.Errorf("a message too long was answered %+v", r)
	}
	id := c.send("ping", nil)
	if r := c.reply(); string(r.ID) != fmt.Sprint(id) || r.Error != nil {
		t.Errorf("the ping after a message too long was answered %+v", r)
	}
}
