# tiny-code

一个使用 Go 编写的本地 TUI 代码助手原型，当前实现了最小可运行骨架：

- Bubble Tea TUI 入口
- JSON 配置加载
- Anthropic / OpenAI HTTP provider 封装
- 会话持久化到 `.tinycode/`
- 权限模式：`read` / `write` / `plan` / `bypass`，默认 `read`
- 空输入框按 `Shift+Tab` 切换模式（`read` → `write` → `plan` → `bypass`）
- 文件工具、shell 工具、subAgent 工具
- AGENTS.md 工作区指令：项目级 + 用户全局自动注入系统提示，`/init` 生成、`/memory` 查看
- `/compact` 会话压缩：上下文过长时把历史对话总结为一条摘要消息
- Skill：自动发现 `SKILL.md` 技能（项目级 + 用户级），模型按需加载
- MCP：连接 Model Context Protocol 服务器（stdio / streamable HTTP），发现并调用其工具、资源、提示模板
- `Esc` 中断当前流式输出或工具执行
- 非 TTY 环境自动回退到 line mode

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

- `TINY_CODE_PROVIDER_TYPE`
- `TINY_CODE_BASE_URL`
- `TINY_CODE_API_KEY`
- `TINY_CODE_MODEL`
- `TINY_CODE_MODE`
- `TINY_CODE_WORKSPACE_ROOT`

## 启动

TTY 环境启动：

```bash
go run ./cmd/tiny-code --config configs/config.json
```

可选参数：

```bash
go run ./cmd/tiny-code --config configs/config.json --workdir . --mode read-only
```

如果当前环境没有可用 TTY，会自动进入 line mode，适合管道或脚本验证：

```bash
printf '/mode write\n@write .tinycode/demo.txt|hello\ny\n/exit\n' | go run ./cmd/tiny-code --config configs/config.json
```

## Slash Commands

- `/help`
- `/clear`
- `/exit`
- `/model`
- `/mode`
- `/mode <read|write|plan|bypass>`
- `/tools`
- `/history`
- `/agent [name]`
- `/skill [name]`
- `/mcp [server|reconnect <server>|refresh]`
- `/init` — 分析代码库并生成/改进 `AGENTS.md`
- `/compact` — 压缩会话上下文为摘要
- `/memory [open]` — 查看已加载的 AGENTS.md；`open` 用 `$EDITOR` 打开项目级文件

## AGENTS.md

tiny-code 支持 AGENTS.md 工作区指令文件，两处可选位置都会加载并注入系统提示：

- `<项目根>/AGENTS.md` — 项目级约定（建议提交到仓库）
- `~/.tinycode/AGENTS.md` — 用户全局指令

- 每轮对话前重新读取，修改后无需重启即生效
- `/init` 让模型分析代码库（构建/测试命令、目录结构、约定）后写入项目级 AGENTS.md；文件已存在时会改进它。需要 `write` 模式
- `/memory` 查看两个文件的路径与内容，`/memory open` 在 `$EDITOR`（或 `VISUAL`）中编辑项目级文件

## Skills

在项目 `.tinycode/skills/<name>/SKILL.md` 或用户 `~/.tinycode/skills/<name>/SKILL.md`
放置技能定义（项目级同名覆盖用户级），格式：

```markdown
---
name: pdf-export
description: Export documents to PDF with correct page setup
---
Instructions the model follows when this skill matches the task...
```

- 启动时自动发现；可用技能列表会注入系统提示，模型通过 `skill` 工具按需加载全文
- `/skill` 列出全部技能，`/skill <name>` 查看单个技能详情
- 会话中途新增技能无需重启，下一次发现即生效

## MCP

MCP 服务器配置放在 `~/.tinycode/mcp.json`（用户级）和 `.tinycode/mcp.json`
（项目级，同名覆盖），支持 `{"mcpServers": {...}}` 包裹格式或裸对象格式：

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

- `command` 走 stdio 传输（子进程，换行分隔 JSON-RPC）；`url` 走 streamable HTTP 传输（支持 SSE 响应与 `Mcp-Session-Id` 会话）
- 连接失败的服务器不影响启动，状态可在 `/mcp` 查看，`/mcp reconnect <name>` 重连
- 服务器的工具注册为 `mcp__<server>__<tool>`（保留嵌套 JSON 参数），资源与提示模板分别通过 `mcp_read_resource`、`mcp_get_prompt` 工具访问
- 服务器侧工具列表变化后，`/mcp refresh` 重新发现并同步注册表

## 工具输入约定

当前原型支持通过输入前缀直接触发工具：

- `@list`
- `@read path/to/file`
- `@search keyword`
- `@write path|content`
- `@edit path|old|new`
- `!command` (如 `!git status`)
- `@subagent task`

说明：

- `@write` / `@edit` 会先生成 diff 预览，再通过 `y/n` 确认是否落盘
- `!` 前缀用于执行 shell 命令（如 `!ls`、`!git status`）
- shell 命令会按模式和 allowlist / denylist 校验
- 按 `Esc` 可中断当前流式请求或执行中的工具任务
- `/mode` 不仅会更新会话状态，也会同步更新本地工具的权限模式
