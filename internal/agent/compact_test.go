package agent

import (
	"context"
	"strings"
	"testing"

	"tiny-code/internal/llm"
)

func TestCompactReplacesMessagesWithSummary(t *testing.T) {
	ag, client, state := newTestAgent(t, []*llm.StreamResponse{
		{TextContent: "the user asked to add /compact; it is done"},
	}, nil)
	state.Append("user", "add /compact")
	state.Append("assistant", "done")

	summary, err := ag.Compact(context.Background(), state)
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	if summary != "the user asked to add /compact; it is done" {
		t.Fatalf("summary = %q", summary)
	}
	if len(state.Messages) != 1 {
		t.Fatalf("messages after compact = %d, want 1", len(state.Messages))
	}
	if !strings.Contains(state.Messages[0].Content, summary) {
		t.Fatalf("state message %q should embed the summary", state.Messages[0].Content)
	}

	// The compaction request replays the conversation plus the instruction,
	// with no tools and the dedicated compaction system prompt.
	if len(client.calls) != 1 {
		t.Fatalf("client calls = %d, want 1", len(client.calls))
	}
	req := client.calls[0]
	if req.SystemPrompt != compactSystemPrompt {
		t.Fatalf("system prompt = %q", req.SystemPrompt)
	}
	if len(req.Tools) != 0 {
		t.Fatalf("compaction must not advertise tools, got %d", len(req.Tools))
	}
	if len(req.Messages) != 3 { // user + assistant + instruction
		t.Fatalf("request messages = %d, want 3", len(req.Messages))
	}
}

func TestCompactEmptyConversation(t *testing.T) {
	ag, _, state := newTestAgent(t, nil, nil)
	if _, err := ag.Compact(context.Background(), state); err == nil {
		t.Fatal("expected error for empty conversation")
	}
}

func TestCompactEmptySummaryFails(t *testing.T) {
	ag, _, state := newTestAgent(t, []*llm.StreamResponse{
		{TextContent: "   "},
	}, nil)
	state.Append("user", "hi")
	if _, err := ag.Compact(context.Background(), state); err == nil {
		t.Fatal("expected error for empty summary")
	}
}

func TestCompactKeepsModelFromState(t *testing.T) {
	ag, client, state := newTestAgent(t, []*llm.StreamResponse{
		{TextContent: "s"},
	}, nil)
	state.Model = "custom-model"
	state.Append("user", "hi")
	if _, err := ag.Compact(context.Background(), state); err != nil {
		t.Fatalf("Compact: %v", err)
	}
	if client.calls[0].Model != "custom-model" {
		t.Fatalf("request model = %q, want custom-model", client.calls[0].Model)
	}
}
