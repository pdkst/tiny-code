package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
)

// toolCard renders one tool execution in zcode style: a single borderless
// header row when collapsed (results hidden until clicked), and the header
// plus a bordered content box when expanded:
//
//	⚡ run_shell git status ········· ✓ 1.2s ▸ 12 lines
//	╭──────────────────────────────────────────────╮
//	│ $ git status                                  │
//	│ ⎿ M README.md …                               │
//	╰──────────────────────────────────────────────╯
//
// The first row (header) is the clickable expand/collapse target, so callers
// registering mouse targets should map the card's first row.
type toolCard struct {
	Name     string
	Input    string
	Output   string
	Duration string
	Failed   bool
	Expanded bool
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

func (c toolCard) View() string {
	header := c.headerRow(max(20, c.Width))
	if !c.Expanded {
		return header
	}
	body := c.bodyLines(max(20, c.Width-6))
	borderColor := cardBorderOK
	if c.Failed {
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

// headerRow builds the always-visible borderless first row: icon name(summary)
// ······ status duration chevron/line-hint.
func (c toolCard) headerRow(width int) string {
	nameStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("15"))
	if c.Failed {
		nameStyle = nameStyle.Foreground(lipgloss.Color("9"))
	}
	left := nameStyle.Render(fmt.Sprintf("%s %s", toolIcon(c.Name), c.Name))
	if summary := toolInputSummary(c.Name, c.Input); summary != "" {
		left += " " + lipgloss.NewStyle().Foreground(lipgloss.Color("7")).Render(truncateToWidth(summary, max(10, width/2)))
	}
	right := ""
	if output := strings.TrimRight(c.Output, "\n"); output != "" {
		chevron := "▾"
		if !c.Expanded {
			chevron = "▸ " + fmt.Sprintf("%d lines", len(strings.Split(output, "\n")))
		}
		right = lipgloss.NewStyle().Foreground(lipgloss.Color("8")).Render(chevron)
		right += " "
	}
	status := "✓"
	statusStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	if c.Failed {
		status = "✕"
		statusStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("9"))
	}
	right += statusStyle.Render(status)
	if d := shortDuration(c.Duration); d != "" {
		right += " " + lipgloss.NewStyle().Foreground(lipgloss.Color("8")).Render(d)
	}
	return lipgloss.NewStyle().MaxWidth(c.Width).Render(joinHeaderRow(left, right, width))
}

// bodyLines builds the lines shown inside the expanded bordered box.
func (c toolCard) bodyLines(inner int) []string {
	bodyStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("7"))
	if c.Failed {
		bodyStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("9"))
	}
	var body []string
	if summary := toolInputSummary(c.Name, c.Input); summary != "" && toolEchoesInput(c.Name) {
		body = append(body, lipgloss.NewStyle().Foreground(lipgloss.Color("8")).PaddingLeft(2).
			Render("$ "+truncateToWidth(summary, inner-4)))
	}
	output := strings.TrimRight(c.Output, "\n")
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
	dots := lipgloss.NewStyle().Foreground(lipgloss.Color("8")).Render(strings.Repeat("·", fill))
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

	added, deleted := diffStats(c.Diff)
	pathStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("15"))
	left := pathStyle.Render("✎ " + c.Path)
	right := lipgloss.NewStyle().Foreground(lipgloss.Color("8")).Render("▾")
	if !c.Expanded {
		right = lipgloss.NewStyle().Foreground(lipgloss.Color("8")).Render("▸ " + fmt.Sprintf("+%d −%d", added, deleted))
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
