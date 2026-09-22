package tui

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
)

// toolCard renders one tool execution in zcode style: a single borderless
// header row when collapsed (results hidden until clicked), and the header
// plus a bordered content box when expanded:
//
//	⚡ run_shell git status 1.2s ········· ✓ ▸ 12 lines
//	╭──────────────────────────────────────────────╮
//	│ $ git status                                  │
//	│ ⎿ M README.md …                               │
//	╰──────────────────────────────────────────────╯
//
// sub_agent cards additionally get a rounded frame around the header
// (运行中橙 / 失败红 / 完成紫) so delegated runs stand out from plain rows.
//
// The first row (header) is the clickable expand/collapse target, so callers
// registering mouse targets should map the card's first row.
// maxToolOutputLines caps the output shown inside an expanded tool card so a
// huge result (grep over a big tree, a noisy build) can't stall rendering.
// The collapsed header still counts the full output.
const maxToolOutputLines = 400

type toolCard struct {
	Name     string
	Input    string
	Output   string
	Duration string
	Failed   bool
	Expanded bool
	// Running marks a sub_agent dispatch whose run is still streaming: the
	// header shows a live ⟳ status with Elapsed instead of the final ✓.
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
	Width    int
}

var (
	cardBorderOK   = lipgloss.Color("61")  // blue-violet
	cardBorderFail = lipgloss.Color("161") // red
)

// toolIcon maps well-known tool names to single-width glyphs.
func toolIcon(name string) string {
	switch name {
	case "run_shell":
		return "⚡"
	case "write_file", "edit_file":
		return "✎"
	case "read_file":
		return "▤"
	case "grep":
		return "⌕"
	case "glob":
		return "*"
	case "list_files":
		return "⋯"
	case "sub_agent":
		return "◈"
	case "mkdir", "move", "delete":
		return "✄"
	case "web_fetch":
		return "⌗"
	case "todo_write":
		return "☑"
	default:
		return "⚙"
	}
}

// isFileTool reports whether name is one of the file-content tools whose
// cards render compact (filename + stats) and open the floating file viewer.
func isFileTool(name string) bool {
	return name == "read_file" || name == "write_file" || name == "edit_file"
}

// toolVerb maps well-known tool names to short zcode-style verbs for the
// card header; unknown tools (MCP, skills) keep their raw name so the
// identifier stays visible.
func toolVerb(name string) string {
	switch name {
	case "run_shell":
		return "终端"
	case "read_file":
		return "读取"
	case "write_file":
		return "写入"
	case "edit_file":
		return "编辑"
	case "grep":
		return "搜索"
	case "glob":
		return "通配"
	case "list_files":
		return "列目录"
	case "mkdir":
		return "建目录"
	case "move":
		return "移动"
	case "delete":
		return "删除"
	case "web_fetch":
		return "网页"
	case "todo_write":
		return "待办"
	case "sub_agent":
		return "子任务"
	case "skill":
		return "技能"
	default:
		return name
	}
}

func (c toolCard) View() string {
	w := max(20, c.Width)
	header := c.headerRow(w)
	if border, boxed := c.subAgentBorder(); boxed {
		// 方框占 4 列（左右边框+内边距），头部行按内宽重排，避免框内换行。
		header = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(border).
			PaddingLeft(1).PaddingRight(1).
			MaxWidth(c.Width).
			Render(c.headerRow(max(20, w-4)))
	}
	if !c.Expanded {
		return header
	}
	body := c.bodyLines(max(20, c.Width-6))
	borderColor := cardBorderOK
	if border, boxed := c.subAgentBorder(); boxed {
		borderColor = border
	} else if c.Failed {
		borderColor = cardBorderFail
	}
	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(borderColor).
		PaddingLeft(1).PaddingRight(1).
		MaxWidth(c.Width).
		Render(strings.Join(body, "\n"))
	return header + "\n" + box
}

// subAgentBorder returns the frame color for a sub_agent card's header box:
// running glows orange, failed red, finished purple. boxed is false for every
// other tool, whose cards stay borderless when collapsed.
func (c toolCard) subAgentBorder() (lipgloss.Color, bool) {
	if c.Name != "sub_agent" {
		return "", false
	}
	switch {
	case c.Running:
		return cWarn, true
	case c.Failed:
		return cardBorderFail, true
	default:
		return cAccent, true
	}
}

