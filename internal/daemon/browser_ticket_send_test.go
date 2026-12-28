package daemon

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/lukastk/sesh/internal/api"
)

// A browser-UI ticket send carries the user's own message, so an unset typing policy
// becomes the browser quiet window (0s in the shared config) and refuses at once
// (on_typing=skip) instead of holding. Values the browser sets are kept.
func TestBrowserTicketSendDefaultsFillUnsetTypingPolicy(t *testing.T) {
	rewrite := browserTicketSendDefaults(0)
	out, err := rewrite(json.RawMessage(`{"id":"t1"}`))
	if err != nil {
		t.Fatal(err)
	}
	var got api.SendPromptRequest
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if got.ID != "t1" {
		t.Fatalf("id not preserved: %+v", got)
	}
	if got.RespectTypingMs == nil || *got.RespectTypingMs != 0 {
		t.Fatalf("respect_typing_ms = %v, want 0 (the browser window)", got.RespectTypingMs)
	}
	if got.OnTyping != api.OnTypingSkip {
		t.Fatalf("on_typing = %q, want %q", got.OnTyping, api.OnTypingSkip)
	}
}

func TestBrowserTicketSendDefaultsUseTheConfiguredWindow(t *testing.T) {
	out, err := browserTicketSendDefaults(45 * time.Second)(json.RawMessage(`{"id":"t1"}`))
	if err != nil {
		t.Fatal(err)
	}
	var got api.SendPromptRequest
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if got.RespectTypingMs == nil || *got.RespectTypingMs != 45000 {
		t.Fatalf("respect_typing_ms = %v, want 45000", got.RespectTypingMs)
	}
}

func TestBrowserTicketSendDefaultsKeepExplicitValues(t *testing.T) {
	ms := 60000
	raw, _ := json.Marshal(api.SendPromptRequest{ID: "t1", RespectTypingMs: &ms, OnTyping: api.OnTypingDefer})
	out, err := browserTicketSendDefaults(0)(raw)
	if err != nil {
		t.Fatal(err)
	}
	var got api.SendPromptRequest
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if got.RespectTypingMs == nil || *got.RespectTypingMs != 60000 || got.OnTyping != api.OnTypingDefer {
		t.Fatalf("explicit values changed: %+v", got)
	}
}

// An unknown field is refused here, as the canonical route would refuse it, so a
// typo in the browser never silently drops a typing policy.
func TestBrowserTicketSendDefaultsRefusesUnknownFields(t *testing.T) {
	if _, err := browserTicketSendDefaults(0)(json.RawMessage(`{"id":"t1","respect_typing":0}`)); err == nil {
		t.Fatal("unknown field accepted; want a loud error")
	}
}
