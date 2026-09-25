package uikit

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// 工具元数据注册表：coding agent 的常见工具（shell、文件、搜索、子任务…）
// 到「图标 动词 配色 摘要提取」的映射。SDK 内置默认表，宿主程序可用
// SetToolMeta / SetToolSummary 覆盖或扩充（含 MCP 等自定义工具）。

// ToolMeta 是一个工具在卡片上的展示身份。
type ToolMeta struct {
	Icon  string // 单字图标（⚡ ▤ ⌕ …）
	Verb  string // 中文动词标签（终端/读取/搜索…）；未知工具回退为原名
	Color Color  // 图标与动词的主色
}

// Color 是 lipgloss.Color 的别名，宿主程序两侧类型自然互通。
type Color = lipgloss.Color

// 注册表本体（name → meta / 摘要提取器）。只允许启动期或安装期写入；
// 读取路径无锁（与会话渲染相同的热路径约定）。
var (
	toolMeta      = map[string]ToolMeta{}
	toolSummaryFn = map[string]func(map[string]any) string{}
)

// SetToolMeta 覆盖/注册一个工具的展示元数据。
func SetToolMeta(name string, m ToolMeta) { toolMeta[name] = m }

// SetToolSummary 覆盖/注册一个工具的输入摘要提取器；入参是解析成功的
// 输入 JSON 对象，返回空串表示无摘要。非 JSON 输入走 fallbackSummary。
func SetToolSummary(name string, fn func(map[string]any) string) { toolSummaryFn[name] = fn }

func init() {
	set := func(name, icon, verb string, c Color) { toolMeta[name] = ToolMeta{Icon: icon, Verb: verb, Color: c} }
	set("run_shell", "⚡", "终端", Color("220"))
	set("read_file", "▤", "读取", Default.User)
	set("write_file", "✎", "写入", Default.OK)
	set("edit_file", "✎", "编辑", Default.OK)
	set("mkdir", "✄", "建目录", Default.OK)
	set("grep", "⌕", "搜索", Color("75"))
	set("glob", "*", "通配", Color("75"))
	set("list_files", "⋯", "列目录", Color("75"))
	set("sub_agent", "◈", "子任务", Default.Accent)
	set("skill", "◈", "技能", Default.Accent)
	set("web_fetch", "⌗", "网页", Color("173"))
	set("todo_write", "☑", "待办", Default.Warn)
	set("move", "✄", "移动", Color("179"))
	set("delete", "✄", "删除", Color("179"))

	// 摘要提取：每个工具挑人最关心的字段，截断到 40 列内。
	setsum("run_shell", func(m map[string]any) string {
		if cmd, ok := m["command"].(string); ok {
			return Truncate(cmd, 40)
		}
		return ""
	})
	fileSum := func(m map[string]any) string {
		if p, ok := m["path"].(string); ok {
			return Truncate(p, 40)
		}
		return ""
	}
	setsum("read_file", fileSum)
	setsum("write_file", fileSum)
	setsum("edit_file", fileSum)
	setsum("mkdir", fileSum)
	setsum("delete", fileSum)
	setsum("list_files", fileSum)
	setsum("grep", func(m map[string]any) string {
		pattern, _ := m["pattern"].(string)
		glob, _ := m["glob"].(string)
		if glob != "" {
			return Truncate(pattern+" in "+glob, 40)
		}
		return Truncate(pattern, 40)
	})
	setsum("glob", func(m map[string]any) string {
		if p, ok := m["pattern"].(string); ok {
			return Truncate(p, 40)
		}
		return ""
	})
	setsum("move", func(m map[string]any) string {
		src, _ := m["src"].(string)
		dst, _ := m["dst"].(string)
		return Truncate(src+" -> "+dst, 40)
	})
	setsum("web_fetch", func(m map[string]any) string {
		if u, ok := m["url"].(string); ok {
			return Truncate(u, 40)
		}
		return ""
	})
	setsum("todo_write", func(m map[string]any) string {
		items, _ := m["todos"].([]any)
		done := 0
		for _, it := range items {
			if t, ok := it.(map[string]any); ok && t["status"] == "completed" {
				done++
			}
		}
		return itoa(done) + "/" + itoa(len(items)) + " done"
	})
	setsum("sub_agent", func(m map[string]any) string {
		task, _ := m["task"].(string)
		agentType, _ := m["subagent_type"].(string)
		if agentType != "" {
			return Truncate(agentType+" · "+task, 34)
		}
		return Truncate(task, 30)
	})
}

func setsum(name string, fn func(map[string]any) string) { toolSummaryFn[name] = fn }

// ToolMetaFor 返回工具的展示元数据；未注册工具给通用 ⚙ + 原名 + 中性灰。
func ToolMetaFor(name string) ToolMeta {
	if m, ok := toolMeta[name]; ok {
		return m
	}
	return ToolMeta{Icon: "⚙", Verb: name, Color: Color("245")}
}

// IsFileTool 报告 name 是否是「内容型文件工具」：卡片以紧凑样式（文件名
// + 统计）呈现，可打开文件查看器。
func IsFileTool(name string) bool {
	return name == "read_file" || name == "write_file" || name == "edit_file"
}

// ToolSummary 从工具名 + 输入 JSON 提取一行人类可读摘要。非 JSON 输入
// （手动 @工具 调用）按「去掉工具名的剩余部分」处理；未知 JSON 形状按
// 排序后的首个键确定性提取，保证重复渲染结果稳定（调用方可据此做跳过
// 重绘的比较）。
func ToolSummary(name, input string) string {
	if input == "" {
		return ""
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(input), &raw); err != nil {
		return fallbackSummary(name, input)
	}
	if fn, ok := toolSummaryFn[name]; ok {
		if s := fn(raw); s != "" {
			return s
		}
	}
	// 未知形状：排序后取第一个键，保证稳定。
	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		return Truncate(k+"="+jsonValue(raw[k]), 40)
	}
	return ""
}

// jsonValue 把任意 JSON 标量格式化成简短字符串。
func jsonValue(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		return strconv.FormatFloat(t, 'g', -1, 64)
	case bool:
		if t {
			return "true"
		}
		return "false"
	case nil:
		return "null"
	default:
		b, err := json.Marshal(t)
		if err != nil {
			return "?"
		}
		s := string(b)
		if len(s) > 20 {
			s = s[:20] + "…"
		}
		return s
	}
}

// fallbackSummary 处理非 JSON 输入：手动 "@run_shell !ls" 之类。
func fallbackSummary(name, input string) string {
	trimmed := strings.TrimSpace(input)
	switch name {
	case "run_shell":
		return Truncate(strings.TrimPrefix(trimmed, "!"), 40)
	case "read_file", "write_file", "edit_file", "grep":
		// "@tool path|payload"：取名字后的部分。
		if parts := strings.SplitN(trimmed, " ", 2); len(parts) == 2 {
			return Truncate(parts[1], 40)
		}
	}
	return Truncate(trimmed, 40)
}
