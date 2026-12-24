package uikit

import (
	"strings"
	"testing"
	"time"
)

func TestUserMessageFillsWidthWithBackground(t *testing.T) {
	view := UserMessage{Text: "帮我看看这个报错", Width: 40}.View()
	if !strings.Contains(plain(view), "❯") || !strings.Contains(plain(view), "帮我看看这个报错") {
		t.Fatalf("user message missing marker or text:\n%s", view)
	}
	if !strings.Contains(view, "48;5;237") {
		t.Fatalf("user message should paint the UserBg block:\n%q", view)
	}
	for _, line := range strings.Split(view, "\n") {
		if w := Width(line); w > 40 {
			t.Fatalf("line width %d exceeds 40: %q", w, plain(line))
		}
	}
}

func TestAssistantMessageAlignmentAndWidth(t *testing.T) {
	outer := plain(AssistantMessage{Body: "final answer", Width: 40}.View())
	if !strings.HasPrefix(outer, "  ✦ ") {
		t.Fatalf("assistant icon should sit at column 2, got %q", outer)
	}
	if idx := strings.Index(outer, "final answer"); idx < 0 || Width(outer[:idx]) != 4 {
		t.Fatalf("assistant body should start at column 4, got %q", outer)
	}
	multiline := plain(AssistantMessage{Body: "line one\nline two", Width: 40}.View())
	lines := strings.Split(multiline, "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "  ✦ line one") || !strings.HasPrefix(lines[1], "    line two") {
		t.Fatalf("multiline assistant rows misaligned: %q", lines)
	}
	if AssistantContentWidth(40) != 36 || AssistantContentWidth(10) != 20 {
		t.Fatalf("unexpected content widths: %d %d", AssistantContentWidth(40), AssistantContentWidth(10))
	}
}

func TestThinkingBlockCollapsedExpandedAndLive(t *testing.T) {
	collapsed := ThinkingBlock{Text: "deep thought", Duration: 1500 * time.Millisecond, Width: 60}
	header := plain(collapsed.HeaderLine())
	if !strings.Contains(header, "▸ 思考 · 持续了 2 秒") {
		t.Fatalf("collapsed header = %q", header)
	}
	if collapsed.Body() != "" {
		t.Fatal("collapsed thinking body must be empty")
	}

	expanded := ThinkingBlock{Text: "deep thought", Expanded: true, Duration: 3 * time.Second, Width: 60}
	if !strings.Contains(plain(expanded.HeaderLine()), "▾ 思考 · 持续了 3 秒") {
		t.Fatalf("expanded header = %q", plain(expanded.HeaderLine()))
	}
	if !strings.Contains(plain(expanded.Body()), "deep thought") {
		t.Fatalf("expanded body missing text: %q", plain(expanded.Body()))
	}
	for _, line := range strings.Split(expanded.Body(), "\n") {
		if w := Width(line); w > 60 {
			t.Fatalf("thinking body line exceeds width: %d", w)
		}
	}

	live := ThinkingBlock{Text: "stream", Expanded: true, Live: true, Frame: 2, Width: 60}
	if strings.Contains(plain(live.Label()), "▾") {
		t.Fatalf("live expanded thinking should use the frame spinner, got %q", plain(live.Label()))
	}
}

func TestThinkingBlockTruncatesAtMaxLines(t *testing.T) {
	block := ThinkingBlock{Text: "a\nb\nc\nd", Expanded: true, Width: 60, MaxLines: 2}
	body := plain(block.Body())
	if !strings.Contains(body, "还有 2 行") {
		t.Fatalf("expected line cap hint, got %q", body)
	}
}

func TestConversationComponentsShareAlignmentGrid(t *testing.T) {
	userLines := strings.Split(plain(UserMessage{Text: "hi", Width: 40}.View()), "\n")
	// Row 0/2 are vertical padding, row 1 is the message row.
	if got := strings.Index(userLines[1], "❯"); got != 2 {
		t.Fatalf("user marker column = %d, want 2: %q", got, userLines[1])
	}
	if idx := strings.Index(userLines[1], "hi"); idx < 0 || Width(userLines[1][:idx]) != 4 {
		t.Fatalf("user text should start at column 4: %q", userLines[1])
	}

	thinking := ThinkingBlock{Text: "思考正文", Expanded: true, Width: 40}
	thinkingHeader := plain(thinking.HeaderLine())
	if got := strings.Index(thinkingHeader, "●"); got != 2 {
		t.Fatalf("thinking dot column = %d, want 2", got)
	}
	if idx := strings.Index(thinkingHeader, "▾"); idx < 0 || Width(thinkingHeader[:idx]) != 4 {
		t.Fatalf("thinking label should start at column 4: %q", thinkingHeader)
	}
	if got := strings.Index(plain(thinking.Body()), "思考正文"); got != 4 {
		t.Fatalf("thinking body column = %d, want 4", got)
	}

	fold := ProcessFold{Parts: []string{"思考 1"}}
	foldHeader := plain(fold.HeaderLine())
	if got := strings.Index(foldHeader, "●"); got != 2 {
		t.Fatalf("process dot column = %d, want 2", got)
	}
	if idx := strings.Index(foldHeader, "▸"); idx < 0 || Width(foldHeader[:idx]) != 4 {
		t.Fatalf("process label should start at column 4: %q", foldHeader)
	}

	system := plain(SystemLine("saved"))
	if got := strings.Index(system, "●"); got != 2 || !strings.HasPrefix(system, "  ● saved") {
		t.Fatalf("system row misaligned: %q", system)
	}
	errLine := plain(ErrorLine("boom"))
	if got := strings.Index(errLine, "●"); got != 2 || !strings.HasPrefix(errLine, "  ● boom") {
		t.Fatalf("error row misaligned: %q", errLine)
	}
	busy := plain(BusyLine(0, "思考中"))
	if idx := strings.Index(busy, "思考中"); idx < 0 || Width(busy[:idx]) != 4 {
		t.Fatalf("busy label should start at column 4: %q", busy)
	}
}

