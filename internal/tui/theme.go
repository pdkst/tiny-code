package tui

import (
	"fmt"
	"os"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"tiny-code/internal/tools"
	"tiny-code/pkg/types"
)

// 集中配色与高影响面的界面渲染（状态栏、模式色、工具图标色、欢迎横幅）。
// 256 色板，暗色终端下调校；改动颜色只动这里，不动各渲染文件的结构。

var (
	cAccent = lipgloss.Color("141") // 品牌紫：assistant 标记、提示、选中项
	cUser   = lipgloss.Color("81")  // 用户消息青
	cBody   = lipgloss.Color("246") // 工具输出正文
	cFaint  = lipgloss.Color("240") // 填充点、次级提示
	cSep    = lipgloss.Color("238") // 回合分隔线
	cOK     = lipgloss.Color("114") // 成功 / 新增
	cErr    = lipgloss.Color("203") // 失败 / 删除
	cWarn   = lipgloss.Color("214") // 运行中 / 写入模式
	cInfo   = lipgloss.Color("80")  // 计划模式 / 压缩中
	cBarBg  = lipgloss.Color("237") // 状态栏底色
	cInk    = lipgloss.Color("235") // 彩色徽章上的深色文字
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

// toolColor 按工具类别给卡片图标/动词着色：shell 黄、读青、写绿、搜索蓝、
// 子任务紫，未知工具中性灰。
func toolColor(name string) lipgloss.Color {
	switch name {
	case "run_shell":
		return lipgloss.Color("220")
	case "read_file":
		return cUser
	case "write_file", "edit_file", "mkdir":
		return cOK
	case "grep", "glob", "list_files":
		return lipgloss.Color("75")
	case "sub_agent", "skill":
		return cAccent
	case "web_fetch":
		return lipgloss.Color("173")
	case "todo_write":
		return cWarn
	case "move", "delete":
		return lipgloss.Color("179")
	default:
		return lipgloss.Color("245")
	}
}

// statePill 渲染状态栏右侧的活动状态徽章（运行中/压缩中/已中断/出错）。
func statePill(state string) string {
	bg, icon, label := cBarBg, "", state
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
	return lipgloss.NewStyle().Bold(true).Foreground(cInk).Background(bg).Padding(0, 1).
		Render(icon + " " + label)
}

// renderStatusBar 组装单行状态栏：左侧模式徽章 + 人设 + 模型，右侧鼠标提示 +
// 工作区 + 活动状态徽章。m.status 仍保留纯文本格式（slash 效果与测试依赖），
// 这里只负责视觉呈现。
func (m Model) renderStatusBar() string {
	w := max(1, m.width)
	seg := func(s string, fg lipgloss.Color, bold ...bool) string {
		st := lipgloss.NewStyle().Foreground(fg).Background(cBarBg)
		if len(bold) > 0 && bold[0] {
			st = st.Bold(true)
		}
		return st.Render(s)
	}
	pill := lipgloss.NewStyle().Bold(true).Foreground(cInk).
		Background(modeColor(m.state.Mode)).Padding(0, 1).Render(m.state.Mode)
	left := pill + seg(" ✦ ", cAccent, true) +
		seg(m.cfg.Agent.Name, lipgloss.Color("15"), true) +
		seg(" · ", cFaint) +
		seg(m.state.Model, lipgloss.Color("250"), false)

	var right string
	if !m.mouseEnabled {
		right += seg("mouse off · /mouse", cFaint) + seg(" │ ", lipgloss.Color("244"))
	}
	if badge := todoBadge(m.todos); badge != "" {
		right += badge + seg(" │ ", lipgloss.Color("244"))
	}
	right += seg("⌂ ", cFaint) + seg(shortenHome(m.state.Workspace), lipgloss.Color("117"))
	if p := statePill(m.statusState); p != "" {
		right += " " + p
	}

	gap := w - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		// 终端太窄放不下两侧：丢右侧，仅剩左侧时不再截断（终端自行裁剪）。
		right = ""
		gap = w - lipgloss.Width(left)
		if gap < 0 {
			return left
		}
	}
	return left + seg(strings.Repeat(" ", gap), cBarBg) + right
}

// shortenHome 把工作区路径里的用户主目录缩写为 ~，状态栏更紧凑。
func shortenHome(path string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" && strings.HasPrefix(path, home) {
		return "~" + strings.TrimPrefix(path, home)
	}
	return path
}

// todoBadge 渲染状态栏的待办进度徽章（有任务清单时才显示）。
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
	style := lipgloss.NewStyle().Bold(true)
	text := fmt.Sprintf("☑ %d/%d", done, len(items))
	switch {
	case active > 0:
		style = style.Foreground(cWarn)
	case done == len(items):
		style = style.Foreground(cOK)
	default:
		style = style.Foreground(cFaint)
	}
	return style.Render(text)
}

// welcomeBanner 是空会话时的首屏横幅：品牌 + 当前人设/模型 + 常用快捷键。
// 只在会话为空且无流式内容时出现在顶部，随第一条消息一起滚出视野。
func welcomeBanner(agent, model string) string {
	title := lipgloss.NewStyle().Bold(true).Foreground(cAccent).Render("✦ tiny-code") +
		lipgloss.NewStyle().Foreground(cFaint).Render(" v"+types.Version)
	info := lipgloss.NewStyle().Foreground(lipgloss.Color("250")).
		Render("  " + agent + " · " + model)
	tips := lipgloss.NewStyle().Foreground(lipgloss.Color("244")).
		Render("  /help 命令 · Shift+Tab 模式 · @ 引用文件 · ! shell")
	return title + "\n" + info + "\n" + tips
}
