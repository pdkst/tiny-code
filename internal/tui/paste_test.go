package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"tinycode/internal/session"
)

func TestClipboardImagePasteAddsAttachmentAndSends(t *testing.T) {
	model := newTestModel(t)
	png := []byte("\x89PNG\r\n\x1a\nfake-image-bytes")
	updated, _ := model.Update(clipboardMsg{image: png, mediaType: "image/png", ext: ".png"})
	model = updated.(Model)
	if len(model.attachments) != 1 || model.attachments[0].kind != "image" {
		t.Fatalf("expected one image attachment, got %+v", model.attachments)
	}
	att := model.attachments[0]
	if !strings.HasPrefix(att.path, model.state.Workspace) || !strings.Contains(att.path, string(filepath.Separator)+".tinycode"+string(filepath.Separator)+"attachments"+string(filepath.Separator)) {
		t.Fatalf("image not saved under workspace .tinycode/attachments: %q", att.path)
	}
	if data, err := os.ReadFile(att.path); err != nil || string(data) != string(png) {
		t.Fatalf("saved image mismatch: err=%v data=%q", err, data)
	}
	if got := model.input.Value(); got != "[Image #1]" {
		t.Fatalf("input should contain inline image marker, got %q", got)
	}
	if got := model.input.Position(); got != len([]rune("[Image #1]")) {
		t.Fatalf("cursor should sit after image marker, got %d", got)
	}
	if !strings.Contains(model.renderInputView(), "[Image #1]") {
		t.Fatalf("input view should render inline image marker: %q", model.renderInputView())
	}

	// Sending with an image attachment plus captured text is allowed.
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("看看这张图")})
	model = updated.(Model)
	if got := model.input.Value(); got != "[Image #1]看看这张图" {
		t.Fatalf("typed text should follow inline marker, got %q", got)
	}
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	model = updated.(Model)
	if len(model.attachments) != 0 {
		t.Fatalf("attachments should be consumed on send: %+v", model.attachments)
	}
	lines := model.manager.CurrentLines()
	if len(lines) != 1 || lines[0].Type != "user" || lines[0].Content != "看看这张图" {
		t.Fatalf("unexpected lines: %+v", lines)
	}
	if len(lines[0].Images) != 1 || lines[0].Images[0].Path != att.path || lines[0].Images[0].MediaType != "image/png" {
		t.Fatalf("user line should carry image attachment: %+v", lines[0].Images)
	}
}

func TestClipboardTextPasteAttached(t *testing.T) {
	model := newTestModel(t)
	updated, _ := model.Update(clipboardMsg{text: "hello clipboard"})
	model = updated.(Model)
	if got := model.input.Value(); got != "[Pasted text #1 +1 lines]" {
		t.Fatalf("input should contain inline pasted-text marker, got %q", got)
	}
	if len(model.attachments) != 1 || model.attachments[0].kind != "text" || model.attachments[0].lines != 1 {
		t.Fatalf("expected a 1-line pasted-text attachment, got %+v", model.attachments)
	}
	if model.attachments[0].text != "hello clipboard" {
		t.Fatalf("pasted text = %q", model.attachments[0].text)
	}

	model.input.SetValue("")
	model.attachments = nil
	model.attachSeq = 0
	updated, _ = model.Update(clipboardMsg{text: "第一行\n第二行\n"})
	model = updated.(Model)
	if got := model.input.Value(); got != "[Pasted text #1 +2 lines]" {
		t.Fatalf("multi-line clipboard marker = %q", got)
	}
	if len(model.attachments) != 1 || model.attachments[0].kind != "text" {
		t.Fatalf("expected pasted-text attachment, got %+v", model.attachments)
	}
	if model.attachments[0].text != "第一行\n第二行" {
		t.Fatalf("pasted text = %q", model.attachments[0].text)
	}

	// Empty clipboard reports a hint instead of doing nothing confusingly.
	updated, _ = model.Update(clipboardMsg{})
	model = updated.(Model)
	last := model.manager.CurrentLines()[len(model.manager.CurrentLines())-1]
	if !strings.Contains(last.Content, "剪贴板为空") {
		t.Fatalf("expected empty clipboard hint, got %+v", last)
	}
}

func TestEmptyBracketedPasteFallsBackToClipboard(t *testing.T) {
	model := newTestModel(t)
	updated, cmd := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Paste: true})
	model = updated.(Model)
	if cmd == nil {
		t.Fatalf("empty bracketed paste should trigger clipboard read")
	}
	if len(model.attachments) != 0 {
		t.Fatalf("no attachment should be added before clipboard read: %+v", model.attachments)
	}
}

