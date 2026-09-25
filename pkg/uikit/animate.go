package uikit

import "github.com/charmbracelet/lipgloss"

// 动画基元：全部是 frame 的纯函数。调用方每个 tick 递增 frame 传入即得
// 到连续动画；frame 停止推进则画面静止（历史内容零成本）。

// Frames 是一组等宽动画帧（同一组的每帧显示宽度必须一致，否则引导行会
// 抖动）。seq<0 取第 0 帧。
type Frames []string

// 常用帧组。FramesSpark 首帧为 ⟳，与「运行中」静态徽标兼容：frame=0 时
// 渲染结果与旧版静态样式一致。
var (
	// FramesDots 经典 braille 旋转点。
	FramesDots Frames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	// FramesSpark 星轨旋转（⟳ 起手，用于运行中状态）。
	FramesSpark Frames = []string{"⟳", "✢", "✳", "✶", "✻", "✽", "✻", "✶"}
	// FramesEllipsis 省略号推进（宽度逐帧变化，勿用于引导行内）。
	FramesEllipsis Frames = []string{"", "·", "· ·", "· · ·"}
	// FramesBounce braille 弹跳。
	FramesBounce Frames = []string{"⠁", "⠂", "⠄", "⠂"}
	// FramesBlocks 底部块状波浪。
	FramesBlocks Frames = []string{"▁", "▃", "▄", "▅", "▆", "▇", "▆", "▅", "▄", "▃"}
	// FramesMeter 仪表充能。
	FramesMeter Frames = []string{"▏", "▎", "▍", "▌", "▋", "▊", "▉", "▊", "▋", "▌"}
)

// Frame 取帧组中 seq 对应的一帧（自动循环）。
func Frame(seq int, f Frames) string {
	if len(f) == 0 {
		return ""
	}
	if seq < 0 {
		seq = 0
	}
	return f[seq%len(f)]
}

// Cycle 按 period 帧切换一轮 items（词轮播：如「思考中→构思中→推敲中」）。
func Cycle(seq, period int, items []string) string {
	if len(items) == 0 {
		return ""
	}
	if period < 1 {
		period = 1
	}
	if seq < 0 {
		seq = 0
	}
	return items[(seq/period)%len(items)]
}

// 呼吸色渐变档：循环往复的亮暗色带，给「运行中」文字/图标配色加脉动。
// 同一条带内颜色互不重复，便于按色取档测试。
var (
	RampWarn   = []lipgloss.Color{"214", "208", "220", "215", "202"}
	RampAccent = []lipgloss.Color{"141", "135", "183", "140", "99"}
	RampInfo   = []lipgloss.Color{"80", "75", "81", "117"}
)

// Pulse 返回 seq 处的呼吸色：每 period 帧前进一档，色带按「正放再倒放」
// 往复走，形成连续呼吸而不是首尾跳变。
func Pulse(seq, period int, ramp []lipgloss.Color) lipgloss.Color {
	n := len(ramp)
	if n == 0 {
		return Default.Faint
	}
	if n == 1 {
		return ramp[0]
	}
	if period < 1 {
		period = 1
	}
	if seq < 0 {
		seq = 0
	}
	i := (seq / period) % (2*n - 2)
	if i >= n {
		i = 2*n - 2 - i
	}
	return ramp[i]
}
