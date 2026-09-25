package uikit

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// SelectList 渲染一个「标题 + 候选行（> 游标）」的选择列表：模式/模型/
// 会话等浮层通用。current 匹配的项追加 (current) 标注并青色高亮，selected
// 项加 > 游标并以品牌色加粗。header 为空时不渲染标题行。
func SelectList(header string, items []string, current string, selected int) string {
	var lines []string
	if header != "" {
		lines = append(lines, lipgloss.NewStyle().Bold(true).Foreground(Default.Accent).Render(header))
	}
	for i, item := range items {
		line := lipgloss.NewStyle().Foreground(Default.Body).Render(item)
		if current != "" && item == current {
			line = lipgloss.NewStyle().Foreground(Default.User).Render(item + " (current)")
		}
		if i == selected {
			lines = append(lines, lipgloss.NewStyle().Bold(true).Foreground(Default.Accent).Render("> "+line))
			continue
		}
		lines = append(lines, "  "+line)
	}
	return lipgloss.NewStyle().Padding(1, 2).Render(strings.Join(lines, "\n"))
}

// MenuItem 是 Banner/清单里的一条快捷键提示：键位高亮、说明暗色。
type MenuItem struct {
	Key  string
	Desc string
}

// Item 渲染单条提示：「/help 命令」。
func (m MenuItem) Item() string {
	return lipgloss.NewStyle().Foreground(Default.Accent).Render(m.Key) +
		" " + lipgloss.NewStyle().Foreground(Default.Faint).Render(m.Desc)
}

// Banner 渲染空会话首屏的品牌横幅：渐变标题 + 副标题 + 快捷键提示行。
// 纯展示组件，不参与点击。
type Banner struct {
	Title    string     // 品牌名（渐变着色）
	Version  string     // 版本号（暗色缀在标题后）
	Subtitle string     // 人设/模型等信息行
	Items    []MenuItem // 快捷键提示（一行排开）
	Stops    []lipgloss.Color
}

func (b Banner) View() string {
	stops := b.Stops
	if len(stops) == 0 {
		stops = GradientTitle
	}
	title := Gradient(b.Title, stops)
	if b.Version != "" {
		title += lipgloss.NewStyle().Foreground(Default.Faint).Render(" " + b.Version)
	}
	lines := []string{title}
	if b.Subtitle != "" {
		lines = append(lines, lipgloss.NewStyle().Foreground(lipgloss.Color("250")).Render("  "+b.Subtitle))
	}
	if len(b.Items) > 0 {
		parts := make([]string, 0, len(b.Items))
		for _, it := range b.Items {
			parts = append(parts, it.Item())
		}
		lines = append(lines, lipgloss.NewStyle().Foreground(Default.Faint).Render("  "+strings.Join(parts, " · ")))
	}
	return strings.Join(lines, "\n")
}

// Segment 是状态栏上的一段带样式文本。
type Segment struct {
	Text string
	Fg   Color
	Bg   Color
	Bold bool
}

// Seg 渲染一个状态栏分段。
func Seg(s Segment) string {
	st := lipgloss.NewStyle().Foreground(s.Fg).Background(s.Bg)
	if s.Bold {
		st = st.Bold(true)
	}
	return st.Render(s.Text)
}

// StatusBar 组装单行状态栏：左右分段之间用底色空格补齐到 width；过窄时
// 丢右侧保左侧。
func StatusBar(left, right []Segment, width int, bg Color) string {
	var lb, rb strings.Builder
	for _, s := range left {
		if s.Bg == "" {
			s.Bg = bg
		}
		lb.WriteString(Seg(s))
	}
	for _, s := range right {
		if s.Bg == "" {
			s.Bg = bg
		}
		rb.WriteString(Seg(s))
	}
	l, r := lb.String(), rb.String()
	gap := width - Width(l) - Width(r)
	if gap < 1 {
		if Width(l)+Width(r) > width {
			r = "" // 终端太窄放不下两侧：丢右侧
		}
		gap = width - Width(l)
		if gap < 0 {
			return l
		}
	}
	return l + Seg(Segment{Text: strings.Repeat(" ", gap), Bg: bg}) + r
}
