# AGENTS.md — tiny-code

## 项目简介

Go 编写的本地 TUI 代码助手（Bubble Tea 框架）。支持 Anthropic/OpenAI provider，内置文件/shell/subAgent 工具，会话持久化。

## 常用命令

```bash
# 运行（需要 TTY 才能完整启动 TUI）
go run ./cmd/tiny-code --config configs/config.json

# 管道/行模式运行（无 TTY 自动回退）
printf '/mode write\n@write .tinycode/demo.txt|hello\ny\n/exit\n' | go run ./cmd/tiny-code --config configs/config.json

# 构建
make build        # -> dist/tiny-code

# 测试
go test ./...                    # 全部
go test ./internal/config/       # 单个包
go test -run TestName ./...      # 单个测试

# 检查/格式化（无配置文件，用默认值）
go vet ./...
gofmt -l .
```

## 首次运行

```bash
cp configs/config.example.json configs/config.json
# 然后编辑：provider.type, provider.api_key, provider.base_url, model.name
```

也支持环境变量覆盖：`TINY_CODE_PROVIDER_TYPE`、`TINY_CODE_API_KEY`、`TINY_CODE_BASE_URL`、`TINY_CODE_MODEL`、`TINY_CODE_MODE`。

## 架构

```
cmd/tiny-code/main.go      → 入口，cli.Parse → app.Bootstrap → tui.Run
internal/app/app.go        → 组装 Runtime（config, logger, session, agent, tools, skill, mcp）
internal/tui/tui.go        → Bubble Tea TUI 主循环（render.go 共享会话渲染，card.go 工具/文件卡片，changes.go 工作区变更卡，float.go 右侧悬浮窗，linemode.go 无 TTY 行模式）
internal/agent/agent.go    → LLM agent 编排（含 /compact 用的 Compact）
internal/llm/              → provider 客户端（anthropic.go, openai.go）
internal/tools/            → file, shell, subAgent, skill, MCP 适配工具 + 注册表
internal/agentsmd/         → AGENTS.md 工作区指令发现与系统提示注入
internal/skill/            → SKILL.md 技能发现与 frontmatter 解析
internal/mcp/              → MCP 客户端（stdio + streamable HTTP 传输，工具/资源/提示发现）
internal/config/config.go  → JSON 配置加载 + 环境变量覆盖（含 keys/models/agents/mcp.json）
internal/safety/           → 基于模式的权限检查（read/write/plan/bypass）
internal/session/          → 历史记录持久化（.tinycode/）
internal/slash/            → slash 命令处理（含 /skill、/mcp、/init、/memory、/compact）
internal/cli/              → CLI 参数解析 + 配置路径解析
pkg/types/version.go       → 版本号
```

## 关键约定

- **模式**：`read`（默认）→ `write` → `plan` → `bypass`，Shift+Tab 切换，`!` 前缀执行 shell
- **悬浮窗**：`read_file`/`write_file`/`edit_file` 卡片固定单行（文件名 + 行数或 ±增删），点击（或空输入按 Enter）在右侧打开悬浮窗看内容/差异；sub-agent 回放同样走悬浮窗，两者互斥，Esc 或再点一次关闭；窗体逐行覆盖合成（float.go overlayRight），主 viewport 始终全宽、开关不重排不滚动
- **Agent 人设**：`/agent` 打开切换列表（或 `/agent <name>` 直接切换），定义存于 `~/.tinycode/agents.json`，当前选择随 config.json 持久化；sub_agent 工具以只读工具集在隔离上下文中执行委派任务
- **AGENTS.md**：`<项目根>/AGENTS.md`（项目级）+ `~/.tinycode/AGENTS.md`（用户全局）每轮注入系统提示，改动即时生效；`/init` 让模型分析代码库生成/改进项目级文件（需 write 模式），`/memory` 查看、`/memory open` 用 $EDITOR 编辑
- **会话压缩**：`/compact` 用 agent.Compact 把整段历史总结成一条 user 摘要消息（无工具调用）；显示层记为 `compact` 类型行，重新加载会话时 LinesToMessages 会还原为摘要
- **Skill**：`SKILL.md` 放在项目 `.tinycode/skills/<name>/` 或用户 `~/.tinycode/skills/<name>/`（项目同名覆盖用户），YAML frontmatter 只有 `name`/`description` 生效；技能列表注入系统提示，模型经 `skill` 工具加载全文；`/skill` 列出/查看
- **MCP**：服务器配置在 `~/.tinycode/mcp.json`（用户级）+ `.tinycode/mcp.json`（项目级覆盖），`command`（stdio）或 `url`（streamable HTTP）；工具注册为 `mcp__<server>__<tool>`，嵌套 JSON 参数经 `RawInputTool` 原样透传；连接失败不阻塞启动；`/mcp` 查看状态，`/mcp reconnect <name>`、`/mcp refresh` 管理连接与目录
- **配置路径**：`--config` 指定或自动解析；开发时固定用 `configs/config.json`
- **会话数据**：存放在 `.tinycode/` 下（history, logs, cache, state），全部 gitignore
- **敏感文件**：`configs/config.json` 和 `configs/keys.json` 已 gitignore — 切勿提交真实凭证
- **非 TTY 环境**：自动回退到行模式，适合脚本/测试
