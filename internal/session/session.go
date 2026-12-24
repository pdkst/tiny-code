package session

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Line represents a single line in session history.
type Line struct {
	Type       string `json:"type"`        // "user", "assistant", "tool", "slash", "system", "clear", "compact", "changes"
	Content    string `json:"content"`     // main content
	Thinking   string `json:"thinking"`    // thinking content (hidden by default)
	ToolName   string `json:"tool_name"`   // only for tool type
	ToolInput  string `json:"tool_input"`  // tool call input parameters (JSON or text)
	ToolOutput string `json:"tool_output"` // tool execution output
	Duration   string `json:"duration"`    // tool execution duration
	Failed     bool   `json:"failed"`      // tool execution failed
	// SubAgentID links a sub_agent dispatch (and the task_output call that
	// collects its report) to the replay pane, so history reloads can reopen
	// the same agent's modal.
	SubAgentID string `json:"sub_agent_id,omitempty"`
	// SubTrace snapshots the sub-agent run's full node trail (task, thinking,
	// tool calls, report) onto the dispatch line, so a reloaded session can
	// replay every step instead of only the final report. Never fed to the LLM.
	SubTrace []Line `json:"sub_trace,omitempty"`
	// Images are attachments (clipboard-pasted images) carried by a user line.
	Images    []ImageAttachment `json:"images,omitempty"`
	Timestamp time.Time         `json:"timestamp"`
}

// ImageAttachment describes an image attached to a user message. Path points
// to the saved file; Data holds base64 bytes when the message is sent to the
// model (hydrated on demand from Path after a session reload).
type ImageAttachment struct {
	Name      string `json:"name,omitempty"`
	MediaType string `json:"media_type,omitempty"`
	Path      string `json:"path,omitempty"`
	Data      string `json:"data,omitempty"`
}

// Session represents a single conversation session.
type Session struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"` // optional user-defined name
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Mode      string    `json:"mode"`
	Model     string    `json:"model"`
	Workspace string    `json:"workspace"`
}

// Manager handles multiple sessions.
type Manager struct {
	root         string
	current      *Session
	currentLines []Line
	mu           sync.Mutex
	persisted    bool // whether the current session has been written to disk
}

// NewManager creates a session manager at the given root directory.
func NewManager(root string) *Manager {
	return &Manager{root: filepath.Join(root, ".tinycode", "history")}
}

// Current returns the current active session.
func (m *Manager) Current() *Session {
	return m.current
}

// CurrentLines returns lines of the current session.
func (m *Manager) CurrentLines() []Line {
	return m.currentLines
}

// LoadOrCreate loads the last session or creates a new one.
func (m *Manager) LoadOrCreate(mode, model, workspace string) (*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := os.MkdirAll(m.root, 0o755); err != nil {
		return nil, fmt.Errorf("create sessions dir: %w", err)
	}

	// Try to load meta file to find current session
	metaPath := filepath.Join(m.root, "meta.json")
	meta, err := loadMeta(metaPath)
	if err == nil && meta.CurrentID != "" {
		sess, lines, err := m.loadSession(meta.CurrentID)
		if err == nil {
			m.current = sess
			m.currentLines = lines
			m.persisted = true
			return sess, nil
		}
	}

	// Create new session
	sess := m.newSession(mode, model, workspace)
	m.current = sess
	m.currentLines = []Line{}
	m.persisted = false
	return sess, nil
}

// NewSession creates a new session in memory, not persisted until content is sent.
func (m *Manager) NewSession(mode, model, workspace string) (*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	sess := m.newSession(mode, model, workspace)
	m.current = sess
	m.currentLines = []Line{}
	m.persisted = false
	return sess, nil
}

func (m *Manager) newSession(mode, model, workspace string) *Session {
	now := time.Now()
	return &Session{
		ID:        now.Format("20060102-150405"),
		Name:      "",
		CreatedAt: now,
		UpdatedAt: now,
		Mode:      mode,
		Model:     model,
		Workspace: workspace,
	}
}

// SwitchSession switches to a different session by ID.
func (m *Manager) SwitchSession(id string) (*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	sess, lines, err := m.loadSession(id)
	if err != nil {
		return nil, err
	}
	m.current = sess
	m.currentLines = lines
	m.persisted = true
	if err := m.saveMeta(); err != nil {
		return nil, err
	}
	return sess, nil
}

