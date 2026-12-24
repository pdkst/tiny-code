package uikit

import (
	"strings"

	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/glamour/styles"
)

// Markdown 是带宽度感知缓存的终端 Markdown 渲染器。会话历史不可变，
// 重复重绘直接命中缓存，避免长会话反复运行 glamour（最热的渲染路径）。
// 零值可用；宽度变化时缓存自动失效。
type Markdown struct {
	width    int
	cache    map[string]string
	renderer *glamour.TermRenderer
}

// Render 把 Markdown 源码渲染为适合终端显示的正文，宽度为可用列数。
// 空内容返回空串；渲染失败时退回原文，保证会话流不中断。
func (s *Markdown) Render(content string, width int) string {
	if content == "" {
		return ""
	}
	if s.cache == nil || s.width != width {
		s.cache = make(map[string]string)
		s.width = width
		s.renderer = nil
	}
	if rendered, ok := s.cache[content]; ok {
		return rendered
	}
	if s.renderer == nil {
		// 去掉默认文档/代码块的 2 列边距：会话流自行统一缩进到正文列，
		// 否则 assistant 正文会比用户消息与思考正文多缩进 2 列。
		cfg := styles.DarkStyleConfig
		zero := uint(0)
		cfg.Document.Margin = &zero
		cfg.CodeBlock.Margin = &zero
		renderer, err := glamour.NewTermRenderer(
			glamour.WithStyles(cfg),
			glamour.WithWordWrap(width),
		)
		if err != nil {
			return content
		}
		s.renderer = renderer
	}
	rendered, err := s.renderer.Render(content)
	if err != nil {
		return content
	}
	rendered = strings.TrimSpace(rendered)
	// 粗略容量上限：超过后直接丢弃缓存，避免无限增长。
	if len(s.cache) >= 512 {
		s.cache = make(map[string]string)
	}
	s.cache[content] = rendered
	return rendered
}

// Reset 清空缓存与渲染器状态（例如切换主题后调用）。
func (s *Markdown) Reset() {
	*s = Markdown{}
}