func TestPastedTextRenderedAsCompactMarker(t *testing.T) {
	model := newTestModel(t)
	model.input.SetValue("分析这段日志")
	updated, _ := model.Update(clipboardMsg{text: "line1\nline2\nline3"})
	model = updated.(Model)
	if got := model.input.Value(); got != "分析这段日志[Pasted text #1 +3 lines]" {
		t.Fatalf("inline pasted marker value = %q", got)
	}
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	model = updated.(Model)
	rendered := model.renderLines()
	if !strings.Contains(rendered, "[Pasted text #1 +3 lines]") {
		t.Fatalf("rendered conversation should show the pasted-text marker: %q", rendered)
	}
	if strings.Contains(rendered, "line1") {
		t.Fatalf("rendered conversation should not dump raw pasted content: %q", rendered)
	}
	// Stored content (sent to the model) still carries the full block.
	lines := model.manager.CurrentLines()
	if !strings.Contains(lines[0].Content, "line1\nline2\nline3") {
		t.Fatalf("stored user line lost pasted content: %q", lines[0].Content)
	}
}

func TestPastedTextAttachmentSentWithPrompt(t *testing.T) {
	model := newTestModel(t)
	model.input.SetValue("分析这段日志")
	updated, _ := model.Update(clipboardMsg{text: "line1\nline2\nline3"})
	model = updated.(Model)
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	model = updated.(Model)
	lines := model.manager.CurrentLines()
	if len(lines) != 1 || lines[0].Type != "user" {
		t.Fatalf("expected one user line, got %+v", lines)
	}
	content := lines[0].Content
	for _, want := range []string{"分析这段日志", "[Pasted text #1 +3 lines]", "line1\nline2\nline3", "[/Pasted text #1]"} {
		if !strings.Contains(content, want) {
			t.Fatalf("line content missing %q: %q", want, content)
		}
	}
	if len(lines[0].Images) != 0 {
		t.Fatalf("text attachments should not add images: %+v", lines[0].Images)
	}
}

func TestImageAttachmentBackspaceRemoves(t *testing.T) {
	model := newTestModel(t)
	updated, _ := model.Update(clipboardMsg{image: []byte("img"), mediaType: "image/png", ext: ".png"})
	model = updated.(Model)
	if len(model.attachments) != 1 {
		t.Fatalf("expected image attachment: %+v", model.attachments)
	}
	if got := model.input.Value(); got != "[Image #1]" {
		t.Fatalf("inline image marker = %q", got)
	}
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	model = updated.(Model)
	if len(model.attachments) != 0 {
		t.Fatalf("backspace should remove image attachment: %+v", model.attachments)
	}
	if got := model.input.Value(); got != "" {
		t.Fatalf("backspace should remove inline marker, got %q", got)
	}
}

func TestInlineTokensMoveAsWholeElements(t *testing.T) {
	model := newTestModel(t)
	updated, _ := model.Update(clipboardMsg{image: []byte("img"), mediaType: "image/png", ext: ".png"})
	model = updated.(Model)
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("b")})
	model = updated.(Model)
	// Value: [Image #1]b (marker is 10 runes), cursor at end (11).
	if got := model.input.Position(); got != 11 {
		t.Fatalf("cursor after typing = %d", got)
	}
	// One Left moves over the single rune 'b'; next Left jumps the whole marker.
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyLeft})
	model = updated.(Model)
	if got := model.input.Position(); got != 10 {
		t.Fatalf("left over text = %d", got)
	}
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyLeft})
	model = updated.(Model)
	if got := model.input.Position(); got != 0 {
		t.Fatalf("left across image token = %d", got)
	}
	// One Right jumps from before the token to its end in a single step.
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyRight})
	model = updated.(Model)
	if got := model.input.Position(); got != 10 {
		t.Fatalf("right across image token = %d", got)
	}

	// Prepending text: value a[Image #1]; Left from end jumps over the token.
	model.input.SetValue("a[Image #1]")
	model.input.CursorEnd()
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyLeft})
	model = updated.(Model)
	if got := model.input.Position(); got != 1 {
		t.Fatalf("left from token end = %d", got)
	}
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyLeft})
	model = updated.(Model)
	if got := model.input.Position(); got != 0 {
		t.Fatalf("left over text = %d", got)
	}
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyRight})
	model = updated.(Model)
	if got := model.input.Position(); got != 1 {
		t.Fatalf("right over text = %d", got)
	}
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyRight})
	model = updated.(Model)
	if got := model.input.Position(); got != 11 {
		t.Fatalf("right across token = %d", got)
	}
	// Forward Delete at token start removes the whole token and its attachment.
	model.input.SetCursor(1)
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyDelete})
	model = updated.(Model)
	if got := model.input.Value(); got != "a" {
		t.Fatalf("delete token value = %q", got)
	}
	if len(model.attachments) != 0 {
		t.Fatalf("delete token should drop attachment: %+v", model.attachments)
	}
}

func TestRenderUserLineShowsImageMarkers(t *testing.T) {
	model := newTestModel(t)
	model.appendLine(session.Line{
		Type:    "user",
		Content: "看图",
		Images:  []session.ImageAttachment{{Name: "Image #1", Path: filepath.Join(model.state.Workspace, "x.png"), MediaType: "image/png"}},
	})
	model.updateViewport()
	if !strings.Contains(model.viewport.View(), "[Image #1]") {
		t.Fatalf("user line should render image marker:\n%s", model.viewport.View())
	}
}
