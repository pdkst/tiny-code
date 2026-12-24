package uikit

import (
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
)

// DefaultMaxThinkingLines 是展开态思考正文的默认行数上限，避免超长推理
// 文本占满视口或拖慢重绘。调用方可在 ThinkingBlock.MaxLines 覆盖。
const DefaultMaxThinkingLines = 400

// 会话流统一对齐网格：所有行图标落在第 2 列（0-based，即前置两个空格），
// 所有正文（用户消息、思考正文、assistant 结论、工具摘要、系统提示）从
// 第 4 列开始。各组件共享同一缩进，宿主不应再额外加前缀，否则图标与正文
// 会错位。
const (
	SessionIndent       = "  "
	SessionContentStart = 4
)

// UserMessage 渲染一条用户消息：缩进 2 列后左侧 ❯ 标记 + 右侧带底色的
// 正文块，标记与正文上下各留白一行且共用同一底色，整体最多铺满 Width。
type UserMessage struct {
	Text  string
	Width int
}

// View 渲染用户消息块。标记列按正文行数补齐高度，保证多行消息的每一行
// 从第 2 列到右边缘都铺满同一底色、正文都从第 4 列开始。
func (m UserMessage) View() string {
	lines := strings.Split(m.Text, "\n")
	markerRows := make([]string, 0, len(lines)+2)
	markerRows = append(markerRows, "  ")
	for i := range lines {
		if i == 0 {
			markerRows = append(markerRows, "❯ ")
		} else {
			markerRows = append(markerRows, "  ")
		}
	}
	markerRows = append(markerRows, "  ")
	markerStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(Default.User).
		Background(Default.UserBg)
	bodyStyle := lipgloss.NewStyle().
		Foreground(Default.UserText).
		Background(Default.UserBg).
		Padding(1, 0).
		Width(max(20, m.Width-4))
	return prefixLines(lipgloss.JoinHorizontal(lipgloss.Top,
		markerStyle.Render(strings.Join(markerRows, "\n")),
		bodyStyle.Render(m.Text),
	), SessionIndent)
}

// AssistantContentWidth 返回 assistant 正文（含 markdown 渲染）的可用宽度：
// 图标占 2 列 + 正文前导空格 1 列，正文从第 4 列起，宽度为总宽减 4。
func AssistantContentWidth(width int) int {
	return max(20, width-4)
}

// AssistantMessage 渲染一条 assistant 消息：缩进 2 列的 ✦ 标记 + 正文列。
// 正文通常由调用方先按 AssistantContentWidth 做 markdown 渲染再传入，SDK
// 只负责标记、缩进与宽度对齐。
type AssistantMessage struct {
	Body  string // 已渲染的正文（可为多行）
	Width int    // 会话可用总宽
}

// View 渲染 assistant 消息块。首行以 ✦ 占据第 2 列图标位，后续行统一
// 缩进到正文列，保证多行 markdown 与首行、思考正文左对齐。
func (m AssistantMessage) View() string {
	contentWidth := AssistantContentWidth(m.Width)
	body := lipgloss.NewStyle().Width(contentWidth).Render(m.Body)
	lines := strings.Split(body, "\n")
	if len(lines) == 0 {
		return ""
	}
	lines[0] = SessionIndent + Mark("✦", Default.Accent) + " " + lines[0]
	for i := 1; i < len(lines); i++ {
		lines[i] = strings.Repeat(" ", SessionContentStart) + lines[i]
	}
	return strings.Join(lines, "\n")
}

// prefixLines 给多行块渲染结果逐行加前缀（纯字符串操作，不依赖 ANSI 宽度）。
func prefixLines(s, prefix string) string {
	if prefix == "" {
		return s
	}
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = prefix + lines[i]
	}
	return strings.Join(lines, "\n")
}

// ThinkingBlock 渲染思考块：可折叠标题行 + 展开态正文。标题默认折叠为
// 「▸ 思考 · 持续了 N 秒」；展开态为 ▾，流式运行中则由 Frame 驱动旋转
// spinner。历史内容不使用 Frame，静止渲染。
type ThinkingBlock struct {
	Text     string
	Expanded bool
	Duration time.Duration // 未知或 0 时不显示时长
	Live     bool          // 仍处于流式思考阶段（配合 Frame 播动画）
	Frame    int
	Width    int
	MaxLines int // 0 使用 DefaultMaxThinkingLines
}

// Label 返回思考块标题文本（不带上色/前缀），供测试与自定义行布局使用。
func (b ThinkingBlock) Label() string {
	if !b.Expanded {
		return "▸ 思考" + thinkingDurationSuffix(b.Duration)
	}
	if b.Live {
		spin := lipgloss.NewStyle().
			Foreground(Default.Accent).
			Bold(true).
			Render(Frame(b.Frame, FramesDots))
		return spin + " 思考" + thinkingDurationSuffix(b.Duration)
	}
	return "▾ 思考" + thinkingDurationSuffix(b.Duration)
}

