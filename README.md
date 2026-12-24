# tinycode

一个使用 Go 编写的本地 TUI 代码助手，基于 Bubble Tea 框架：

- Bubble Tea TUI 入口（非 TTY 自动回退 line mode）
- Anthropic / OpenAI HTTP provider 封装（含 token 用量解析）
- 会话持久化到 `.tinycode/`
- 权限模式：`read` / `write` / `plan` / `bypass`，`Shift+Tab` 切换
- 工具集：文件读写编辑、grep/glob 搜索、shell、web_fetch、todo_write
- **sub_agent 子任务**：默认后台异步派发，可并发；`subagent_type` 在 agent 类型池中选人执行（Claude Code 风格）
- Agent 人设：`/agent` 切换主对话人设，同一池子兼任 subagent 类型
- AGENTS.md 工作区指令（项目级 + 用户全局），`/init` 生成、`/memory` 查看
- `/compact` 会话压缩；`/context` `/cost` 用量查看
- Skill：`SKILL.md` 自动发现；MCP：stdio / streamable HTTP
- 自定义命令：`.tinycode/commands/*.md` 提示词模板（`$ARGUMENTS`）
- `@文件` 引用补全并自动注入内容；`$技能`（或 `¥技能`）引用技能补全；`!` 直接执行 shell
- `Ctrl+V` 粘贴剪贴板图片（视觉模型）或文本，作为行内彩色占位符插入输入框，左右光标与删除按单个元素处理
- 消息队列（忙碌时输入自动排队）、输入历史（空输入 ↑/↓）、`Ctrl+T` 任务清单

## 配置

默认配置模板在 `configs/config.example.json`。

首次运行建议先复制：

```bash
cp configs/config.example.json configs/config.json
```

然后修改：

- `provider.type`: `anthropic` 或 `openai`
- `provider.base_url`
- `provider.api_key`
- `model.name`
- `mode`
- `shell.allowlist` / `shell.denylist`

也支持环境变量覆盖：

- `TC_PROVIDER_TYPE`
- `TC_BASE_URL`
- `TC_API_KEY`
- `TC_MODEL`
- `TC_MODE`
- `TC_WORKSPACE_ROOT`

## 启动

TTY 环境启动：

```bash
go run ./cmd/tc --config configs/config.json
```

如果当前环境没有可用 TTY，会自动进入 line mode，适合管道或脚本验证：

```bash
printf '/mode write\n@write .tinycode/demo.txt|hello\ny\n/exit\n' | go run ./cmd/tc --config configs/config.json
```

## Slash Commands

运行中输入 `/help` 查看分组帮助。概览：

| 命令 | 说明 |
|---|---|
| `/new`（`/reset`） | 新建会话 |
| `/session`（`/history` `/resume` `/sessions`） | 查看并切换历史会话 |
| `/rename <名称>` | 重命名当前会话 |
| `/clear` | 清空当前会话内容 |
| `/compact` | 压缩会话上下文为摘要 |
| `/export [文件]` | 导出会话为 Markdown |
| `/copy` | 复制最后一条助手回复到系统剪贴板 |
| `/model` | 选择模型 |
| `/provider` | 配置 Provider（密钥与地址） |
| `/agent [名称]` | 切换主对话人设（列表同时是 sub_agent 类型池） |
| `/mode <read\|write\|plan\|bypass>` | 查看或切换权限模式 |
| `/status` | 运行状态总览 |
| `/context` | 上下文用量（消息数与 token 累计） |
| `/cost`（`/usage`） | 本会话 token 用量统计 |
| `/tools` | 查看可用工具清单 |
| `/todos` | 查看会话任务清单（`Ctrl+T` 同） |
| `/help`（`/h`） | 命令与快捷键帮助 |
| `/skill [名称]` | 查看技能列表或单个技能详情 |
| `/mcp [server\|reconnect <server>\|refresh]` | MCP 服务器管理 |
| `/init` | 分析代码库并生成/改进 AGENTS.md（需 write 模式） |
| `/memory [open]` | 查看/编辑 AGENTS.md 工作区指令 |
| `/mouse` | 切换鼠标捕获（关闭后恢复原生选中复制） |
| `/exit`（`/q` `/quit`） | 退出 |

### 自定义命令

在 `<项目>/.tinycode/commands/*.md` 或 `~/.tinycode/commands/*.md`（项目同名覆盖）放置提示词模板：

```markdown
---
description: 审查指定文件的正确性
---
请审查 $ARGUMENTS 的正确性与安全问题，按严重程度输出。
```

启动后即可用 `/审查 <参数>` 提交渲染后的提示词；`$ARGUMENTS` 替换为命令后输入的内容（无参数时保留占位符）。

## 快捷键

| 键 | 功能 |
|---|---|
| `Shift+Tab` | 切换权限模式（输入框边框随之变色） |
| `Esc` | 中断当前回合 / 关闭浮层与弹窗 |
| `Esc` `Esc` | 双击清空输入框 |
| `↑`/`↓`（空输入） | 翻输入历史；有内容时滚动会话 |
| `PgUp`/`PgDn` | 翻页滚动 |
| `Tab` | 接受补全（命令、@文件、$技能、模式值） |
| `Enter`（补全弹窗打开时） | 只把选中项写入输入框，不提交；再按 `Enter` 才发送/执行 |
| `Ctrl+V` | 粘贴剪贴板图片或文本（显示为 `[Image #N]` / `[Pasted text #N +M lines]` 附件） |
| `Backspace`（空输入） | 删除最后一个附件 |
| `Ctrl+T` | 打开/关闭任务清单浮层 |
| `Ctrl+L` | 强制重绘 |
| `Ctrl+C` | 退出 |

