package tui

import (
	"strings"
	"testing"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"

	"tinycode/internal/agent"
	"tinycode/internal/session"
	"tinycode/internal/tools"
	"tinycode/pkg/uikit"
)

func TestWorkspaceChangesSummarizedAfterDone(t *testing.T) {
	model := newTestModel(t)
	model.state.Mode = "bypass" // auto-apply writes

	updated, _ := model.Update(toolMsg{call: agent.ToolCall{
		Name: "edit_file", Input: `{"path":"a.go"}`, Output: "diff", Succeeded: true,
		Pending: &tools.PendingWrite{Path: "a.go", Content: "x", Diff: "-a\n+b"},
	}})
	model = updated.(Model)
	updated, _ = model.Update(toolMsg{call: agent.ToolCall{
		Name: "move", Input: `{"src":"old.txt","dst":"new.txt"}`, Output: "", Succeeded: true,
	}})
	model = updated.(Model)
	updated, _ = model.Update(doneMsg{})
	model = updated.(Model)

	var found *session.Line
	for i := range model.manager.CurrentLines() {
		l := &model.manager.CurrentLines()[i]
		if l.Type == "changes" {
			found = l
		}
	}
	if found == nil {
		t.Fatal("expected a changes line after done")
	}
	if !strings.Contains(found.Content, `"a.go"`) || !strings.Contains(found.Content, `"new.txt"`) {
		t.Fatalf("changes line missing observed paths: %q", found.Content)
	}
	// The card must render with both entries.
	content := model.renderLines()
	if !strings.Contains(content, "工作区变更") || !strings.Contains(content, "2 个文件") {
		t.Fatalf("changes card not rendered:\n%s", content)
	}
	if !strings.Contains(content, "→ new.txt") {
		t.Fatalf("moved entry should show source and destination:\n%s", content)
	}
	// Tracker must be reset after the run.
	if len(model.turnChanges) != 0 {
		t.Fatalf("turn changes not reset: %v", model.turnChanges)
	}
}

func TestWorkspaceChangesCancelledWriteNotRecorded(t *testing.T) {
	model := newTestModel(t) // read mode: pending write needs confirmation
	updated, _ := model.Update(toolMsg{call: agent.ToolCall{
		Name:    "edit_file",
		Pending: &tools.PendingWrite{Path: "a.go", Content: "x", Diff: "-a\n+b"},
	}})
	model = updated.(Model)
	if model.overlay != overlayPending {
		t.Fatal("expected pending overlay")
	}
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyEsc})
	model = updated.(Model)
	updated, _ = model.Update(doneMsg{})
	model = updated.(Model)
	for _, l := range model.manager.CurrentLines() {
		if l.Type == "changes" {
			t.Fatal("cancelled write must not appear in workspace changes")
		}
	}
}

func TestWorkspaceChangesNewFileAutoApplied(t *testing.T) {
	model := newTestModel(t) // read mode, but new files auto-apply
	updated, _ := model.Update(toolMsg{call: agent.ToolCall{
		Name: "write_file", Succeeded: true,
		Pending: &tools.PendingWrite{Path: "new.txt", Content: "x", Diff: "+x", IsNew: true},
	}})
	model = updated.(Model)
	updated, _ = model.Update(doneMsg{})
	model = updated.(Model)

	var found *session.Line
	for i := range model.manager.CurrentLines() {
		l := &model.manager.CurrentLines()[i]
		if l.Type == "changes" {
			found = l
		}
	}
	if found == nil {
		t.Fatal("expected a changes line for the auto-applied new file")
	}
	if !strings.Contains(found.Content, `"created"`) {
		t.Fatalf("new file should be classified as created: %q", found.Content)
	}
}

func TestWorkspaceChangesEditAfterCreateStaysCreated(t *testing.T) {
	model := newTestModel(t)
	model.state.Mode = "bypass"
	updated, _ := model.Update(toolMsg{call: agent.ToolCall{
		Name: "write_file", Succeeded: true,
		Pending: &tools.PendingWrite{Path: "a.go", Content: "v1", Diff: "+v1", IsNew: true},
	}})
	model = updated.(Model)
	updated, _ = model.Update(toolMsg{call: agent.ToolCall{
		Name: "edit_file", Succeeded: true,
		Pending: &tools.PendingWrite{Path: "a.go", Content: "v2", Diff: "-v1\n+v2"},
	}})
	model = updated.(Model)
	updated, _ = model.Update(doneMsg{})
	model = updated.(Model)

	var found *session.Line
	for i := range model.manager.CurrentLines() {
		l := &model.manager.CurrentLines()[i]
		if l.Type == "changes" {
			found = l
		}
	}
	if found == nil {
		t.Fatal("expected a changes line")
	}
	if strings.Count(found.Content, "a.go") != 1 {
		t.Fatalf("entries should be deduplicated per path: %q", found.Content)
	}
	if !strings.Contains(found.Content, `"created"`) {
		t.Fatalf("creation must win over a later edit: %q", found.Content)
	}
}

