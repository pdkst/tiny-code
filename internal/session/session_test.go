package session

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStoreSaveWritesLatestAndSnapshot(t *testing.T) {
	root := t.TempDir()
	store := NewStore(root)
	state := NewState("plan", "test-model", root)
	state.Append("user", "hello")

	if err := store.Save(state); err != nil {
		t.Fatalf("Save returned error: %v", err)
	}

	latestPath := filepath.Join(root, ".tinycode", "state", "latest.json")
	if _, err := os.Stat(latestPath); err != nil {
		t.Fatalf("expected latest snapshot: %v", err)
	}
	snapshotDir := filepath.Join(root, ".tinycode", "sessions")
	entries, err := os.ReadDir(snapshotDir)
	if err != nil {
		t.Fatalf("expected session snapshot dir: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("expected at least one session snapshot")
	}
}
