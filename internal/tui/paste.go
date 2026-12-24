package tui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"tinycode/internal/session"
)

// pendingAttachment is an attachment waiting for the next submission: either
// a clipboard image saved on disk or a pasted text block.
type pendingAttachment struct {
	id        int
	kind      string // "image" | "text"
	name      string
	path      string // absolute image path (kind == "image")
	mediaType string
	text      string // pasted text (kind == "text")
	lines     int
}

// clipboardMsg carries the clipboard contents read asynchronously by Ctrl+V.
type clipboardMsg struct {
	image     []byte
	mediaType string
	ext       string
	text      string
}

func clipboardPasteCmd() tea.Cmd {
	return func() tea.Msg { return readClipboard() }
}

// readClipboard prefers an image on the clipboard, falling back to text.
func readClipboard() clipboardMsg {
	if data, mediaType, ext, ok := readClipboardImage(); ok {
		return clipboardMsg{image: data, mediaType: mediaType, ext: ext}
	}
	if text, ok := readClipboardText(); ok && strings.TrimSpace(text) != "" {
		return clipboardMsg{text: text}
	}
	return clipboardMsg{}
}

func normalizePastedText(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || r >= 0x20 {
			return r
		}
		return -1
	}, text)
	return strings.TrimRight(text, "\n")
}

// insertPastedText embeds a pasted-text attachment marker into the input at
// the cursor so it stays visually distinct from typed text.
func (m *Model) insertPastedText(text string) tea.Cmd {
	text = normalizePastedText(text)
	if strings.TrimSpace(text) == "" {
		return nil
	}
	m.insertAttachment(m.newTextAttachment(text))
	return nil
}

func (m *Model) newTextAttachment(text string) pendingAttachment {
	m.attachSeq++
	lines := strings.Count(text, "\n") + 1
	id := m.attachSeq
	return pendingAttachment{
		id:    id,
		kind:  "text",
		name:  fmt.Sprintf("Pasted text #%d", id),
		text:  text,
		lines: lines,
	}
}

// marker is the compact display label shown in the attachment bar and in the
// rendered conversation: [Pasted text #2 +5 lines] / [Image #1].
func (a pendingAttachment) marker() string {
	if a.kind == "image" {
		return fmt.Sprintf("[Image #%d]", a.id)
	}
	return fmt.Sprintf("[Pasted text #%d +%d lines]", a.id, a.lines)
}

// handleClipboardPaste consumes a Ctrl+V clipboard read: images become saved
// attachments, text is inserted inline or attached when multi-line/long.
func (m Model) handleClipboardPaste(msg clipboardMsg) (tea.Model, tea.Cmd) {
	if len(msg.image) > 0 {
		m.attachSeq++
		id := m.attachSeq
		path, err := m.savePastedImage(msg.image, msg.ext, id)
		if err != nil {
			m.appendLine(session.Line{Type: "error", Content: "粘贴图片失败: " + err.Error()})
			return m, nil
		}
		m.insertAttachment(pendingAttachment{
			id:        id,
			kind:      "image",
			name:      fmt.Sprintf("Image #%d", id),
			path:      path,
			mediaType: msg.mediaType,
		})
		return m, nil
	}
	if msg.text != "" {
		return m, m.insertPastedText(msg.text)
	}
	m.appendLine(session.Line{Type: "system", Content: "剪贴板为空（Ctrl+V 支持图片或文本）"})
	return m, nil
}

// savePastedImage writes clipboard image bytes under <workspace>/.tinycode/attachments
// and returns the absolute path.
func (m *Model) savePastedImage(data []byte, ext string, id int) (string, error) {
	workspace := m.state.Workspace
	if workspace == "" {
		workspace, _ = os.Getwd()
	}
	dir := filepath.Join(workspace, ".tinycode", "attachments")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
	default:
		ext = ".png"
	}
	name := fmt.Sprintf("paste-%s-%d%s", time.Now().Format("20060102-150405"), id, ext)
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", err
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	return path, nil
}

// --- clipboard readers (macOS / Linux / Windows) ---

func readClipboardImage() ([]byte, string, string, bool) {
	switch runtime.GOOS {
	case "darwin":
		return readMacClipboardImage()
	case "linux":
		return readLinuxClipboardImage()
	}
	return nil, "", "", false
}

func readMacClipboardImage() ([]byte, string, string, bool) {
	tmp := filepath.Join(os.TempDir(), fmt.Sprintf("tinycode-clip-%d", time.Now().UnixNano()))
	pngPath := tmp + ".png"
	tiffPath := tmp + ".tiff"
	defer os.Remove(pngPath)
	defer os.Remove(tiffPath)

	if runAppleScriptClipboard("PNGf", pngPath) {
		if data, err := os.ReadFile(pngPath); err == nil && len(data) > 0 {
			return data, "image/png", ".png", true
		}
	}
	if runAppleScriptClipboard("TIFF", tiffPath) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := exec.CommandContext(ctx, "sips", "-s", "format", "png", tiffPath, "--out", pngPath).Run(); err == nil {
			if data, err := os.ReadFile(pngPath); err == nil && len(data) > 0 {
				return data, "image/png", ".png", true
			}
		}
	}
	return nil, "", "", false
}

func runAppleScriptClipboard(class, outPath string) bool {
	script := fmt.Sprintf(`on run argv
set outPath to item 1 of argv
try
  set d to (the clipboard as «class %s»)
on error
  return "no"
end try
set f to (open for access (POSIX file outPath) with write permission)
set eof f to 0
write d to f
close access f
return "ok"
end run`, class)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "osascript", "-e", script, outPath).Output()
	return err == nil && strings.TrimSpace(string(out)) == "ok"
}

func readLinuxClipboardImage() ([]byte, string, string, bool) {
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		types, err := exec.CommandContext(ctx, "wl-paste", "--list-types").Output()
		cancel()
		if err == nil {
			for _, pair := range []struct{ mime, ext string }{{"image/png", ".png"}, {"image/jpeg", ".jpg"}} {
				if !strings.Contains(string(types), pair.mime) {
					continue
				}
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				data, err := exec.CommandContext(ctx, "wl-paste", "--type", pair.mime).Output()
				cancel()
				if err == nil && len(data) > 0 {
					return data, pair.mime, pair.ext, true
				}
			}
		}
	}
	for _, pair := range []struct{ mime, ext string }{{"image/png", ".png"}, {"image/jpeg", ".jpg"}} {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		data, err := exec.CommandContext(ctx, "xclip", "-selection", "clipboard", "-t", pair.mime, "-out").Output()
		cancel()
		if err == nil && len(data) > 0 {
			return data, pair.mime, pair.ext, true
		}
	}
	return nil, "", "", false
}

func readClipboardText() (string, bool) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("pbpaste")
	case "windows":
		cmd = exec.Command("powershell", "-NoProfile", "-Command", "Get-Clipboard -Raw")
	default:
		if os.Getenv("WAYLAND_DISPLAY") != "" {
			cmd = exec.Command("wl-paste", "--no-newline")
		} else {
			cmd = exec.Command("xclip", "-selection", "clipboard", "-out")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, cmd.Path, cmd.Args[1:]...).Output()
	if err != nil {
		return "", false
	}
	return string(out), true
}
