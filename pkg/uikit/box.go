package uikit

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// Box 用圆角边框包住 content：width>0 时整块（含边框）占 width 列；
// width<=0 自适应内容宽度（用于贴内容的卡片盒，宽度由调用方在内容层
// 控制）。borderColor 为边框配色。
func Box(content string, width int, borderColor lipgloss.Color) string {
	st := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(borderColor).
		PaddingLeft(1).PaddingRight(1)
	if width > 0 {
		// lipgloss 的 Width 含内边距、不含边框：边框固定占 2 列。
		st = st.Width(max(8, width-2))
	}
	return st.Render(content)
}

// HeaderBar 渲染通栏头部条（悬浮窗标题栏）：底色铺满 width，左侧 title、
// 右侧 right；过宽时截断 title。
func HeaderBar(title, right string, width int, bg lipgloss.Color) string {
	if width <= 0 {
		width = Width(title) + Width(right) + 2
	}
	inner := max(8, width-2)
	title = Truncate(title, max(8, inner-Width(right)))
	if gap := inner - Width(title) - Width(right); gap > 0 {
		title += strings.Repeat(" ", gap) // 把 right 推到右缘
	}
	return lipgloss.NewStyle().
		Foreground(lipgloss.Color("15")).
		Background(bg).
		Padding(0, 1).
		Width(width).
		Render(title + right)
}
