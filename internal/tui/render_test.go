package tui

import (
	"regexp"
	"strings"
	"testing"

	"tinycode/internal/session"
	"tinycode/pkg/uikit"
)

var sgrRe = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func TestConversationRowsShareAlignmentGrid(t *testing.T) {
	v := convView{
		lines: []session.Line{
			{Type: "user", Content: "你好\n第二行"},
			{Type: "assistant", Thinking: "先想一下"},
			{Type: "tool", ToolName: "read_file", ToolInput: `{"path":"a.go"}`, ToolOutput: "x\ny", Duration: "1s"},
			{Type: "assistant", Content: "这是结论\n\n第二段"},
			{Type: "changes", Content: `[{"action":"updated","path":"a.go"}]`},
		},
		width:            60,
		md:               &uikit.Markdown{},
		expandedProcess:  map[int]bool{0: true},
		expandedThinking: map[int]bool{1: true},
	}
	raw := renderConversation(v)
	for _, line := range strings.Split(raw, "\n") {
		if w := uikit.Width(line); w > v.width {
			t.Fatalf("line width %d exceeds viewport %d: %q", w, v.width, sgrRe.ReplaceAllString(line, ""))
		}
	}
	lines := strings.Split(sgrRe.ReplaceAllString(raw, ""), "\n")
	find := func(substr string) string {
		for _, line := range lines {
			if strings.Contains(line, substr) {
				return line
			}
		}
		t.Fatalf("missing line containing %q", substr)
		return ""
	}
	checkColumn := func(line, token string, want int) {
		idx := strings.Index(line, token)
		if idx < 0 {
			t.Fatalf("token %q missing in %q", token, line)
		}
		if got := uikit.Width(line[:idx]); got != want {
			t.Fatalf("%q should start at column %d, got %d in %q", token, want, got, line)
		}
	}
	checkColumn(find("你好"), "❯", 2)
	checkColumn(find("你好"), "你好", 4)
	checkColumn(find("第二行"), "第二行", 4)
	checkColumn(find("执行过程"), "●", 2)
	checkColumn(find("执行过程"), "▾", 4)
	checkColumn(find("▾ 思考"), "●", 2)
	checkColumn(find("▾ 思考"), "▾", 4)
	checkColumn(find("先想一下"), "先想一下", 4)
	checkColumn(find("读取 a.go"), "▤", 2)
	checkColumn(find("读取 a.go"), "读取", 4)
	checkColumn(find("这是结论"), "✦", 2)
	checkColumn(find("这是结论"), "这是结论", 4)
	checkColumn(find("第二段"), "第二段", 4)
	checkColumn(find("工作区变更"), "⬒", 2)
	checkColumn(find("工作区变更"), "工作区变更", 4)
	checkColumn(find("更新 a.go"), "M", 4)
}