// AppendLine adds a new line to the current session.
func (m *Manager) AppendLine(line Line) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.current == nil {
		return fmt.Errorf("no active session")
	}

	line.Timestamp = time.Now()
	m.currentLines = append(m.currentLines, line)
	m.current.UpdatedAt = time.Now()
	if m.persisted {
		return m.saveSession()
	}
	return nil
}

// SetSubTrace attaches a sub-agent's replay trail to the line at idx in place
// and persists immediately when the session is already on disk (background
// runs finish long after the dispatching turn, so this is the only write).
func (m *Manager) SetSubTrace(idx int, trace []Line) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.current == nil {
		return fmt.Errorf("no active session")
	}
	if idx < 0 || idx >= len(m.currentLines) {
		return fmt.Errorf("line index %d out of range (%d lines)", idx, len(m.currentLines))
	}
	m.currentLines[idx].SubTrace = trace
	m.current.UpdatedAt = time.Now()
	if m.persisted {
		return m.saveSession()
	}
	return nil
}

// ClearCurrent clears the current session content but keeps a record.
func (m *Manager) ClearCurrent() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.current == nil {
		return fmt.Errorf("no active session")
	}

	m.currentLines = []Line{{Type: "clear", Content: "session cleared", Timestamp: time.Now()}}
	m.current.UpdatedAt = time.Now()
	if m.persisted {
		return m.saveSession()
	}
	return nil
}

// ListSessions returns all available sessions.
func (m *Manager) ListSessions() ([]Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	entries, err := os.ReadDir(m.root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read sessions dir: %w", err)
	}

	var sessions []Session
	for _, entry := range entries {
		if entry.IsDir() || entry.Name() == "meta.json" {
			continue
		}
		name := entry.Name()
		if filepath.Ext(name) != ".jsonl" {
			continue
		}
		id := cleanSessionID(name)

		// Use file modification time as UpdatedAt
		info, err := entry.Info()
		modTime := time.Time{}
		if err == nil {
			modTime = info.ModTime()
		}

		// Read session header (first line)
		path := filepath.Join(m.root, name)
		file, err := os.Open(path)
		if err != nil {
			continue
		}

		sess := Session{ID: id, UpdatedAt: modTime}
		scanner := bufio.NewScanner(file)
		if scanner.Scan() {
			var line Line
			if err := json.Unmarshal(scanner.Bytes(), &line); err == nil {
				if line.Type == "session_meta" {
					sess.Name = line.Content
					sess.Mode = line.ToolName
					sess.Model = line.ToolOutput
					sess.CreatedAt = line.Timestamp
				}
			}
		}
		file.Close()
		sessions = append(sessions, sess)
	}

	// Sort by UpdatedAt descending
	for i := 0; i < len(sessions)-1; i++ {
		for j := i + 1; j < len(sessions); j++ {
			if sessions[i].UpdatedAt.Before(sessions[j].UpdatedAt) {
				sessions[i], sessions[j] = sessions[j], sessions[i]
			}
		}
	}

	return sessions, nil
}

func (m *Manager) loadSession(id string) (*Session, []Line, error) {
	path := filepath.Join(m.root, id+".jsonl")
	file, err := os.Open(path)
	if err != nil {
		return nil, nil, fmt.Errorf("open session file: %w", err)
	}
	defer file.Close()

	// Get file modification time as UpdatedAt
	info, err := file.Stat()
	modTime := time.Time{}
	if err == nil {
		modTime = info.ModTime()
	}

	var sess Session
	var lines []Line
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		var line Line
		if err := json.Unmarshal(scanner.Bytes(), &line); err != nil {
			continue
		}
		// First line contains session metadata in special fields
		if line.Type == "session_meta" {
			sess.ID = id
			sess.Name = line.Content
			sess.Mode = line.ToolName
			sess.Model = line.ToolOutput
			sess.CreatedAt = line.Timestamp
			sess.UpdatedAt = modTime
			continue
		}
		lines = append(lines, line)
	}

	if sess.ID == "" {
		sess.ID = id
	}
	if sess.UpdatedAt.IsZero() {
		sess.UpdatedAt = modTime
	}

	return &sess, lines, scanner.Err()
}