func TestFailedToolNotTracked(t *testing.T) {
	model := newTestModel(t)
	updated, _ := model.Update(toolMsg{call: agent.ToolCall{
		Name: "delete", Input: `{"path":"a.txt"}`, Output: "no such file", Succeeded: false,
	}})
	model = updated.(Model)
	updated, _ = model.Update(doneMsg{})
	model = updated.(Model)
	for _, l := range model.manager.CurrentLines() {
		if l.Type == "changes" {
			t.Fatal("failed tool calls must not be tracked")
		}
	}
}

func TestChangesLineSkippedInLinesToMessages(t *testing.T) {
	messages := session.LinesToMessages([]session.Line{
		{Type: "user", Content: "hi"},
		{Type: "changes", Content: `[{"action":"updated","path":"a.go"}]`},
	})
	if len(messages) != 1 {
		t.Fatalf("changes line must not enter the LLM context, got %+v", messages)
	}
}

func TestToolInputSummaryDeterministicAndCJKSafe(t *testing.T) {
	in := `{"b":"第二","a":"很宽的一行"}`
	s1 := toolInputSummary("unknown_tool", in)
	s2 := toolInputSummary("unknown_tool", in)
	if s1 != s2 {
		t.Fatalf("summary must be deterministic across calls: %q vs %q", s1, s2)
	}
	if !utf8.ValidString(s1) {
		t.Fatalf("summary split a multi-byte rune: %q", s1)
	}
	long := `{"path":"` + strings.Repeat("很宽", 30) + `.txt"}`
	if s := toolInputSummary("read_file", long); !utf8.ValidString(s) {
		t.Fatalf("long CJK path truncated mid-rune: %q", s)
	}
}

func TestExpandedToolOutputCapped(t *testing.T) {
	lines := make([]string, 1000)
	for i := range lines {
		lines[i] = "output line"
	}
	card := toolCard{Name: "grep", Output: strings.Join(lines, "\n"), Expanded: true, Width: 80}.View()
	if strings.Count(card, "output line") > maxToolOutputLines {
		t.Fatalf("expanded output not capped at %d lines", maxToolOutputLines)
	}
	if !strings.Contains(card, "还有 600 行") {
		t.Fatalf("expected an overflow hint:\n%.400s", cardTail(card, 400))
	}
}

func cardTail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

func TestThinkingHeaderShowsDuration(t *testing.T) {
	// Default: the overall process fold is collapsed, the final answer stays
	// outside, and thinking is hidden.
	content := renderConversation(convView{
		lines: []session.Line{{Type: "assistant", Content: "answer", Thinking: "thought", Duration: "1500ms"}},
		width: 80,
		md:    &uikit.Markdown{},
	})
	if !strings.Contains(content, "▸ 执行过程 · 思考 1") {
		t.Fatalf("process fold header missing:\n%s", content)
	}
	if !strings.Contains(content, "answer") {
		t.Fatalf("final answer must stay outside the fold:\n%s", content)
	}
	if strings.Contains(content, "thought") {
		t.Fatalf("thinking content must be collapsed by default:\n%s", content)
	}

	expandedFold := renderConversation(convView{
		lines:           []session.Line{{Type: "assistant", Content: "answer", Thinking: "thought", Duration: "1500ms"}},
		expandedProcess: map[int]bool{0: true},
		width:           80,
		md:              &uikit.Markdown{},
	})
	if !strings.Contains(expandedFold, "▸ 思考 · 持续了 2 秒") {
		t.Fatalf("collapsed thinking header should keep the persisted duration:\n%s", expandedFold)
	}
	if strings.Contains(expandedFold, "thought") {
		t.Fatalf("thinking content must stay hidden until expanded:\n%s", expandedFold)
	}

	expandedThinking := renderConversation(convView{
		lines:            []session.Line{{Type: "assistant", Content: "answer", Thinking: "thought", Duration: "1500ms"}},
		expandedProcess:  map[int]bool{0: true},
		expandedThinking: map[int]bool{0: true},
		width:            80,
		md:               &uikit.Markdown{},
	})
	if !strings.Contains(expandedThinking, "▾ 思考 · 持续了 2 秒") {
		t.Fatalf("expanded thinking header must render:\n%s", expandedThinking)
	}
	if !strings.Contains(expandedThinking, "thought") {
		t.Fatalf("expanded thinking content must be visible:\n%s", expandedThinking)
	}
}
