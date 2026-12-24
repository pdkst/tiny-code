package tui

import (
	"fmt"
	"os"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"tinycode/internal/tools"
	"tinycode/pkg/types"
	"tinycode/pkg/uikit"
)

// 集中配色与高影响面的界面渲染（状态栏、模式色、欢迎横幅）。色值直接
// 别名 uikit.Default 调色板；主题调整优先改 uikit，这里只保留域到角色的
// 映射（模式色、欢迎横幅组装）。

var (
	cAccent = uikit.Default.Accent // 品牌紫：assistant 标记、提示、选中项
	cUser   = uikit.Default.User   // 用户消息青
	cBody   = uikit.Default.Body   // 工具输出正文
	cFaint  = uikit.Default.Faint  // 填充点、次级提示
	cSep    = uikit.Default.Sep    // 回合分隔线
	cOK     = uikit.Default.OK     // 成功 / 新增
	cErr    = uikit.Default.Err    // 失败 / 删除
	cWarn   = uikit.Default.Warn   // 运行中 / 写入模式
	cInfo   = uikit.Default.Info   // 计划模式 / 压缩中
	cBarBg  = uikit.Default.BarBg  // 状态栏底色
	cInk    = uikit.Default.Ink    // 彩色徽章上的深色文字
)

// modeColor 返回模式主色：状态栏徽章和输入框边框随 Shift+Tab 切换即时变色，
// 让当前权限模式一眼可辨。
func modeColor(mode string) lipgloss.Color {
	switch mode {
	case "write":
		return cWarn
	case "plan":
		return cInfo
	case "bypass":
		return cErr
	default: // read
		return cOK
	}
}

// statePill 渲染状态栏右侧的活动状态徽章（运行中/压缩中/已中断/出错）。
func statePill(state string) string {
	var bg lipgloss.Color
	var icon, label string
	switch state {
	case "running":
		bg, icon, label = cWarn, "⟳", "运行中"
	case "compacting":
		bg, icon, label = cInfo, "✂", "压缩中"
	case "interrupted":
		bg, icon, label = cErr, "⏸", "已中断"
	case "error":
		bg, icon, label = cErr, "✕", "出错"
	default:
		return ""
	}
	return uikit.Pill(icon+" "+label, cInk, bg)
}

// renderStatusBar 组装单行状态栏：左侧模式徽章 + 人设 + 模型，右侧鼠标提示 +
// 工作区 + 活动状态徽章。m.status 仍保留纯文本格式（slash 效果与测试依赖），
// 这里只负责视觉呈现（布局交由 uikit.StatusBar）。
func (m Model) renderStatusBar() string {
	left := []uikit.Segment{
		{Text: m.state.Mode, Fg: cInk, Bg: modeColor(m.state.Mode), Bold: true},
		{Text: " ✦ ", Fg: cAccent, Bold: true},
		{Text: m.cfg.Agent.Name, Fg: lipgloss.Color("15"), Bold: true},
		{Text: " · ", Fg: cFaint},
		{Text: m.state.Model, Fg: lipgloss.Color("250")},
	}
	var right []uikit.Segment
	if !m.mouseEnabled {
		right = append(right,
			uikit.Segment{Text: "mouse off · /mouse", Fg: cFaint},
			uikit.Segment{Text: " │ ", Fg: lipgloss.Color("244")})
	}
	if badge := todoBadge(m.todos); badge != "" {
		right = append(right,
			uikit.Segment{Text: badge},
			uikit.Segment{Text: " │ ", Fg: lipgloss.Color("244")})
	}
	right = append(right,
		uikit.Segment{Text: "⌂ ", Fg: cFaint},
		uikit.Segment{Text: shortenHome(m.state.Workspace), Fg: lipgloss.Color("117")})
	if p := statePill(m.statusState); p != "" {
		right = append(right, uikit.Segment{Text: " " + p})
	}
	return uikit.StatusBar(left, right, max(1, m.width), cBarBg)
}

// shortenHome 把工作区路径里的用户主目录缩写为 ~，状态栏更紧凑。
func shortenHome(path string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" && strings.HasPrefix(path, home) {
		return "~" + strings.TrimPrefix(path, home)
	}
	return path
}

// todoBadge 渲染状态栏的待办进度徽章（有任务清单时才显示）：计数 + 迷你
// 进度条，进行中黄色、全完成绿色、未开始灰色。
func todoBadge(store *tools.TodoStore) string {
	items := store.Items()
	if len(items) == 0 {
		return ""
	}
	done, active := 0, 0
	for _, it := range items {
		switch it.Status {
		case "completed":
			done++
		case "in_progress":
			active++
		}
	}
	color := cFaint
	switch {
	case active > 0:
		color = cWarn
	case done == len(items):
		color = cOK
	}
	text := lipgloss.NewStyle().Bold(true).Foreground(color).
		Render(fmt.Sprintf("☑ %d/%d", done, len(items)))
	bar := uikit.Bar(6, float64(done)/float64(len(items)), color, lipgloss.Color("8"))
	return text + " " + bar
}

// startupLogo 是启动页的块状字标：两行 30 列，逐行渐变着色。
var startupLogo = []string{
	"▀█▀ █ █▄ █ █▄█ █▀▀ █▀█ █▀▄ █▀▀",
	" █  █ █ ▀█  █  █▄▄ █▄█ █▄▀ ███",
}

// startupPage 是新窗口（空会话）时的启动页：渐变字标 + 标语/版本 + 身份
// 信息条 + 「快速开始」提示面板 + 底部引导语，在视口内水平/垂直居中。
// 只在会话为空且无流式内容时出现，随第一条消息滚出视野。
func startupPage(m *Model) string {
	w, h := m.viewport.Width, m.viewport.Height
	if w <= 0 {
		w = 80
	}
	return uikit.StartupPage{
		Logo:       startupLogo,
		Tagline:    "本地 AI 编码搭档",
		Version:    "v" + types.Version,
		Meta:       []string{"✦ " + m.cfg.Agent.Name, m.state.Model, m.state.Mode, "⌂ " + shortenHome(m.state.Workspace)},
		PanelTitle: "快速开始",
		Sections: []uikit.StartupSection{{
			Tips: []uikit.StartupTip{
				{Key: "/help", Desc: "查看全部命令"},
				{Key: "@路径", Desc: "引用文件"},
				{Key: "Shift+Tab", Desc: "切换权限模式"},
				{Key: "$技能", Desc: "引用技能"},
				{Key: "!命令", Desc: "执行 shell"},
				{Key: "Ctrl+T", Desc: "任务清单"},
				{Key: "/compact", Desc: "压缩上下文"},
				{Key: "/models", Desc: "切换模型"},
				{Key: "Esc", Desc: "中断 / 关闭"},
				{Key: "Ctrl+V", Desc: "粘贴图片 / 文本"},
			},
		}},
		Footer: "输入你的任务开始 · Enter 发送 · / 唤出命令 · @ 引用文件 · $ 引用技能",
		Width:  w,
		Height: h,
	}.View()
}
