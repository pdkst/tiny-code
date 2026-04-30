package session

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type Message struct {
	Role      string    `json:"role"`
	Content   string    `json:"content"`
	CreatedAt time.Time `json:"created_at"`
}

type State struct {
	Messages   []Message  `json:"messages"`
	Mode       string     `json:"mode"`
	Model      string     `json:"model"`
	Workspace  string     `json:"workspace"`
	UpdatedAt  time.Time  `json:"updated_at"`
	Interrupted bool      `json:"interrupted"`
}

type Store struct {
	root string
	mu   sync.Mutex
}

func NewStore(root string) *Store {
	return &Store{root: root}
}

func NewState(mode, model, workspace string) *State {
	return &State{Mode: mode, Model: model, Workspace: workspace, Messages: make([]Message, 0, 16), UpdatedAt: time.Now()}
}

func (s *State) Append(role, content string) {
	s.Messages = append(s.Messages, Message{Role: role, Content: content, CreatedAt: time.Now()})
	s.UpdatedAt = time.Now()
}

func (s *State) Clear() {
	s.Messages = nil
	s.Interrupted = false
	s.UpdatedAt = time.Now()
}

func (s *State) Last(n int) []Message {
	if n <= 0 || len(s.Messages) <= n {
		return append([]Message(nil), s.Messages...)
	}
	return append([]Message(nil), s.Messages[len(s.Messages)-n:]...)
}

func (st *Store) Save(state *State) error {
	st.mu.Lock()
	defer st.mu.Unlock()

	if err := os.MkdirAll(filepath.Join(st.root, ".tinycode", "sessions"), 0o755); err != nil {
		return fmt.Errorf("create sessions dir: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(st.root, ".tinycode", "state"), 0o755); err != nil {
		return fmt.Errorf("create state dir: %w", err)
	}

	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal session: %w", err)
	}

	timestamp := time.Now().Format("20060102-150405")
	snapshotPath := filepath.Join(st.root, ".tinycode", "sessions", timestamp+".json")
	latestPath := filepath.Join(st.root, ".tinycode", "state", "latest.json")
	if err := os.WriteFile(snapshotPath, append(data, '\n'), 0o644); err != nil {
		return fmt.Errorf("write snapshot: %w", err)
	}
	if err := os.WriteFile(latestPath, append(data, '\n'), 0o644); err != nil {
		return fmt.Errorf("write latest snapshot: %w", err)
	}
	return nil
}
