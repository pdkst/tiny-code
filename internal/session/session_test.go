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

	latestPath := filepath.Join(root, ".litecode", "state", "latest.json")
	if _, err := os.Stat(latestPath); err != nil {
		t.Fatalf("expected latest snapshot: %v", err)
	}
	snapshotDir := filepath.Join(root, ".litecode", "state")
	entries, err := os.ReadDir(snapshotDir)
	if err != nil {
		t.Fatalf("expected state snapshot dir: %v", err)
	}
	if len(entries) < 2 {
		t.Fatal("expected at least one session snapshot")
	}
}
func TestSetSubTracePersistsRoundTrip(t *testing.T) {
	root := t.TempDir()
	manager := NewManager(root)
	if _, err := manager.LoadOrCreate("read", "test-model", root); err != nil {
		t.Fatalf("LoadOrCreate failed: %v", err)
	}
	if err := manager.AppendLine(Line{Type: "tool", ToolName: "sub_agent", SubAgentID: "sub-1"}); err != nil {
		t.Fatalf("AppendLine failed: %v", err)
	}
	if err := manager.PersistCurrent(); err != nil {
		t.Fatalf("PersistCurrent failed: %v", err)
	}

	// 后台任务在回合结束后才完成：轨迹要能增量落盘到已持久化的会话。
	trace := []Line{
		{Type: "user", Content: "子任务"},
		{Type: "tool", ToolName: "grep", ToolOutput: "match"},
		{Type: "assistant", Content: "最终报告"},
	}
	if err := manager.SetSubTrace(0, trace); err != nil {
		t.Fatalf("SetSubTrace failed: %v", err)
	}

	_, lines, err := manager.loadSession(manager.Current().ID)
	if err != nil {
		t.Fatalf("loadSession failed: %v", err)
	}
	if len(lines) != 1 || len(lines[0].SubTrace) != 3 {
		t.Fatalf("sub trace not persisted: %+v", lines)
	}
	if lines[0].SubTrace[1].ToolName != "grep" || lines[0].SubTrace[2].Content != "最终报告" {
		t.Fatalf("trace content mismatch: %+v", lines[0].SubTrace)
	}

	// 越界索引报错而不是 panic。
	if err := manager.SetSubTrace(9, trace); err == nil {
		t.Fatal("out-of-range SetSubTrace should fail")
	}
}

func TestLinesToMessagesSkipSubTrace(t *testing.T) {
	lines := []Line{
		{Type: "user", Content: "派发子任务"},
		{Type: "tool", ToolName: "sub_agent", ToolOutput: "最终报告",
			SubAgentID: "sub-1",
			SubTrace: []Line{
				{Type: "user", Content: "内部任务"},
				{Type: "tool", ToolName: "grep", ToolOutput: "内部过程输出"},
				{Type: "assistant", Content: "内部结论"},
			}},
	}
	msgs := LinesToMessages(lines)
	for _, msg := range msgs {
		for _, part := range []string{msg.Content, msg.Thinking} {
			if strings.Contains(part, "内部过程输出") || strings.Contains(part, "内部结论") {
				t.Fatalf("sub trace leaked into LLM context: %+v", msg)
			}
		}
		if msg.ToolResult != nil && strings.Contains(msg.ToolResult.Content, "内部过程输出") {
			t.Fatalf("sub trace leaked into tool result: %+v", msg.ToolResult)
		}
	}
}