func (m *Manager) saveSession() error {
	if m.current == nil {
		return fmt.Errorf("no active session")
	}

	path := filepath.Join(m.root, m.current.ID+".jsonl")
	file, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("create session file: %w", err)
	}
	defer file.Close()

	// Write session metadata as first line
	metaLine := Line{
		Type:       "session_meta",
		Content:    m.current.Name,
		ToolName:   m.current.Mode,
		ToolOutput: m.current.Model,
		Timestamp:  m.current.CreatedAt,
	}
	data, _ := json.Marshal(metaLine)
	file.Write(append(data, '\n'))

	// Write all lines
	for _, line := range m.currentLines {
		data, _ := json.Marshal(line)
		file.Write(append(data, '\n'))
	}

	return nil
}

func (m *Manager) saveMeta() error {
	if m.current == nil {
		return nil
	}
	metaPath := filepath.Join(m.root, "meta.json")
	meta := Meta{CurrentID: m.current.ID}
	data, _ := json.Marshal(meta)
	return os.WriteFile(metaPath, append(data, '\n'), 0o644)
}

// Meta stores session metadata.
type Meta struct {
	CurrentID string `json:"current_id"`
}

func loadMeta(path string) (*Meta, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var meta Meta
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil, err
	}
	// Clean ID: remove any file extension if present
	meta.CurrentID = cleanSessionID(meta.CurrentID)
	return &meta, nil
}

func cleanSessionID(id string) string {
	// Remove .jsonl or .json extension if present
	id = strings.TrimSuffix(id, ".jsonl")
	id = strings.TrimSuffix(id, ".json")
	return id
}

// RenameCurrent updates the current session name.
func (m *Manager) RenameCurrent(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.current == nil {
		return fmt.Errorf("no active session")
	}
	m.current.Name = name
	m.current.UpdatedAt = time.Now()
	if m.persisted {
		return m.saveSession()
	}
	return nil
}

// PersistCurrent writes the current session to disk if it hasn't been saved yet.
func (m *Manager) PersistCurrent() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.current == nil {
		return nil
	}
	if m.persisted {
		return nil
	}
	if err := os.MkdirAll(m.root, 0o755); err != nil {
		return fmt.Errorf("create sessions dir: %w", err)
	}
	if err := m.saveSession(); err != nil {
		return err
	}
	if err := m.saveMeta(); err != nil {
		return err
	}
	m.persisted = true
	return nil
}

// UpdateMode updates the current session mode.
func (m *Manager) UpdateMode(mode string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.current == nil {
		return fmt.Errorf("no active session")
	}
	m.current.Mode = mode
	m.current.UpdatedAt = time.Now()
	if m.persisted {
		return m.saveSession()
	}
	return nil
}

// LastLines returns the last n lines of current session.
func (m *Manager) LastLines(n int) []Line {
	if n <= 0 || len(m.currentLines) <= n {
		return m.currentLines
	}
	return m.currentLines[len(m.currentLines)-n:]
}

// hydrateImage fills base64 Data from the saved file when a reloaded session
// line only carries the path.
func hydrateImage(img ImageAttachment) ImageAttachment {
	if img.Data != "" || img.Path == "" {
		return img
	}
	data, err := os.ReadFile(img.Path)
	if err != nil {
		return img
	}
	img.Data = base64.StdEncoding.EncodeToString(data)
	return img
}

// State is kept for compatibility with existing code.
type State struct {
	Messages    []Message
	Mode        string
	Model       string
	Workspace   string
	UpdatedAt   time.Time
	Interrupted bool
	// UsageIn/UsageOut 累计本会话的 token 消耗，来自 provider 流式响应的
	// usage 上报（provider 不上报时保持 0，/cost /context 展示）。
	UsageIn  int
	UsageOut int
	Requests int
}

// AddUsage 累加一次 LLM 请求的 token 用量。
func (s *State) AddUsage(in, out int) {
	if in <= 0 && out <= 0 {
		return
	}
	s.UsageIn += in
	s.UsageOut += out
	s.Requests++
}

type Message struct {
	Role       string
	Content    string            // text content
	Thinking   string            // thinking content
	Images     []ImageAttachment // image attachments on user messages
	ToolCalls  []ToolCallRecord  // assistant message with tool calls
	ToolResult *ToolResultRecord // tool_result message
	CreatedAt  time.Time
}

// ToolCallRecord records a tool call from the assistant.
type ToolCallRecord struct {
	ID    string
	Name  string
	Input string
}

