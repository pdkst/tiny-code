package uikit

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// StartupTip 是启动页里的一条快捷键提示：键位高亮、说明暗色。
type StartupTip struct {
	Key  string
	Desc string
}

// StartupSection 是启动页面板里的一个提示分组；Title 为空时只渲染提示行。
type StartupSection struct {
	Title string
	Tips  []StartupTip
}

// StartupPage 渲染新窗口的启动页：渐变字标 + 标语/版本 + 身份信息条 +
// 圆角「快速开始」提示面板 + 底部引导语。所有内容在 Width 内水平居中；
// 设置 Height 时整页在视口高度内垂直居中。纯展示组件，不参与点击。
type StartupPage struct {
	Logo       []string // 块状字标（无样式纯文本，逐行渐变着色）
	Tagline    string   // 一句话标语（标题下）
	Version    string   // 版本号（缀在标语后）
	Meta       []string // 身份信息条（人设/模型/模式/工作区），用 · 连接
	PanelTitle string   // 提示面板标题（空则不画面板）
	Sections   []StartupSection
	Footer     string // 底部引导语
	Width      int
	Height     int
	Stops      []lipgloss.Color
}

// View 渲染启动页（纯函数，输出行数不超过 Height，宽度不超过 Width）。
func (p StartupPage) View() string {
	w := max(20, p.Width)
	if w <= 0 {
		w = 80
	}
	stops := p.Stops
	if len(stops) == 0 {
		stops = GradientTitle
	}
	center := func(s string) string {
		s = Truncate(s, w)
		pad := max(0, (w-Width(s))/2)
		return strings.Repeat(" ", pad) + s
	}

	var lines []string
	for _, l := range p.Logo {
		if l == "" {
			lines = append(lines, "")
			continue
		}
		lines = append(lines, center(Gradient(l, stops)))
	}
	if p.Tagline != "" || p.Version != "" {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		line := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("15")).Render(p.Tagline)
		if p.Version != "" {
			line += lipgloss.NewStyle().Foreground(Default.Faint).Render(" " + p.Version)
		}
		lines = append(lines, center(line))
	}
	if len(p.Meta) > 0 {
		parts := make([]string, 0, len(p.Meta))
		for _, m := range p.Meta {
			parts = append(parts, lipgloss.NewStyle().Foreground(lipgloss.Color("250")).Render(m))
		}
		sep := lipgloss.NewStyle().Foreground(Default.Faint).Render(" · ")
		lines = append(lines, center(strings.Join(parts, sep)))
	}
	if panel := p.renderPanel(w); panel != "" {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		for _, pl := range strings.Split(panel, "\n") {
			lines = append(lines, center(pl))
		}
	}
	if p.Footer != "" {
		lines = append(lines, "", center(Hint(p.Footer)))
	}

	// 垂直居中：为 renderConversation 追加的空行预留 1 行余量。
	if p.Height > 0 && len(lines) < p.Height {
		top := max(0, (p.Height-1-len(lines))/2)
		if top > 0 {
			pad := make([]string, top)
			lines = append(pad, lines...)
		}
	}
	return strings.Join(lines, "\n")
}

// renderPanel 画圆角提示面板（标题嵌在上边框），过窄时退化为单列。
func (p StartupPage) renderPanel(w int) string {
	if len(p.Sections) == 0 {
		return ""
	}
	borderColor := lipgloss.Color("62")
	panelW := min(w, 72)
	inner := max(16, panelW-4) // 左右边框 + 左右各 1 空格内边距
	cols := 1
	if inner >= 48 {
		cols = 2
	}
	cellW := (inner - 3) / cols
	if cols == 1 {
		cellW = inner
	}

	// 逐组构造提示行：按列对齐键位宽度，说明紧随其后。
	var body []string
	for si, sec := range p.Sections {
		if sec.Title != "" {
			if si > 0 {
				body = append(body, "")
			}
			body = append(body, lipgloss.NewStyle().Bold(true).Foreground(Default.Accent).Render("◆ "+sec.Title))
		}
		rows := (len(sec.Tips) + cols - 1) / cols
		colKeyW := make([]int, cols)
		for i, tip := range sec.Tips {
			c := i % cols
			colKeyW[c] = max(colKeyW[c], Width(tip.Key))
		}
		for r := 0; r < rows; r++ {
			var row strings.Builder
			for c := 0; c < cols; c++ {
				idx := r*cols + c
				cell := ""
				if idx < len(sec.Tips) {
					tip := sec.Tips[idx]
					key := lipgloss.NewStyle().Foreground(Default.Accent).Render(tip.Key)
					pad := colKeyW[c] - Width(tip.Key)
					if pad < 0 {
						pad = 0
					}
					desc := lipgloss.NewStyle().Foreground(lipgloss.Color("250")).Render(tip.Desc)
					cell = key + strings.Repeat(" ", pad+2) + desc
					cell = Truncate(cell, cellW)
				}
				row.WriteString(cell)
				if gap := cellW - Width(cell); gap > 0 {
					row.WriteString(strings.Repeat(" ", gap))
				}
				if c < cols-1 {
					row.WriteString("   ")
				}
			}
			body = append(body, strings.TrimRight(row.String(), " "))
		}
	}

	// 上边框嵌入标题。
	title := p.PanelTitle
	if title == "" {
		title = "快速开始"
	}
	titleStyled := lipgloss.NewStyle().Bold(true).Foreground(Default.Accent).Render(" " + title + " ")
	rest := panelW - 3 - Width(titleStyled) // 减去 ╭ ╮ 与左侧一横线
	if rest < 0 {
		rest = 0
	}
	border := lipgloss.NewStyle().Foreground(borderColor)
	out := []string{
		border.Render("╭─") + titleStyled + border.Render(strings.Repeat("─", rest)+"╮"),
	}
	for _, l := range body {
		l = Truncate(l, inner)
		gap := inner - Width(l)
		if gap < 0 {
			gap = 0
		}
		out = append(out, border.Render("│")+" "+l+strings.Repeat(" ", gap)+" "+border.Render("│"))
	}
	out = append(out, border.Render("╰"+strings.Repeat("─", panelW-2)+"╯"))
	return strings.Join(out, "\n")
}
