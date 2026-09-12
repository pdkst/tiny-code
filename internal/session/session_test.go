package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLinesToMessagesCompactResetsContext(t *testing.T) {
	lines := []Line{
		{Type: "user", Content: "first request"},
		{Type: "assistant", Content: "first answer"},
		{Type: "compact", Content: "summary of the earlier talk"},
		{Type: "user", Content: "follow-up"},
	}
	msgs := LinesToMessages(lines)
	if len(msgs) != 2 {
		t.Fatalf("messages = %d, want 2 (summary + follow-up), got %+v", len(msgs), msgs)
	}
	if msgs[0].Role != "user" || !strings.Contains(msgs[0].Content, "summary of the earlier talk") {
		t.Fatalf("first message should be the compaction summary, got %+v", msgs[0])
	}
	if msgs[1].Content != "follow-up" {
		t.Fatalf("second message = %+v", msgs[1])
	}
}

func TestManagerNewSessionNotPersistedUntilContent(t *testing.T) {
	root := t.TempDir()
	manager := NewManager(root)

	sess, err := manager.NewSession("read", "test-model", root)
	if err != nil {
		t.Fatalf("NewSession failed: %v", err)
	}
	if sess.ID == "" {
		t.Fatal("expected session ID")
	}

	// Not persisted yet - should not appear in list
	sessions, err := manager.ListSessions()
	if err != nil {
		t.Fatalf("ListSessions failed: %v", err)
	}
	if len(sessions) != 0 {
		t.Fatalf("expected no sessions before persist, got %d", len(sessions))
	}

	// Append a line (still not persisted)
	_ = manager.AppendLine(Line{Type: "user", Content: "hello"})
	sessions, _ = manager.ListSessions()
	if len(sessions) != 0 {
		t.Fatalf("expected no sessions after append before persist, got %d", len(sessions))
	}

	// Persist - now should appear
	if err := manager.PersistCurrent(); err != nil {
		t.Fatalf("PersistCurrent failed: %v", err)
	}
	sessions, _ = manager.ListSessions()
	if len(sessions) == 0 {
		t.Fatal("expected at least one session after persist")
	}
}

func TestManagerAppendAndLoad(t *testing.T) {
	root := t.TempDir()
	manager := NewManager(root)

	_, _ = manager.LoadOrCreate("read", "test-model", root)
	_ = manager.AppendLine(Line{Type: "user", Content: "hello"})
	_ = manager.AppendLine(Line{Type: "assistant", Content: "response"})
	_ = manager.PersistCurrent()

	lines := manager.CurrentLines()
	if len(lines) < 2 {
		t.Fatalf("expected at least 2 lines, got %d", len(lines))
	}

	sessions, err := manager.ListSessions()
	if err != nil {
		t.Fatalf("ListSessions failed: %v", err)
	}
	if len(sessions) == 0 {
		t.Fatal("expected at least one session")
	}
}

func TestManagerClear(t *testing.T) {
	root := t.TempDir()
	manager := NewManager(root)

	_, _ = manager.LoadOrCreate("read", "test-model", root)
	_ = manager.AppendLine(Line{Type: "user", Content: "hello"})
	_ = manager.AppendLine(Line{Type: "assistant", Content: "response"})
	_ = manager.PersistCurrent()

	err := manager.ClearCurrent()
	if err != nil {
		t.Fatalf("ClearCurrent failed: %v", err)
	}

	lines := manager.CurrentLines()
	if len(lines) != 1 {
		t.Fatalf("expected 1 line (clear record), got %d", len(lines))
	}
	if lines[0].Type != "clear" {
		t.Fatalf("expected clear type, got %s", lines[0].Type)
	}
}

func TestManagerSwitchSession(t *testing.T) {
	root := t.TempDir()
	manager := NewManager(root)

	sess1, _ := manager.LoadOrCreate("read", "test-model", root)
	_ = manager.AppendLine(Line{Type: "user", Content: "session 1"})
	_ = manager.PersistCurrent()

	sess2, err := manager.NewSession("write", "test-model", root)
	if err != nil {
		t.Fatalf("NewSession failed: %v", err)
	}
	_ = manager.AppendLine(Line{Type: "user", Content: "session 2"})
	_ = manager.PersistCurrent()

	// Switch back to session 1
	_, err = manager.SwitchSession(sess1.ID)
	if err != nil {
		t.Fatalf("SwitchSession failed: %v", err)
	}
	lines := manager.CurrentLines()
	if len(lines) < 1 {
		t.Fatal("expected lines in session 1")
	}

	// Switch to session 2
	_, err = manager.SwitchSession(sess2.ID)
	if err != nil {
		t.Fatalf("SwitchSession to session 2 failed: %v", err)
	}
	lines = manager.CurrentLines()
	if len(lines) < 1 {
		t.Fatal("expected lines in session 2")
	}
}

func TestManagerListSessions(t *testing.T) {
	root := t.TempDir()
	manager := NewManager(root)

	_, _ = manager.LoadOrCreate("read", "model", root)
	_ = manager.AppendLine(Line{Type: "user", Content: "test"})
	_ = manager.PersistCurrent()

	sessions, err := manager.ListSessions()
	if err != nil {
		t.Fatalf("ListSessions failed: %v", err)
	}
	if len(sessions) < 1 {
		t.Fatal("expected at least one session")
	}
	if sessions[0].ID == "" {
		t.Fatal("expected session to have ID")
	}
}

func TestStoreSaveWritesLatestAndSnapshot(t *testing.T) {
	root := t.TempDir()
	store := NewStore(root)
	state := NewState("read", "test-model", root)
	state.Append("user", "hello")

	if err := store.Save(state); err != nil {
		t.Fatalf("Save returned error: %v", err)
	}

	latestPath := filepath.Join(root, ".tinycode", "state", "latest.json")
	if _, err := os.Stat(latestPath); err != nil {
		t.Fatalf("expected latest snapshot: %v", err)
	}
	snapshotDir := filepath.Join(root, ".tinycode", "state")
	entries, err := os.ReadDir(snapshotDir)
	if err != nil {
		t.Fatalf("expected state snapshot dir: %v", err)
	}
	if len(entries) < 2 {
		t.Fatal("expected at least one session snapshot")
	}
}