// ToolResultRecord records a tool execution result.
type ToolResultRecord struct {
	ToolUseID string
	Name      string
	Content   string
	IsError   bool
}

// ExportMarkdown renders session history as a portable Markdown transcript:
// user/assistant turns as headings with body text, tool calls as fenced
// result blocks, and system/slash notes as quoted lines.
func ExportMarkdown(lines []Line) string {
	var b strings.Builder
	b.WriteString("# tinycode 会话导出\n\n")
	for _, line := range lines {
		switch line.Type {
		case "user":
			b.WriteString("## ❯ 用户\n\n" + strings.TrimSpace(line.Content) + "\n\n")
			if len(line.Images) > 0 {
				names := make([]string, 0, len(line.Images))
				for _, img := range line.Images {
					if img.Name != "" {
						names = append(names, img.Name)
					} else {
						names = append(names, img.Path)
					}
				}
				b.WriteString("（附图: " + strings.Join(names, ", ") + "）\n\n")
			}
		case "assistant":
			if line.Thinking != "" {
				b.WriteString("<details><summary>思考</summary>\n\n" + strings.TrimSpace(line.Thinking) + "\n\n</details>\n\n")
			}
			b.WriteString("## ✦ 助手\n\n" + strings.TrimSpace(line.Content) + "\n\n")
		case "tool":
			b.WriteString("**工具 " + line.ToolName + "**")
			if line.Duration != "" {
				b.WriteString("（" + line.Duration + "）")
			}
			b.WriteString("\n\n```\n" + strings.TrimSpace(line.ToolOutput) + "\n```\n\n")
		case "system", "slash", "error":
			content := strings.TrimSpace(line.Content)
			if content != "" {
				b.WriteString("> " + line.Type + ": " + content + "\n\n")
			}
		case "compact":
			b.WriteString("> 会话已压缩为摘要：\n\n" + strings.TrimSpace(line.Content) + "\n\n")
		case "clear":
			b.WriteString("---\n\n*（会话已清空）*\n\n")
		case "changes":
			b.WriteString("> 工作区变更汇总见会话记录\n\n")
		}
	}
	return b.String()
}

func NewState(mode, model, workspace string) *State {
	return &State{Mode: mode, Model: model, Workspace: workspace, Messages: make([]Message, 0, 16), UpdatedAt: time.Now()}
}

func (s *State) Append(role, content string) {
	s.Messages = append(s.Messages, Message{Role: role, Content: content, CreatedAt: time.Now()})
	s.UpdatedAt = time.Now()
}

// AppendWithImages appends a message carrying image attachments.
func (s *State) AppendWithImages(role, content string, images []ImageAttachment) {
	s.Messages = append(s.Messages, Message{Role: role, Content: content, Images: images, CreatedAt: time.Now()})
	s.UpdatedAt = time.Now()
}

func (s *State) AppendWithThinking(role, content, thinking string) {
	s.Messages = append(s.Messages, Message{Role: role, Content: content, Thinking: thinking, CreatedAt: time.Now()})
	s.UpdatedAt = time.Now()
}

func (s *State) AppendToolCalls(content string, toolCalls []ToolCallRecord) {
	s.Messages = append(s.Messages, Message{Role: "assistant", Content: content, ToolCalls: toolCalls, CreatedAt: time.Now()})
	s.UpdatedAt = time.Now()
}

func (s *State) AppendToolCallsWithThinking(content, thinking string, toolCalls []ToolCallRecord) {
	s.Messages = append(s.Messages, Message{Role: "assistant", Content: content, Thinking: thinking, ToolCalls: toolCalls, CreatedAt: time.Now()})
	s.UpdatedAt = time.Now()
}

func (s *State) AppendToolResult(toolUseID, name, content string, isError bool) {
	s.Messages = append(s.Messages, Message{
		Role:       "user",
		ToolResult: &ToolResultRecord{ToolUseID: toolUseID, Name: name, Content: content, IsError: isError},
		CreatedAt:  time.Now(),
	})
	s.UpdatedAt = time.Now()
}

func (s *State) UpdateToolResult(toolUseID string, content string, isError bool) {
	for i := len(s.Messages) - 1; i >= 0; i-- {
		if s.Messages[i].ToolResult != nil && s.Messages[i].ToolResult.ToolUseID == toolUseID {
			s.Messages[i].ToolResult.Content = content
			s.Messages[i].ToolResult.IsError = isError
			s.UpdatedAt = time.Now()
			return
		}
	}
}

