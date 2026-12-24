package slash

import (
	"strings"
)

// HelpCommand shows available slash commands.
type HelpCommand struct{}

func (c *HelpCommand) Name() string        { return "/help" }
func (c *HelpCommand) Usage() string       { return "/help" }
func (c *HelpCommand) Description() string { return "显示命令与快捷键帮助" }
func (c *HelpCommand) Aliases() []string   { return []string{"/h"} }
func (c *HelpCommand) Match(input string) bool {
	return matchName(input, "/help")
}

func (c *HelpCommand) Handle(input string) Result {
	return Result{Handled: true, Output: helpOutput()}
}

func (c *HelpCommand) Complete(input string) []Suggestion {
	return nil
}

func (c *HelpCommand) ApplySuggestion(input string, suggestion Suggestion) string {
	return suggestion.Value
}

// helpGroups 按组列出命令；尚未注册的命令自动跳过，因此本表可以先于新命令落地。
var helpGroups = []struct {
	title string
	names []string
}{
	{"会话", []string{"/new", "/session", "/rename", "/clear", "/compact"}},
	{"模型与模式", []string{"/model", "/models", "/provider", "/agent", "/mode"}},
	{"状态与信息", []string{"/status", "/context", "/cost", "/tools", "/todos", "/help"}},
	{"扩展与项目", []string{"/skill", "/mcp", "/init", "/memory", "/memories"}},
	{"其他", []string{"/mouse", "/exit"}},
}

func helpOutput() string {
	reg := defaultRegistry
	if reg == nil {
		return ""
	}
	// defFor 解析一个帮助条目：主名直接返回，别名附带 (主名) 标注。
	defFor := func(name string) (string, CommandDef, bool) {
		if def, ok := reg.lookupDef(name); ok {
			return name, def, true
		}
		if canonical, isAlias := reg.aliases[name]; isAlias {
			if def, ok := reg.lookupDef(canonical); ok {
				return name + " (" + def.Name + ")", def, true
			}
		}
		return "", CommandDef{}, false
	}

	type entry struct{ left, desc string }
	var lines []entry
	leftW := 0
	for _, group := range helpGroups {
		var groupLines []entry
		for _, name := range group.names {
			left, def, ok := defFor(name)
			if !ok {
				continue
			}
			groupLines = append(groupLines, entry{left, def.Description})
			if w := len([]rune(left)); w > leftW {
				leftW = w
			}
		}
		if len(groupLines) > 0 {
			lines = append(lines, entry{group.title, ""})
			lines = append(lines, groupLines...)
		}
	}

	var b strings.Builder
	b.WriteString("命令（输入 / 唤出菜单 · Tab 补全）\n")
	pad := func(left string) string {
		gap := leftW - len([]rune(left))
		if gap < 0 {
			gap = 0
		}
		return left + strings.Repeat(" ", gap)
	}
	for _, e := range lines {
		if strings.HasPrefix(e.left, "/") {
			b.WriteString("  " + pad(e.left) + "  " + e.desc + "\n")
		} else {
			b.WriteString("\n" + e.left + "\n")
		}
	}
	b.WriteString(`
快捷键
  Shift+Tab 切换权限模式 · Esc 中断/关闭浮层 · 双击 Esc 清空输入
  空输入 ↑/↓ 翻输入历史 · Ctrl+T 任务清单 · Ctrl+L 重绘 · Ctrl+C 退出
输入前缀
  / 命令菜单 · @ 引用文件 · $/¥ 引用技能 · ! 直接执行 shell`)
	return b.String()
}
