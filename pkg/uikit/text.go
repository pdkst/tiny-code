package uikit

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// Truncate 按显示宽度截断 s（ANSI 感知，转义序列不计宽），超宽时以 … 结尾。
// maxWidth<=0 原样返回。
func Truncate(s string, maxWidth int) string {
	if maxWidth <= 0 || ansi.StringWidth(s) <= maxWidth {
		return s
	}
	return ansi.Truncate(s, maxWidth, "…")
}

// ElideMiddle 居中省略：超宽时保留头部与尾部、中间以 … 连接。适合路径等
// 头尾都比中段重要的文本（如 /very/long/path/to/file.go）。
func ElideMiddle(s string, maxWidth int) string {
	if maxWidth <= 0 || ansi.StringWidth(s) <= maxWidth {
		return s
	}
	dots := "…"
	if maxWidth <= len([]rune(dots)) {
		return ansi.Truncate(s, maxWidth, "")
	}
	head := (maxWidth - 1) / 2
	tail := maxWidth - 1 - head
	r := []rune(s)
	// ANSI 感知地取头部：直接按 rune 切（输入应为无样式文本），宽度若超
	// （CJK）则再收紧，保证总宽不超过 maxWidth。
	headS := string(r[:len(r)/2])
	tailS := string(r[len(r)/2:])
	for ansi.StringWidth(headS) > head && len(headS) > 0 {
		headS = string([]rune(headS)[:len([]rune(headS))-1])
	}
	for ansi.StringWidth(tailS) > tail && len(tailS) > 0 {
		tailS = string([]rune(tailS)[1:])
	}
	return headS + dots + tailS
}

// TruncateLines 折叠超长多行文本：保留前 maxLines 行，末尾追加
// 「… 还有 N 行」提示（maxLines<=0 不限制）。
func TruncateLines(s string, maxLines int) string {
	if maxLines <= 0 {
		return s
	}
	lines := strings.Split(s, "\n")
	if len(lines) <= maxLines {
		return s
	}
	remaining := len(lines) - maxLines
	return strings.Join(lines[:maxLines], "\n") + "\n  … 还有 " + itoa(remaining) + " 行"
}

// Reveal 把打字机位置 pos 向前推一步并吸附到 rune 边界：步长随剩余长度
// 自适应（长文本加速追赶流式输入）。配合 Visible 使用。
func Reveal(s string, pos int) int {
	if pos >= len(s) {
		return len(s)
	}
	pos += max(4, (len(s)-pos)/3)
	if pos > len(s) {
		pos = len(s)
	}
	return advanceRune(s, pos)
}

// advanceRune 把 pos 前推到下一个 rune 边界。
func advanceRune(s string, pos int) int {
	b := []byte(s)
	for pos < len(b) && b[pos]&0xC0 == 0x80 {
		pos++
	}
	return pos
}

// Visible 返回流式文本 s[:pos] 的可见部分，并把 pos 前向吸附到 rune 边界，
// 打字机效果因此不会切断多字节字符。
func Visible(s string, pos int) string {
	if pos >= len(s) {
		return s
	}
	b := []byte(s)
	for pos > 0 && pos < len(b) && b[pos]&0xC0 == 0x80 {
		pos++
	}
	return s[:pos]
}

// Width 返回 s 的显示宽度（ANSI 感知）。
func Width(s string) int { return lipgloss.Width(s) }

// Rows 返回 s 在给定宽度下软换行后占用的终端行数（按 \n 分段，ANSI 与
// CJK 宽字符经 lipgloss 度量）。调用方用它计算点击热区对应的真实屏幕行，
// width<=0 时每个换行段计一行。
func Rows(s string, width int) int {
	rows := 0
	for _, seg := range strings.Split(s, "\n") {
		if width <= 0 || lipgloss.Width(seg) <= width {
			rows++
			continue
		}
		wrapped := lipgloss.NewStyle().Width(width).MaxWidth(width).Render(seg)
		rows += strings.Count(wrapped, "\n") + 1
	}
	return rows
}

// itoa 避免在热路径上为 strconv 分配接口。
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
