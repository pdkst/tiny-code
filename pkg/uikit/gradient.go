package uikit

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// GradientTitle 是品牌标题默认渐变色带（紫→蓝，与 Accent/User 同族）。
var GradientTitle = []lipgloss.Color{"141", "135", "99", "80", "81"}

// Gradient 给无样式文本上逐字渐变：字符位置在 stops 色带间线性取色。
// 用于欢迎横幅标题等一次性视觉焦点；输入应为无 ANSI 样式的纯文本。
func Gradient(s string, stops []lipgloss.Color) string {
	if len(stops) == 0 {
		return s
	}
	runes := []rune(s)
	if len(runes) == 0 {
		return ""
	}
	if len(stops) == 1 {
		return lipgloss.NewStyle().Foreground(stops[0]).Render(s)
	}
	var b strings.Builder
	for i, r := range runes {
		t := float64(i) / float64(max(1, len(runes)-1))
		idx := int(t * float64(len(stops)-1))
		if idx >= len(stops) {
			idx = len(stops) - 1
		}
		b.WriteString(lipgloss.NewStyle().Foreground(stops[idx]).Render(string(r)))
	}
	return b.String()
}
