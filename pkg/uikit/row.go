package uikit

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// Leader 渲染「左摘要 ········· 右状态」的引导行：中缝用暗色填充点补齐到
// 指定宽度；两侧宽度以 ANSI 感知方式度量，任何一侧过长时优先截断左侧，
// 保证总宽不超过 width。这是工具卡/文件卡/汇总卡头部的通用骨架。
func Leader(left, right string, width int, fill lipgloss.Color) string {
	if width <= 0 {
		width = Width(left) + Width(right) + 2
	}
	lw, rw := Width(left), Width(right)
	gap := width - lw - rw - 2
	if gap < 1 {
		// 放不下：丢填充并截断左侧。
		if lw+rw > width {
			left = Truncate(left, max(4, width-rw-1))
		}
		return left + " " + right
	}
	dots := lipgloss.NewStyle().Foreground(fill).Render(strings.Repeat("·", gap))
	return left + " " + dots + " " + right
}
