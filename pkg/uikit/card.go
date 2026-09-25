package uikit

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
)

// ToolCard 渲染一次工具执行（coding agent 会话流的原子卡）。折叠时是一行
// 「图标 动词(摘要) 时长 ····· 状态」的引导行，展开后头部下接圆角正文盒：
//
//	⚡ 终端 git status 1.2s ··············· ✓ ▸ 12 行
//	╭──────────────────────────────────────╮
//	│  $ git status                         │
//	│  ⎿ M README.md                        │
//	╰──────────────────────────────────────╯
//
// 运行中（StateRunning）头部状态变为星轨 spinner + 呼吸色「运行中」，实时
// 时长由调用方刷新进 Duration；子任务类卡片设 Boxed 后头部外圈再套一个
// 状态色方框（运行橙/失败红/完成紫），在会话流里一眼可辨。
// 头部首行是点击展开/收起的命中区（SplitWidth 可把文件名区拆成独立命中带）。

// 卡片盒与子任务方框的默认配色。
var (
	BorderOK   = Color("61")  // 蓝紫：普通卡片正文盒
	BorderFail = Color("161") // 红：失败卡片正文盒
)

// State 是工具执行的生命周期状态。
type State uint8

const (
	StateOK State = iota
	StateRunning
	StateFailed
)

// DefaultMaxLines 展开正文的默认行数上限，防止超大输出拖垮渲染。
const DefaultMaxLines = 400

type ToolCard struct {
	Icon     string // 单字图标（"" 用 ⚙）
	Verb     string // 动词标签（终端/读取/搜索…）
	Color    Color  // 图标与动词配色
	Summary  string // 输入摘要（命令/路径/模式…）
	Echo     string // 展开正文首行的 "$ cmd" 回显（空 = 不回显）
	Output   string // 执行输出（折叠时只显示行数）
	Duration string // 执行时长（预格式化；运行中为实时 elapsed）
	State    State
	Frame    int // 动画帧：spinner 与呼吸色由此驱动
	Expanded bool
	Hint     string // 右缘操作提示（⤢ 实时 / ⤢ 回放）
	Stats    string // 折叠时右缘的预着色统计（文件 ±diffstat 等），优先于行数
	Boxed    bool   // 头部外圈加状态色方框（子任务卡）
	BoxColor Color  // 方框配色（空则按 State 取）
	Width    int
	MaxLines int // 展开正文行数上限，0 = DefaultMaxLines
}

// View 渲染整卡（纯函数）。
func (c ToolCard) View() string {
	w := max(20, c.Width)
	header := c.headerRow(w)
	if color, boxed := c.frameColor(); boxed {
		// 方框占 4 列（左右边框+内边距），头部按内宽重排避免框内换行。
		header = Box(c.headerRow(max(20, w-4)), 0, color)
	}
	if !c.Expanded {
		return header
	}
	border := BorderOK
	if color, boxed := c.frameColor(); boxed {
		border = color
	} else if c.State == StateFailed {
		border = BorderFail
	}
	return header + "\n" + Box(strings.Join(c.bodyLines(max(20, w-6)), "\n"), 0, border)
}

// FrameColor 返回子任务方框配色：运行橙、失败红、完成紫。boxed=false 表示
// 普通工具卡不加框。公开给宿主复用同一套状态配色（如回放窗头部）。
func (c ToolCard) FrameColor() (Color, bool) {
	return c.frameColor()
}

// frameColor 返回子任务方框配色：运行橙、失败红、完成紫。boxed=false 表示
// 普通工具卡不加框。
func (c ToolCard) frameColor() (Color, bool) {
	if !c.Boxed {
		return "", false
	}
	switch c.State {
	case StateRunning:
		return Default.Warn, true
	case StateFailed:
		return BorderFail, true
	default:
		if c.BoxColor != "" {
			return c.BoxColor, true
		}
		return Default.Accent, true
	}
}

