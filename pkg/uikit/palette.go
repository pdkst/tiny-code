package uikit

import "github.com/charmbracelet/lipgloss"

// Palette 按「角色」组织的 256 色配色板。组件一律从 Palette 取色，主题
// 切换 = 换一个 Palette；不做具体色的硬编码散落。
type Palette struct {
	Accent   lipgloss.Color // 品牌色：assistant 标记、选中项、子任务
	User     lipgloss.Color // 用户消息
	UserBg   lipgloss.Color // 用户消息底色
	UserText lipgloss.Color // 用户消息正文（铺在 UserBg 上）
	Body     lipgloss.Color // 正文/工具输出
	Faint    lipgloss.Color // 填充点、次级提示
	Muted    lipgloss.Color // 思考标题等弱化正文
	Subtle   lipgloss.Color // 系统/思考前缀圆点与系统提示
	Sep      lipgloss.Color // 分隔线
	OK       lipgloss.Color // 成功/新增
	Err      lipgloss.Color // 失败/删除
	Warn     lipgloss.Color // 运行中/警告
	Info     lipgloss.Color // 提示信息
	Notice   lipgloss.Color // slash 命令回显
	Event    lipgloss.Color // 清空/压缩等会话事件标题
	Busy     lipgloss.Color // 思考中状态文字
	Ink      lipgloss.Color // 彩色徽章上的深色文字
	BarBg    lipgloss.Color // 状态栏底色
}

// Default 是暗色终端下调校的默认配色板。
var Default = Palette{
	Accent:   lipgloss.Color("141"),
	User:     lipgloss.Color("81"),
	UserBg:   lipgloss.Color("237"),
	UserText: lipgloss.Color("15"),
	Body:     lipgloss.Color("246"),
	Faint:    lipgloss.Color("240"),
	Muted:    lipgloss.Color("244"),
	Subtle:   lipgloss.Color("8"),
	Sep:      lipgloss.Color("238"),
	OK:       lipgloss.Color("114"),
	Err:      lipgloss.Color("203"),
	Warn:     lipgloss.Color("214"),
	Info:     lipgloss.Color("80"),
	Notice:   lipgloss.Color("10"),
	Event:    lipgloss.Color("14"),
	Busy:     lipgloss.Color("140"),
	Ink:      lipgloss.Color("235"),
	BarBg:    lipgloss.Color("237"),
}
