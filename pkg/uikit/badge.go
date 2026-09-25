package uikit

import "github.com/charmbracelet/lipgloss"

// Pill 渲染胶囊徽章（状态栏活动态、关闭按钮等）：深色文字铺在彩底上，
// 左右各留 1 列内边距。
func Pill(text string, fg, bg lipgloss.Color) string {
	return lipgloss.NewStyle().Bold(true).Foreground(fg).Background(bg).Padding(0, 1).Render(text)
}

// Dot 渲染实心圆点标记（消息行前缀、状态指示）。
func Dot(color lipgloss.Color) string {
	return lipgloss.NewStyle().Foreground(color).Render("●")
}

// Mark 渲染加粗的角色标记符（❯ 用户、✦ assistant 之类）。
func Mark(glyph string, color lipgloss.Color) string {
	return lipgloss.NewStyle().Foreground(color).Bold(true).Render(glyph)
}

// Hint 渲染暗色操作提示（⤢ 回放 / ▸ 展开之类）。
func Hint(s string) string {
	return lipgloss.NewStyle().Foreground(Default.Faint).Render(s)
}

// KV 渲染一行「键 值」：键暗色、值正文色，给人眼一个清晰的阅读锚点。
func KV(key, value string) string {
	return Hint(key+" ") + lipgloss.NewStyle().Foreground(Default.Body).Render(value)
}