// leftRegion builds the icon + verb + input-summary prefix of the header row.
// 图标+动词整块按工具类别着色（保持相邻，文件名点击区宽度按整块计算）。
func (c toolCard) leftRegion() string {
	color := toolColor(c.Name)
	if c.Failed {
		color = cErr
	}
	nameStyle := lipgloss.NewStyle().Bold(true).Foreground(color)
	left := nameStyle.Render(fmt.Sprintf("%s %s", toolIcon(c.Name), toolVerb(c.Name)))
	if summary := toolInputSummary(c.Name, c.Input); summary != "" {
		left += " " + lipgloss.NewStyle().Foreground(cBody).Render(truncateToWidth(summary, max(10, c.Width/2)))
	}
	return left
}

// headerSplitWidth reports the display width of the header's filename zone.
// For file tool cards this zone is the floating-viewer click target; the rest
// of the row toggles inline expansion. -1 for cards without a split.
func (c toolCard) headerSplitWidth() int {
	if !c.FileView {
		return -1
	}
	return lipgloss.Width(c.leftRegion())
}

// headerRow builds the always-visible borderless first row: icon name(summary)
// duration ······ status chevron/line-hint. 执行时长跟在左侧摘要（消息）末尾，
// 右对齐区只留状态与展开提示。
func (c toolCard) headerRow(width int) string {
	left := c.leftRegion()
	if d := c.durationLabel(); d != "" {
		left += " " + lipgloss.NewStyle().Foreground(lipgloss.Color("8")).Render(d)
	}
	right := ""
	if c.Running {
		// Live dispatch: a hint marks the clickable live pane (elapsed sits
		// next to the summary on the left).
		right = lipgloss.NewStyle().Foreground(lipgloss.Color("214")).Render("⟳ 运行中") + " " +
			lipgloss.NewStyle().Foreground(lipgloss.Color("8")).Render("⤢ 实时") + " "
	} else if c.FileView {
		if c.Expanded {
			right = styleHint.Render("▾") + " "
		} else {
			right = styleHint.Render("▸ "+fileToolStats(c.Name, c.Output)) + " "
		}
	} else if output := strings.TrimRight(c.Output, "\n"); output != "" {
		chevron := "▾"
		if !c.Expanded {
			chevron = "▸ " + fmt.Sprintf("%d 行", len(strings.Split(output, "\n")))
		}
		right = lipgloss.NewStyle().Foreground(lipgloss.Color("8")).Render(chevron)
		right += " "
	}
	status := "✓"
	statusStyle := lipgloss.NewStyle().Foreground(cOK).Bold(true)
	if c.Failed {
		status = "✕"
		statusStyle = lipgloss.NewStyle().Foreground(cErr).Bold(true)
	}
	if !c.Running {
		right += statusStyle.Render(status)
	}
	if c.Replay && !c.Running {
		right += " " + lipgloss.NewStyle().Foreground(lipgloss.Color("8")).Render("⤢ 回放")
	}
	return lipgloss.NewStyle().MaxWidth(c.Width).Render(joinHeaderRow(left, right, width))
}

// durationLabel is the execution time shown in the header: the live elapsed
// while a sub-agent run is streaming, the persisted Duration once finished;
// empty when unknown.
func (c toolCard) durationLabel() string {
	if c.Running {
		if c.Elapsed > 0 {
			return shortDuration(c.Elapsed.Round(time.Second).String())
		}
		return ""
	}
	return shortDuration(c.Duration)
}

// bodyLines builds the lines shown inside the expanded bordered box.
func (c toolCard) bodyLines(inner int) []string {
	bodyStyle := lipgloss.NewStyle().Foreground(cBody)
	if c.Failed {
		bodyStyle = lipgloss.NewStyle().Foreground(cErr)
	}
	var body []string
	if summary := toolInputSummary(c.Name, c.Input); summary != "" && toolEchoesInput(c.Name) {
		body = append(body, lipgloss.NewStyle().Foreground(lipgloss.Color("8")).PaddingLeft(2).
			Render("$ "+truncateToWidth(summary, inner-4)))
	}
	output := truncateOutput(strings.TrimRight(c.Output, "\n"), maxToolOutputLines)
	if output != "" {
		for j, ol := range strings.Split(output, "\n") {
			rendered := renderDiffLine(truncateToWidth(ol, inner-6), bodyStyle)
			if j == 0 {
				body = append(body, "  ⎿ "+rendered)
			} else {
				body = append(body, "    "+rendered)
			}
		}
	}
	return body
}

