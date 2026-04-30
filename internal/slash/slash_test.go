package slash

import (
	"testing"

	"tiny-code/internal/session"
)

func TestHandleModeSwitch(t *testing.T) {
	state := session.NewState("plan", "model", "/tmp/workspace")
	result := Handle("/mode write", state)
	if !result.Handled {
		t.Fatal("expected slash command to be handled")
	}
	if state.Mode != "write" {
		t.Fatalf("expected mode to switch to write, got %q", state.Mode)
	}
}

func TestHandleHistory(t *testing.T) {
	state := session.NewState("plan", "model", "/tmp/workspace")
	state.Append("user", "hello")
	result := Handle("/history", state)
	if !result.Handled {
		t.Fatal("expected /history to be handled")
	}
	if result.Output == "" {
		t.Fatal("expected history output")
	}
}
