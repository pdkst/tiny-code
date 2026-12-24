package uikit

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// diff 渲染：统一的 +/- 行配色与 ± 统计，工具卡、文件卡、变更卡共用。

const (
	statAddedColor   = lipgloss.Color("154") // 黄绿：新增
	statDeletedColor = lipgloss.Color("9")   // 红：删除
	diffAddBg        = lipgloss.Color("22")
	diffDelBg        = lipgloss.Color("52")
)

// DiffLine 给一行 diff 上色：- 开头暗红底、+ 开头暗绿底、其余走 baseStyle。
func DiffLine(line string, baseStyle lipgloss.Style) string {
	switch {
	case strings.HasPrefix(line, "-"):
		return lipgloss.NewStyle().Foreground(statDeletedColor).Background(diffDelBg).Render(line)
	case strings.HasPrefix(line, "+"):
		return lipgloss.NewStyle().Foreground(statAddedColor).Background(diffAddBg).Render(line)
	}
	return baseStyle.Render(line)
}

// DiffStat 统计 diff 的增删行数（跳过 +++/--- 文件头）。
func DiffStat(diff string) (added, deleted int) {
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

// StatBadge 渲染「+N −M」彩色增删徽章（git 风格）。
func StatBadge(added, deleted int) string {
	return lipgloss.NewStyle().Foreground(statAddedColor).Render(fmt.Sprintf("+%d", added)) +
		" " + lipgloss.NewStyle().Foreground(statDeletedColor).Render(fmt.Sprintf("−%d", deleted))
}

// StatBar 渲染按增删比例分段的方块条（git --stat 风格）：width 格在绿/红
// 间按比例分配，至少给非零侧留 1 格。
func StatBar(width int, added, deleted int) string {
	if width <= 0 {
		return ""
	}
	if added+deleted == 0 {
		return lipgloss.NewStyle().Foreground(Default.Faint).Render(strings.Repeat("░", width))
	}
	green := width * added / (added + deleted)
	if added > 0 && green == 0 {
		green = 1
	}
	if green > width {
		green = width
	}
	red := width - green
	if deleted > 0 && red == 0 {
		green--
		red = 1
	}
	return lipgloss.NewStyle().Foreground(statAddedColor).Render(strings.Repeat("█", green)) +
		lipgloss.NewStyle().Foreground(statDeletedColor).Render(strings.Repeat("█", red))
}