// joinHeaderRow places left and right on one row padded by dim dots, both
// clamped so the row never exceeds width cells.
func joinHeaderRow(left, right string, width int) string {
	lw := lipgloss.Width(left)
	rw := lipgloss.Width(right)
	fill := width - lw - rw - 2
	if fill < 1 {
		// Not enough room: drop the fill and clamp the left side.
		if lw+rw > width {
			left = truncateToWidth(left, max(4, width-rw-1))
		}
		return left + " " + right
	}
	dots := lipgloss.NewStyle().Foreground(cFaint).Render(strings.Repeat("·", fill))
	return left + " " + dots + " " + right
}

// toolEchoesInput reports whether the card should echo the tool input as a
// "$ command" line (only shell-style inputs benefit from it).
func toolEchoesInput(name string) bool { return name == "run_shell" }

// shortDuration compacts a Duration.String() value ("1.52s" -> "1.5s",
// "2m30s" stays). Empty/unparseable input yields "".
func shortDuration(s string) string {
	if s == "" {
		return ""
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return ""
	}
	switch {
	case d < time.Second:
		return d.Truncate(time.Millisecond).String()
	case d < time.Minute:
		return d.Truncate(100 * time.Millisecond).String()
	default:
		return d.Truncate(time.Second).String()
	}
}

// truncateToWidth shortens s (ANSI-free) so its display width fits maxWidth,
// appending an ellipsis when cut.
func truncateToWidth(s string, maxWidth int) string {
	if maxWidth <= 0 || lipgloss.Width(s) <= maxWidth {
		return s
	}
	runes := []rune(s)
	cut := 0
	w := 0
	for i, r := range runes {
		rw := lipgloss.Width(string(r))
		if w+rw > maxWidth-1 {
			cut = i
			break
		}
		w += rw
		cut = i + 1
	}
	return string(runes[:cut]) + "…"
}

// fileCard renders a pending file update: a borderless header row with the
// path and +/- stats (collapsed), and a bordered diff box when expanded. Used
// both in the confirmation overlay (expanded) and in the conversation history
// (collapsed, click to expand).
type fileCard struct {
	Path     string
	Diff     string
	Width    int
	Expanded bool
}

func (c fileCard) View() string {
	inner := max(20, c.Width)

	pathStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("15"))
	left := pathStyle.Render("✎ " + c.Path)
	right := lipgloss.NewStyle().Foreground(lipgloss.Color("8")).Render("▾")
	if !c.Expanded {
		// 收起时展示彩色 ±diffstat，与工具卡的 fileToolStats 同一风格。
		right = lipgloss.NewStyle().Foreground(lipgloss.Color("8")).Render("▸ ") + fileToolStats("edit_file", c.Diff)
	}
	header := joinHeaderRow(left, right, inner)
	header = lipgloss.NewStyle().MaxWidth(c.Width).Render(header)
	if !c.Expanded {
		return header
	}

	base := lipgloss.NewStyle().Foreground(lipgloss.Color("7"))
	var body []string
	for _, dl := range strings.Split(strings.TrimRight(c.Diff, "\n"), "\n") {
		body = append(body, renderDiffLine(truncateToWidth(dl, inner-6), base))
	}
	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("61")).
		PaddingLeft(1).PaddingRight(1).
		MaxWidth(c.Width).
		Render(strings.Join(body, "\n"))
	return header + "\n" + box
}

// diffStats counts added (+, not +++) and deleted (-, not ---) diff lines.
func diffStats(diff string) (added, deleted int) {
	for _, l := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(l, "+++") || strings.HasPrefix(l, "---"):
			continue
		case strings.HasPrefix(l, "+"):
			added++
		case strings.HasPrefix(l, "-"):
			deleted++
		}
	}
	return added, deleted
}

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
	added, deleted := diffStats(output)
	addedPart := lipgloss.NewStyle().Foreground(lipgloss.Color("10")).Render(fmt.Sprintf("+%d", added))
	deletedPart := lipgloss.NewStyle().Foreground(lipgloss.Color("9")).Render(fmt.Sprintf("−%d", deleted))
	return addedPart + " " + deletedPart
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