// HeaderLine 渲染完整标题行（前缀圆点 + 弱化斜体标题），可整行作为点击
// 展开/折叠的热区。
func (b ThinkingBlock) HeaderLine() string {
	dimStyle := lipgloss.NewStyle().
		Foreground(Default.Muted).
		Italic(true)
	return SessionIndent + Dot(Default.Subtle) + " " + dimStyle.Render(b.Label())
}

// Body 返回展开态正文（带缩进与宽度约束）；折叠时返回空串。
func (b ThinkingBlock) Body() string {
	if !b.Expanded {
		return ""
	}
	maxLines := b.MaxLines
	if maxLines <= 0 {
		maxLines = DefaultMaxThinkingLines
	}
	bodyStyle := lipgloss.NewStyle().
		Foreground(Default.Body).
		PaddingLeft(SessionContentStart).
		Width(max(20, b.Width-4))
	return bodyStyle.Render(TruncateLines(b.Text, maxLines))
}

func thinkingDurationSuffix(d time.Duration) string {
	if d > 0 {
		return " · 持续了 " + HumanDuration(d)
	}
	return ""
}

// ProcessFold 渲染一轮对话的总体执行过程折叠头：把中间的思考、输出与
// 工具调用收进同一折叠项，运行中由 Frame 驱动 spinner 并标注「运行中」。
type ProcessFold struct {
	Expanded bool
	Running  bool
	Parts    []string // 如 ["思考 1", "输出 2", "工具 3"]
	Frame    int
}

// Label 返回折叠标题文本（不带上色/前缀）。
func (f ProcessFold) Label() string {
	mark := "▸"
	if f.Expanded {
		mark = "▾"
	}
	if f.Running {
		mark = Frame(f.Frame, FramesSpark)
	}
	label := mark + " 执行过程"
	for _, p := range f.Parts {
		label += " · " + p
	}
	if f.Running {
		label += " · 运行中"
	}
	return label
}

// HeaderLine 渲染完整折叠标题行（弱化前缀圆点 + 斜体标题），整行可点击。
func (f ProcessFold) HeaderLine() string {
	dimStyle := lipgloss.NewStyle().
		Foreground(Default.Muted).
		Italic(true)
	return SessionIndent + Dot(Default.Subtle) + " " + dimStyle.Render(f.Label())
}

// Separator 渲染回合间的全宽横向分隔线。
func Separator(width int) string {
	return lipgloss.NewStyle().
		Foreground(Default.Sep).
		Render(strings.Repeat("─", max(10, width)))
}

// NoticeLine 渲染 slash 命令/提示回显行，正文对齐会话内容列。
func NoticeLine(text string) string {
	return strings.Repeat(" ", SessionContentStart) +
		lipgloss.NewStyle().Foreground(Default.Notice).Render(text)
}

// SystemLine 渲染带弱化圆点前缀的系统提示行（圆点在第 2 列，正文第 4 列）。
func SystemLine(text string) string {
	style := lipgloss.NewStyle().Foreground(Default.Subtle)
	return SessionIndent + Dot(Default.Subtle) + " " + style.Render(text)
}

// EventTitle 渲染会话事件标题（清空/压缩等），正文对齐会话内容列。
func EventTitle(text string) string {
	return strings.Repeat(" ", SessionContentStart) +
		lipgloss.NewStyle().Foreground(Default.Event).Render(text)
}

// SystemBlock 渲染事件标题下方的弱化说明正文，正文对齐会话内容列。
func SystemBlock(text string, width int) string {
	style := lipgloss.NewStyle().
		Foreground(Default.Subtle).
		PaddingLeft(SessionContentStart).
		Width(max(20, width-4))
	return style.Render(text)
}

// ErrorLine 渲染带红色圆点前缀的错误行（圆点在第 2 列，正文第 4 列）。
func ErrorLine(text string) string {
	style := lipgloss.NewStyle().Foreground(Default.Err)
	return SessionIndent + Dot(Default.Err) + " " + style.Render(text)
}

// BusyLine 渲染忙碌等待提示：星轨 spinner + 呼吸色 + 按帧推进的省略号，
// spinner 对齐会话图标列。
func BusyLine(frame int, label string) string {
	pulse := Pulse(frame, 2, RampAccent)
	spin := lipgloss.NewStyle().
		Foreground(pulse).
		Bold(true).
		Render(Frame(frame, FramesSpark))
	dots := Frame(frame/2+1, FramesEllipsis)
	return SessionIndent + spin + " " +
		lipgloss.NewStyle().
			Foreground(Default.Busy).
			Italic(true).
			Render(label+dots)
}
