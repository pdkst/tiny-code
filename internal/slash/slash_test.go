package slash

import (
	"testing"
)

func TestHandleModeSwitch(t *testing.T) {
	result := Handle("/mode write", "read")
	if !result.Handled {
		t.Fatal("expected slash command to be handled")
	}
	if result.Output != "mode: write" {
		t.Fatalf("expected 'mode: write', got %q", result.Output)
	}
	if result.Data != "write" {
		t.Fatalf("expected Data='write', got %q", result.Data)
	}
}

func TestHandleModeShow(t *testing.T) {
	result := Handle("/mode", "read")
	if !result.Handled {
		t.Fatal("expected /mode to be handled")
	}
	if result.Action != ActionShowModes {
		t.Fatalf("expected ActionShowModes, got %v", result.Action)
	}
}

func TestHandleSessionCommands(t *testing.T) {
	for _, cmd := range []string{"/session", "/history", "/resume"} {
		result := Handle(cmd, "read")
		if !result.Handled {
			t.Fatalf("expected %s to be handled", cmd)
		}
		if result.Action != ActionShowSessions {
			t.Fatalf("expected ActionShowSessions for %s, got %v", cmd, result.Action)
		}
	}
}

func TestHandleClear(t *testing.T) {
	result := Handle("/clear", "read")
	if !result.Handled {
		t.Fatal("expected /clear to be handled")
	}
	if result.Output != "session cleared" {
		t.Fatalf("expected 'session cleared', got %q", result.Output)
	}
}

func TestHandleNew(t *testing.T) {
	result := Handle("/new", "read")
	if !result.Handled {
		t.Fatal("expected /new to be handled")
	}
	if result.Output != "new session created" {
		t.Fatalf("expected 'new session created', got %q", result.Output)
	}
}

func TestHandleModel(t *testing.T) {
	result := Handle("/model", "read")
	if !result.Handled {
		t.Fatal("expected /model to be handled")
	}
	if result.Action != ActionShowModelList {
		t.Fatalf("expected ActionShowModelList, got %v", result.Action)
	}
}

func TestHandleProvider(t *testing.T) {
	result := Handle("/provider", "read")
	if !result.Handled {
		t.Fatal("expected /provider to be handled")
	}
	if result.Action != ActionShowProviders {
		t.Fatalf("expected ActionShowProviders, got %v", result.Action)
	}
}

func TestHandleExit(t *testing.T) {
	result := Handle("/exit", "read")
	if !result.Handled {
		t.Fatal("expected /exit to be handled")
	}
	if !result.Exit {
		t.Fatal("expected Exit=true")
	}
}

func TestHandleRename(t *testing.T) {
	result := Handle("/rename my-session", "read")
	if !result.Handled {
		t.Fatal("expected /rename to be handled")
	}
	if result.Data != "my-session" {
		t.Fatalf("expected Data='my-session', got %q", result.Data)
	}
}

func TestHandleUnknownCommand(t *testing.T) {
	result := Handle("/unknown", "read")
	if !result.Handled {
		t.Fatal("expected unknown command to be handled")
	}
	if result.Output != "unknown command: /unknown" {
		t.Fatalf("expected 'unknown command: /unknown', got %q", result.Output)
	}
}

func TestCompleteCommands(t *testing.T) {
	suggestions := Complete("/h")
	if len(suggestions) < 2 {
		t.Fatalf("expected at least 2 suggestions, got %d", len(suggestions))
	}
}

func TestCompleteSortedAlphabetically(t *testing.T) {
	suggestions := Complete("/")
	for i := 1; i < len(suggestions); i++ {
		if suggestions[i-1].Value > suggestions[i].Value {
			t.Fatalf("suggestions not sorted: %s > %s at index %d", suggestions[i-1].Value, suggestions[i].Value, i)
		}
	}
}

func TestCompleteCommandsPrefix(t *testing.T) {
	suggestions := Complete("/he")
	if len(suggestions) != 1 {
		t.Fatalf("expected 1 suggestion for /he, got %d", len(suggestions))
	}
	if suggestions[0].Value != "/help" {
		t.Fatalf("expected /help suggestion, got %q", suggestions[0].Value)
	}
}

func TestCompleteModeValues(t *testing.T) {
	suggestions := Complete("/mode w")
	if len(suggestions) != 1 {
		t.Fatalf("expected 1 suggestion, got %d", len(suggestions))
	}
	if suggestions[0].Value != "write" {
		t.Fatalf("expected write suggestion, got %q", suggestions[0].Value)
	}
}

func TestApplySuggestion(t *testing.T) {
	if got := ApplySuggestion("/mo", Suggestion{Value: "/mode"}); got != "/mode " {
		t.Fatalf("expected /mode with trailing space, got %q", got)
	}
	if got := ApplySuggestion("/mode w", Suggestion{Value: "write"}); got != "/mode write" {
		t.Fatalf("expected /mode write, got %q", got)
	}
}

func TestCommandsList(t *testing.T) {
	defs := Commands()
	if len(defs) < 8 {
		t.Fatalf("expected at least 8 command definitions, got %d", len(defs))
	}
}