// --- shared display helpers ---

// renderDiffLine renders a diff line with colored backgrounds: lines starting
// with "-" get dark red background, "+" get dark green background, other lines
// use the base style.
func renderDiffLine(line string, baseStyle lipgloss.Style) string {
	if strings.HasPrefix(line, "-") {
		return lipgloss.NewStyle().
			Foreground(lipgloss.Color("9")).
			Background(lipgloss.Color("52")).
			Render(line)
	}
	if strings.HasPrefix(line, "+") {
		return lipgloss.NewStyle().
			Foreground(lipgloss.Color("2")).
			Background(lipgloss.Color("22")).
			Render(line)
	}
	return baseStyle.Render(line)
}

// toolInputSummary extracts a concise display string from tool name + input.
// Truncation is display-width aware (CJK-safe) and the fallback for unknown
// input shapes is deterministic (sorted keys), so repaints produce identical
// content and the viewport's change detection stays effective.
func toolInputSummary(name, input string) string {
	if input == "" {
		return ""
	}
	var raw map[string]interface{}
	if err := json.Unmarshal([]byte(input), &raw); err == nil {
		switch name {
		case "run_shell":
			if cmd, ok := raw["command"].(string); ok {
				return truncateToWidth(cmd, 40)
			}
		case "read_file", "write_file", "edit_file", "list_files":
			if path, ok := raw["path"].(string); ok {
				return truncateToWidth(path, 40)
			}
		case "grep":
			pattern, _ := raw["pattern"].(string)
			glob, _ := raw["glob"].(string)
			if glob != "" {
				return truncateToWidth(fmt.Sprintf("%s in %s", pattern, glob), 40)
			}
			return truncateToWidth(pattern, 40)
		case "glob":
			if pattern, ok := raw["pattern"].(string); ok {
				return truncateToWidth(pattern, 40)
			}
		case "mkdir", "delete":
			if path, ok := raw["path"].(string); ok {
				return truncateToWidth(path, 40)
			}
		case "move":
			src, _ := raw["src"].(string)
			dst, _ := raw["dst"].(string)
			return truncateToWidth(src+" -> "+dst, 40)
		case "web_fetch":
			if url, ok := raw["url"].(string); ok {
				return truncateToWidth(url, 40)
			}
		case "todo_write":
			var items []interface{}
			if rawTodos, ok := raw["todos"].([]interface{}); ok {
				items = rawTodos
			}
			done, total := 0, len(items)
			for _, it := range items {
				if m, ok := it.(map[string]interface{}); ok && m["status"] == "completed" {
					done++
				}
			}
			return fmt.Sprintf("%d/%d done", done, total)
		case "sub_agent":
			task, _ := raw["task"].(string)
			if agentType, _ := raw["subagent_type"].(string); agentType != "" {
				return truncateToWidth(agentType+" · "+task, 34)
			}
			return truncateToWidth(task, 30)
		}
		// Unknown shape: summarize the first key in sorted order so repeated
		// renders are stable.
		keys := make([]string, 0, len(raw))
		for k := range raw {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			return truncateToWidth(k+"="+fmt.Sprintf("%v", raw[k]), 40)
		}
		return ""
	}
	switch name {
	case "run_shell":
		trimmed := strings.TrimSpace(input)
		if strings.HasPrefix(trimmed, "!") {
			return truncateToWidth(strings.TrimSpace(strings.TrimPrefix(trimmed, "!")), 40)
		}
		return truncateToWidth(trimmed, 40)
	case "read_file", "write_file", "edit_file", "grep":
		// Manual "@tool path|payload" invocations: show the part after the name.
		parts := strings.SplitN(strings.TrimSpace(input), " ", 2)
		if len(parts) >= 2 {
			return truncateToWidth(parts[1], 40)
		}
	}
	return truncateToWidth(input, 40)
}

// truncateOutput keeps the first N lines and shows the remaining count.
func truncateOutput(output string, maxLines int) string {
	lines := strings.Split(output, "\n")
	if len(lines) <= maxLines {
		return output
	}
	remaining := len(lines) - maxLines
	return strings.Join(lines[:maxLines], "\n") + fmt.Sprintf("\n  … 还有 %d 行", remaining)
}