忙碌时输入并回车会进入消息队列，当前回合结束后逐条自动发送。

## Agent 与 sub_agent

Agent 人设与 subagent 类型共用一个定义池，三个来源合并（同名后者覆盖前者）：

1. `~/.tinycode/agents.json`（JSON 数组，存量格式）
2. `~/.tinycode/agents/*.md`（用户级）
3. `<项目>/.tinycode/agents/*.md`（项目级）

Markdown 定义格式：

```markdown
---
description: 快速定位代码、收集上下文
tools: read_file, grep, glob, list_files, run_shell
model: claude-haiku-4-5
---
You are a code-exploration specialist...
```

- frontmatter 只有 `description`/`tools`/`model`（可选）生效，`name` 取自文件名
- `tools` 是 sub-agent 工具白名单（始终强制剔除 sub_agent/task_output 与写工具，防递归防越权）；留空为默认只读集
- `model` 为该类型指定运行模型，留空继承主对话
- 主对话用 `/agent <名称>` 切换（写入 config.json 持久化）；`sub_agent` 工具用 `subagent_type` 参数选择类型，未指定时用内置 default（只读调研）
- 可用类型清单会注入系统提示，改动即时生效（每轮重读）

`sub_agent` 默认后台异步派发：立即返回任务 id，主流程继续、可并发派发；报告经 `task_output` 收取（缺省等待唯一运行中任务）。派发瞬间主对话出现「⟳ 运行中」卡片，点击在右侧悬浮窗实时观看流程；回合结束后台任务继续流式更新，完成时追加提示行。

## AGENTS.md

tinycode 支持 AGENTS.md 工作区指令文件，两处可选位置都会加载并注入系统提示：

- `<项目根>/AGENTS.md` — 项目级约定（建议提交到仓库）
- `~/.tinycode/AGENTS.md` — 用户全局指令

- 每轮对话前重新读取，修改后无需重启即生效
- `/init` 让模型分析代码库后写入项目级 AGENTS.md；文件已存在时会改进它。需要 `write` 模式
- `/memory` 查看两个文件的路径与内容，`/memory open` 在 `$EDITOR` 中编辑项目级文件

## Skills

在项目 `.agents/skills/<name>/SKILL.md`、`.tinycode/skills/<name>/SKILL.md` 或用户 `~/.agents/skills/<name>/SKILL.md`、`~/.tinycode/skills/<name>/SKILL.md` 放置技能定义（项目级覆盖用户级，同级 `.tinycode` 覆盖 `.agents`）：

```markdown
---
name: pdf-export
description: Export documents to PDF with correct page setup
---
Instructions the model follows when this skill matches the task...
```

- 启动时自动发现；技能列表注入系统提示，模型通过 `skill` 工具按需加载全文
- `/skill` 列出全部技能，`/skill <name>` 查看单个技能详情
- 会话中途新增技能无需重启，下一次发现即生效

## MCP

MCP 服务器配置放在 `~/.tinycode/mcp.json`（用户级）和 `.tinycode/mcp.json`（项目级，同名覆盖），支持 `{"mcpServers": {...}}` 包裹格式或裸对象格式：

```json
{
  "mcpServers": {
    "filesystem": {
      "command": "npx",
      "args": ["-y", "@modelcontextprotocol/server-filesystem", "/tmp"],
      "env": { "NODE_ENV": "production" },
      "timeout_seconds": 30
    },
    "remote": {
      "url": "https://example.com/mcp",
      "headers": { "Authorization": "Bearer ..." }
    },
    "off": { "command": "unused", "disabled": true }
  }
}
```

- `command` 走 stdio 传输；`url` 走 streamable HTTP 传输（支持 SSE 与 `Mcp-Session-Id`）
- 连接失败的服务器不影响启动，状态在 `/mcp` 查看，`/mcp reconnect <name>` 重连
- 服务器工具注册为 `mcp__<server>__<tool>`；资源与提示模板经 `mcp_read_resource`、`mcp_get_prompt` 访问
- 服务器侧工具列表变化后，`/mcp refresh` 重新发现并同步注册表

## 工具输入约定

输入前缀直接触发：

- `@list` / `@read path` / `@search keyword` — 手动只读工具
- `@write path|content` / `@edit path|old|new` — 生成 diff 预览，`y/n` 确认落盘
- `@subagent task` — 手动派发子任务
- `@文件路径` — **文件引用**：输入时自动补全（Tab/↑↓ 选择），发送后文件内容自动注入消息上下文（最多 8 个，每个截断至 400 行/16KB）
- `$技能名` / `¥技能名` — **技能引用**：输入时下拉补全，发送后技能正文注入消息上下文（最多 4 个）
- `Ctrl+V` — **图片/文本粘贴**：剪贴板图片保存到 `.tinycode/attachments/` 并随消息发给支持视觉的模型（最多 4 张，每张 ≤10MB）；任何粘贴文本显示为 `[Pasted text #N +M lines]` 附件并随消息一起发送；`$技能名` 与粘贴附件以特殊颜色内嵌在输入框中，左右光标移动与删除均按单个元素处理
- `!command` — 直接执行 shell（如 `!git status`）

- `/mode` 同步更新本地工具的权限模式
- `Esc` 中断当前流式请求或执行中的工具任务
