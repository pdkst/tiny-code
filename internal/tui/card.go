package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"litecode/pkg/uikit"
)

// 工具卡/文件卡的 TUI 适配层：会话行在这里翻译成 uikit 的通用组件入参
// （图标/动词/配色/摘要/状态/动画帧），渲染、布局与动画都由 pkg/uikit
// 完成。域内约定（工具→图标/动词/配色、输入→摘要）经注册表沿用旧默认。

// toolCard 是一次工具执行在会话流里的卡片，字段对应会话持久化结构。
type toolCard struct {
	Name     string
	Input    string
	Output   string
	Duration string
	Failed   bool
	Expanded bool
	// Running marks a sub_agent dispatch whose run is still streaming: the
	// header shows a live spinner status with Elapsed instead of the final ✓.
	Running bool
	// Elapsed is the running run's live duration (ticked by renderTick).
	Elapsed time.Duration
	// Replay marks a sub_agent run whose replay pane opens on click.
	Replay bool
	// FileView marks a read/write/edit card: the header shows the filename
	// plus a line count or +/- diffstat, the filename zone opens the floating
	// file viewer, and clicking the rest of the card expands/collapses the
	// output in place like any other tool.
	FileView bool
	// Frame 驱动运行中卡片的 spinner/呼吸色动画（来自 renderTick 计数）。
	Frame int
	Width int
}

// ui 把会话行翻译为 uikit.ToolCard（View 与 SplitWidth 共用一份入参）。
func (c toolCard) ui() uikit.ToolCard {
	meta := uikit.ToolMetaFor(c.Name)
	state := uikit.StateOK
	switch {
	case c.Running:
		state = uikit.StateRunning
	case c.Failed:
		state = uikit.StateFailed
	}
	hint := ""
	if c.Running {
		hint = "⤢ 实时"
	} else if c.Replay {
		hint = "⤢ 回放"
	}
	duration := uikit.ShortDuration(c.Duration)
	if c.Running {
		duration = uikit.ShortDuration(c.Elapsed.Round(time.Second).String())
	}
	summary := toolInputSummary(c.Name, c.Input)
	echo := ""
	if c.Name == "run_shell" && summary != "" {
		echo = summary
	}
	return uikit.ToolCard{
		Icon:     meta.Icon,
		Verb:     meta.Verb,
		Color:    meta.Color,
		Summary:  summary,
		Echo:     echo,
		Output:   c.Output,
		Duration: duration,
		State:    state,
		Frame:    c.Frame,
		Expanded: c.Expanded,
		Hint:     hint,
		Stats:    c.stats(),
		Boxed:    c.Name == "sub_agent",
		Width:    c.Width,
	}
}

// View 渲染整卡。
func (c toolCard) View() string { return c.ui().View() }

// headerSplitWidth reports the display width of the header's filename zone.
// For file tool cards this zone is the floating-viewer click target; the rest
// of the row toggles inline expansion. -1 for cards without a split.
func (c toolCard) headerSplitWidth() int {
	if !c.FileView {
		return -1
	}
	return c.ui().SplitWidth()
}

// stats 是折叠头部右缘的统计（文件卡专属）：读取显示行数、写入/编辑显示
// ±diffstat；其余工具交给 uikit 的行数提示。
func (c toolCard) stats() string {
	if !c.FileView {
		return ""
	}
	return fileToolStats(c.Name, c.Output)
}

// fileCard 渲染一个待写入文件更新：确认浮层（展开）与历史记录（折叠，
// 点击展开）共用。委托给 uikit.FileCard。
type fileCard struct {
	Path     string
	Diff     string
	Width    int
	Expanded bool
}

func (c fileCard) View() string {
	return uikit.FileCard{Path: c.Path, Diff: c.Diff, Width: c.Width, Expanded: c.Expanded}.View()
}

// --- 域内展示辅助（构建在 uikit 原语上） ---

// fileToolStats builds the compact header tail for file tool cards: read_file
// shows how many lines came back, write/edit show a colored +/- diffstat of
// the preview diff.
func fileToolStats(name, output string) string {
	if name == "read_file" {
		n := 0
		if output != "" {
			n = len(strings.Split(strings.TrimRight(output, "\n"), "\n"))
		}
		return fmt.Sprintf("%d 行", n)
	}
	added, deleted := uikit.DiffStat(output)
	return uikit.StatBadge(added, deleted)
}

// pendingPathFromDiff recovers the changed file path from a unified diff
// header ("+++ b/path" / "+++ path"); falls back to the whole diff's first
// "+++" line or "file".
func pendingPathFromDiff(diff string) string {
	for _, l := range strings.Split(diff, "\n") {
		if strings.HasPrefix(l, "+++") {
			path := strings.TrimSpace(strings.TrimPrefix(l, "+++"))
			path = strings.TrimPrefix(path, "b/")
			path = strings.TrimPrefix(path, "a/")
			if path != "" {
				return path
			}
		}
	}
	return "file"
}

// toolInputSummary extracts a concise display string from tool name + input.
// 委托给 uikit 的工具摘要注册表（截断 CJK 安全、未知形状确定性提取）。
func toolInputSummary(name, input string) string {
	return uikit.ToolSummary(name, input)
}

// isFileTool reports whether name is one of the file-content tools whose
// cards render compact (filename + stats) and open the floating file viewer.
func isFileTool(name string) bool { return uikit.IsFileTool(name) }

// --- 兼容别名：其余 TUI 文件经这些入口使用 uikit 文本原语 ---

// truncateToWidth shortens s (ANSI-free) so its display width fits maxWidth,
// appending an ellipsis when cut.
func truncateToWidth(s string, maxWidth int) string { return uikit.Truncate(s, maxWidth) }

// truncateOutput keeps the first N lines and shows the remaining count.
func truncateOutput(output string, maxLines int) string { return uikit.TruncateLines(output, maxLines) }

// renderDiffLine renders a diff line with colored backgrounds: lines starting
// with "-" get dark red background, "+" get dark green background, other lines
// use the base style.
func renderDiffLine(line string, baseStyle lipgloss.Style) string {
	return uikit.DiffLine(line, baseStyle)
}

// maxToolOutputLines 是工具卡展开正文的行数上限（uikit 默认值的域内别名，
// 既有测试与调用以此为准）。
const maxToolOutputLines = uikit.DefaultMaxLines
