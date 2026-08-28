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
internal/app/app.go        → 组装 Runtime（config, logger, session, agent, tools）
internal/tui/tui.go        → Bubble Tea TUI 主循环
internal/agent/agent.go    → LLM agent 编排
internal/llm/              → provider 客户端（anthropic.go, openai.go）
internal/tools/            → file, shell, subAgent 工具 + 注册表
internal/config/config.go  → JSON 配置加载 + 环境变量覆盖
internal/safety/           → 基于模式的权限检查（read/write/plan/bypass）
internal/session/          → 历史记录持久化（.tinycode/）
internal/slash/            → slash 命令处理
internal/cli/              → CLI 参数解析 + 配置路径解析
pkg/types/version.go       → 版本号
```

## 关键约定

- **模式**：`read`（默认）→ `write` → `plan` → `bypass`，Shift+Tab 切换，`!` 前缀执行 shell
- **配置路径**：`--config` 指定或自动解析；开发时固定用 `configs/config.json`
- **会话数据**：存放在 `.tinycode/` 下（history, logs, cache, state），全部 gitignore
- **敏感文件**：`configs/config.json` 和 `configs/keys.json` 已 gitignore — 切勿提交真实凭证
- **非 TTY 环境**：自动回退到行模式，适合脚本/测试