func TestProcessFoldLabelAndRunningFrame(t *testing.T) {
	fold := ProcessFold{Expanded: false, Parts: []string{"思考 1", "输出 2", "工具 3"}}
	if got := plain(fold.HeaderLine()); !strings.Contains(got, "▸ 执行过程 · 思考 1 · 输出 2 · 工具 3") {
		t.Fatalf("fold header = %q", got)
	}
	running := ProcessFold{Expanded: true, Running: true, Parts: []string{"工具 1"}, Frame: 0}
	if got := plain(running.Label()); !strings.HasPrefix(got, "⟳") || !strings.Contains(got, "运行中") {
		t.Fatalf("running label = %q", got)
	}
}

func TestConversationStandalonePrimitives(t *testing.T) {
	if w := Width(Separator(40)); w != 40 {
		t.Fatalf("separator width = %d, want 40", w)
	}
	if w := Width(Separator(2)); w != 10 {
		t.Fatalf("separator minimum width = %d, want 10", w)
	}
	if got := plain(NoticeLine("/help")); got != "    /help" {
		t.Fatalf("notice line should align to content column, got %q", got)
	}
	if got := plain(SystemLine("saved")); !strings.Contains(got, "●") || !strings.Contains(got, "saved") {
		t.Fatalf("system line = %q", got)
	}
	if got := plain(EventTitle("--- session cleared ---")); got != "    --- session cleared ---" {
		t.Fatalf("event title should align to content column, got %q", got)
	}
	if got := plain(ErrorLine("boom")); !strings.Contains(got, "●") || !strings.Contains(got, "boom") {
		t.Fatalf("error line = %q", got)
	}
	if got := plain(BusyLine(1, "思考中")); !strings.Contains(got, "思考中") {
		t.Fatalf("busy line = %q", got)
	}
	for _, line := range strings.Split(SystemBlock("compacted summary", 40), "\n") {
		if w := Width(line); w > 40 {
			t.Fatalf("system block line width %d exceeds 40", w)
		}
	}
}

func TestRowsMatchesWrappedHeight(t *testing.T) {
	if got := Rows("a\nb\nc", 40); got != 3 {
		t.Fatalf("Rows short lines = %d, want 3", got)
	}
	if got := Rows("", 40); got != 1 {
		t.Fatalf("Rows empty string = %d, want 1", got)
	}
	long := strings.Repeat("字", 30) // 60 display columns
	if got := Rows(long, 20); got != 3 {
		t.Fatalf("Rows wrapped CJK = %d, want 3", got)
	}
}

func TestMarkdownRenderAndReset(t *testing.T) {
	var md Markdown
	if got := md.Render("", 80); got != "" {
		t.Fatalf("empty markdown should render empty, got %q", got)
	}
	out := md.Render("# 标题\n\n正文", 80)
	if !strings.Contains(plain(out), "标题") || !strings.Contains(plain(out), "正文") {
		t.Fatalf("markdown render missing text: %q", plain(out))
	}
	for _, line := range strings.Split(plain(out), "\n") {
		if strings.Contains(line, "正文") && strings.HasPrefix(line, " ") {
			t.Fatalf("markdown paragraph should not add document margin: %q", line)
		}
	}
	if cached := md.Render("# 标题\n\n正文", 80); cached != out {
		t.Fatal("same input/width should hit cache")
	}
	md.Reset()
	if md.cache != nil || md.renderer != nil {
		t.Fatal("Reset should clear cache and renderer")
	}
}

func TestUserMessageMultilineKeepsBackgroundAcrossRows(t *testing.T) {
	view := UserMessage{Text: "第一行\n第二行", Width: 40}.View()
	lines := strings.Split(view, "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 rows (padding + 2 text + padding), got %d", len(lines))
	}
	for i, line := range lines {
		if !strings.HasPrefix(plain(line), "  ") {
			t.Fatalf("row %d missing session indent: %q", i, plain(line))
		}
		rest := strings.TrimPrefix(line, "  ")
		if !strings.Contains(rest, "48;5;237") {
			t.Fatalf("row %d should start the UserBg block at column 2: %q", i, rest)
		}
	}
}