// leftCore 是头部左区的「图标 动词 摘要」部分（不含时长）：整块按工具配色，
// 也是文件卡文件名命中区的宽度来源。
func (c ToolCard) leftCore() string {
	color := c.Color
	if color == "" {
		color = Color("245") // 未指定配色：中性灰
	}
	if c.State == StateFailed {
		color = Default.Err
	}
	icon, verb := c.Icon, c.Verb
	if icon == "" {
		icon = "⚙"
	}
	left := lipgloss.NewStyle().Bold(true).Foreground(color).Render(icon + " " + verb)
	if c.Summary != "" {
		left += " " + lipgloss.NewStyle().Foreground(Default.Body).Render(Truncate(c.Summary, max(10, c.Width/2)))
	}
	return left
}

// SplitWidth 返回头部左区（图标 动词 摘要）的显示宽度：文件卡用它把一行
// 拆成「文件名区开查看器 / 其余区展开」两个点击带；非拆分卡返回 -1。
func (c ToolCard) SplitWidth() int {
	return Width(c.leftCore())
}

// headerRow 渲染常显头部行：执行时长跟在左侧摘要末尾，右对齐区只留状态
// 与展开提示。
func (c ToolCard) headerRow(width int) string {
	left := c.leftCore()
	if c.Duration != "" {
		left += " " + Hint(c.Duration)
	}
	var right string
	switch {
	case c.State == StateRunning:
		spin := lipgloss.NewStyle().Foreground(Pulse(c.Frame, 2, RampWarn)).Bold(true).Render(Frame(c.Frame, FramesSpark))
		right = spin + " " + lipgloss.NewStyle().Foreground(Pulse(c.Frame, 2, RampWarn)).Render("运行中")
		if c.Hint != "" {
			right += " " + Hint(c.Hint)
		}
	case c.Stats != "":
		chevron := "▾"
		if !c.Expanded {
			chevron = "▸ " + c.Stats
		}
		right = Hint(chevron)
	case strings.TrimRight(c.Output, "\n") != "":
		chevron := "▾"
		if !c.Expanded {
			chevron = "▸ " + itoa(linesOf(c.Output)) + " 行"
		}
		right = Hint(chevron)
	}
	if c.State != StateRunning {
		if c.State == StateFailed {
			right += " " + lipgloss.NewStyle().Foreground(Default.Err).Bold(true).Render("✕")
		} else {
			right += " " + lipgloss.NewStyle().Foreground(Default.OK).Bold(true).Render("✓")
		}
		if c.Hint != "" {
			right += " " + Hint(c.Hint)
		}
	}
	return lipgloss.NewStyle().MaxWidth(max(20, c.Width)).Render(Leader(left, right, width, Default.Faint))
}

// bodyLines 渲染展开正文盒的行：可选 "$ cmd" 回显 + ⎿ 引导的输出树，
// diff 行按 +/- 上色，行数截断到 MaxLines。
func (c ToolCard) bodyLines(inner int) []string {
	bodyStyle := lipgloss.NewStyle().Foreground(Default.Body)
	if c.State == StateFailed {
		bodyStyle = lipgloss.NewStyle().Foreground(Default.Err)
	}
	var body []string
	if c.Echo != "" {
		body = append(body, lipgloss.NewStyle().Foreground(Default.Faint).PaddingLeft(2).
			Render("$ "+Truncate(c.Echo, max(4, inner-4))))
	}
	output := TruncateLines(strings.TrimRight(c.Output, "\n"), c.maxLines())
	if output != "" {
		for j, ol := range strings.Split(output, "\n") {
			rendered := DiffLine(Truncate(ol, max(4, inner-6)), bodyStyle)
			if j == 0 {
				body = append(body, "  ⎿ "+rendered)
			} else {
				body = append(body, "    "+rendered)
			}
		}
	}
	return body
}

func (c ToolCard) maxLines() int {
	if c.MaxLines > 0 {
		return c.MaxLines
	}
	return DefaultMaxLines
}

func linesOf(s string) int {
	return len(strings.Split(strings.TrimRight(s, "\n"), "\n"))
}

// FileCard 渲染一个待写入文件卡：折叠时「✎ 路径 ····· ▸ +N −M ██▍」，
// 展开后下接 diff 正文盒。写入确认浮层与历史记录里的待写入行共用。
type FileCard struct {
	Path     string
	Diff     string
	Width    int
	Expanded bool
	StatW    int // 折叠头部统计条的格数，0 = 8
}

