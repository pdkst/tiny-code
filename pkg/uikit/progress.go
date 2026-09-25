package uikit

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// Bar 渲染确定性进度条：width 个格子按 ratio 填充（超界自动收敛到
// [0,1]）。无动画，适合静态徽章。
func Bar(width int, ratio float64, on, off lipgloss.Color) string {
	cells := progressCells(width, ratio)
	filled := strings.Repeat("█", cells)
	empty := strings.Repeat("░", max(0, width-cells))
	onStyle := lipgloss.NewStyle().Foreground(on)
	offStyle := lipgloss.NewStyle().Foreground(off)
	return onStyle.Render(filled) + offStyle.Render(empty)
}

// BarAnim 是带「游标」动画的进度条：填充前沿那一格按 frame 循环呼吸
// （Meter 帧组），进行中的任务看起来在动，而不是一截死条。
func BarAnim(width int, ratio float64, frame int, on, off lipgloss.Color) string {
	cells := progressCells(width, ratio)
	onStyle := lipgloss.NewStyle().Foreground(on)
	offStyle := lipgloss.NewStyle().Foreground(off)
	headColor := Pulse(frame, 1, RampWarn)
	var b strings.Builder
	for i := 0; i < width; i++ {
		switch {
		case i < cells-1:
			b.WriteString(onStyle.Render("█"))
		case i == cells-1 && cells > 0:
			b.WriteString(lipgloss.NewStyle().Foreground(headColor).Render(Frame(frame, FramesMeter)))
		default:
			b.WriteString(offStyle.Render("░"))
		}
	}
	return b.String()
}

// progressCells 把 ratio 折算成 width 里的填充格数。
func progressCells(width int, ratio float64) int {
	if width < 0 {
		width = 0
	}
	ratio = min(1, max(0, ratio))
	return int(float64(width)*ratio + 0.5)
}