// LinesToMessages converts session history Lines back to State Messages,
// so that switching to a historical session restores the LLM conversation context.
func LinesToMessages(lines []Line) []Message {
	var messages []Message
	toolIDCounter := 0
	i := 0
	for i < len(lines) {
		line := lines[i]
		switch line.Type {
		case "user":
			var images []ImageAttachment
			for _, img := range line.Images {
				images = append(images, hydrateImage(img))
			}
			messages = append(messages, Message{Role: "user", Content: line.Content, Images: images, CreatedAt: line.Timestamp})
			i++
		case "assistant":
			content := line.Content
			thinking := line.Thinking
			var toolCalls []ToolCallRecord
			var toolResults []Message
			// Look ahead for consecutive tool lines — they belong to this assistant response
			j := i + 1
			for j < len(lines) && lines[j].Type == "tool" {
				id := fmt.Sprintf("hist_%d", toolIDCounter)
				toolIDCounter++
				tl := lines[j]
				toolCalls = append(toolCalls, ToolCallRecord{ID: id, Name: tl.ToolName, Input: tl.ToolInput})
				toolResults = append(toolResults, Message{
					Role:       "user",
					ToolResult: &ToolResultRecord{ToolUseID: id, Name: tl.ToolName, Content: tl.ToolOutput, IsError: tl.Failed},
					CreatedAt:  tl.Timestamp,
				})
				j++
			}
			messages = append(messages, Message{Role: "assistant", Content: content, Thinking: thinking, ToolCalls: toolCalls, CreatedAt: line.Timestamp})
			messages = append(messages, toolResults...)
			i = j
		case "tool":
			// Standalone tool call (no preceding assistant text line)
			id := fmt.Sprintf("hist_%d", toolIDCounter)
			toolIDCounter++
			messages = append(messages, Message{
				Role:      "assistant",
				ToolCalls: []ToolCallRecord{{ID: id, Name: line.ToolName, Input: line.ToolInput}},
				CreatedAt: line.Timestamp,
			})
			messages = append(messages, Message{
				Role:       "user",
				ToolResult: &ToolResultRecord{ToolUseID: id, Name: line.ToolName, Content: line.ToolOutput, IsError: line.Failed},
				CreatedAt:  line.Timestamp,
			})
			i++
		case "slash":
			messages = append(messages, Message{Role: "user", Content: line.Content, CreatedAt: line.Timestamp})
			i++
		case "system":
			messages = append(messages, Message{Role: "assistant", Content: line.Content, CreatedAt: line.Timestamp})
			i++
		case "error":
			messages = append(messages, Message{Role: "assistant", Content: "Error: " + line.Content, CreatedAt: line.Timestamp})
			i++
		case "pending", "changes":
			// Display-only lines (diff preview, workspace-change summary);
			// they carry no LLM conversation context.
			i++
		case "clear":
			messages = nil
			i++
		case "compact":
			// Compaction replaces everything before it with the stored summary,
			// matching what agent.Compact did to the live state.
			messages = []Message{{
				Role:      "user",
				Content:   "This conversation was compacted. Summary of everything before this point:\n\n" + line.Content,
				CreatedAt: line.Timestamp,
			}}
			i++
		}
	}
	return messages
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

// Store is kept for compatibility.
type Store struct {
	root string
	mu   sync.Mutex
}

func NewStore(root string) *Store {
	return &Store{root: root}
}

func (st *Store) Save(state *State) error {
	st.mu.Lock()
	defer st.mu.Unlock()

	if err := os.MkdirAll(filepath.Join(st.root, ".tinycode", "state"), 0o755); err != nil {
		return fmt.Errorf("create state dir: %w", err)
	}

	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal session: %w", err)
	}

	timestamp := time.Now().Format("20060102-150405")
	snapshotPath := filepath.Join(st.root, ".tinycode", "state", timestamp+".json")
	latestPath := filepath.Join(st.root, ".tinycode", "state", "latest.json")
	if err := os.WriteFile(snapshotPath, append(data, '\n'), 0o644); err != nil {
		return fmt.Errorf("write snapshot: %w", err)
	}
	if err := os.WriteFile(latestPath, append(data, '\n'), 0o644); err != nil {
		return fmt.Errorf("write latest snapshot: %w", err)
	}
	return nil
}