func (c FileCard) View() string {
	inner := max(20, c.Width)
	left := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("15")).Render("✎ " + c.Path)
	added, deleted := DiffStat(c.Diff)
	var right string
	if c.Expanded {
		right = Hint("▾")
	} else {
		right = Hint("▸ ") + StatBadge(added, deleted) + " " + StatBar(max(2, c.StatW), added, deleted)
	}
	header := lipgloss.NewStyle().MaxWidth(c.Width).Render(Leader(left, right, inner, Default.Faint))
	if !c.Expanded {
		return header
	}
	base := lipgloss.NewStyle().Foreground(lipgloss.Color("7"))
	var body []string
	for _, dl := range strings.Split(strings.TrimRight(c.Diff, "\n"), "\n") {
		body = append(body, DiffLine(Truncate(dl, max(4, inner-6)), base))
	}
	return header + "\n" + Box(strings.Join(body, "\n"), 0, BorderOK)
}

// ChangesCard 渲染一回合的工作区变更汇总卡（创建/更新/删除/移动清单），
// 回合结束追加在会话流末尾，供人快速核对这轮动了哪些文件。
type ChangeEntry struct {
	Badge string // 单字徽标（A/M/D/R）
	Verb  string // 中文动词（新增/更新/删除/移动）
	Color Color  // 徽标配色
	Path  string
	Dst   string // 移动目标（非移动留空）
}

type ChangesCard struct {
	Title   string // 卡名（如「⬒ 工作区变更」）
	Entries []ChangeEntry
	Width   int
	MaxRows int // 最多列出的条数，超出折叠为「还有 N 项」，0 = 20
}

func (c ChangesCard) View() string {
	width := max(20, c.Width)
	header := Leader(
		lipgloss.NewStyle().Bold(true).Foreground(Default.Accent).Render(c.Title),
		Hint(itoa(len(c.Entries))+" 个文件"),
		width,
		Default.Faint,
	)
	rows := []string{header}
	maxRows := c.MaxRows
	if maxRows <= 0 {
		maxRows = 20
	}
	shown := min(len(c.Entries), maxRows)
	for _, e := range c.Entries[:shown] {
		rows = append(rows, "  "+renderChangeEntry(e))
	}
	if rest := len(c.Entries) - shown; rest > 0 {
		rows = append(rows, Hint("  … 还有 "+itoa(rest)+" 项"))
	}
	return strings.Join(rows, "\n")
}

func renderChangeEntry(e ChangeEntry) string {
	row := lipgloss.NewStyle().Bold(true).Foreground(e.Color).Render(e.Badge)
	if e.Verb != "" {
		row += " " + Hint(e.Verb)
	}
	row += " " + e.Path
	if e.Dst != "" {
		row += " " + Hint("→ "+e.Dst)
	}
	return row
}

// ChangeBadge 内置四类变更的徽标：A 新增 / M 更新 / D 删除 / R 移动。
func ChangeBadge(action string) (badge, verb string, color Color) {
	switch action {
	case "created":
		return "A", "新增", Default.OK
	case "updated":
		return "M", "更新", Color("215")
	case "deleted":
		return "D", "删除", Default.Err
	case "moved":
		return "R", "移动", Default.Info
	}
	return "•", "", Default.Faint
}

// ShortDuration 把 Go 时长串压短为人类友好的「1.5s / 2m30s」；空或不可
// 解析返回空串。
func ShortDuration(s string) string {
	if s == "" {
		return ""
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return ""
	}
	switch {
	case d < time.Second:
		return d.Truncate(time.Millisecond).String()
	case d < time.Minute:
		return d.Truncate(100 * time.Millisecond).String()
	default:
		return d.Truncate(time.Second).String()
	}
}

// HumanDuration 用中文口语描述时长：「不到 1 秒 / 12 秒 / 1 分 5 秒」。
// 思考块「持续了 N 秒」等给人读的场合使用。
func HumanDuration(d time.Duration) string {
	switch {
	case d < time.Second:
		return "不到 1 秒"
	case d < time.Minute:
		return fmt.Sprintf("%d 秒", int(d.Seconds()+0.5))
	default:
		return fmt.Sprintf("%d 分 %d 秒", int(d.Minutes()), int(d.Seconds())%60)
	}
}
