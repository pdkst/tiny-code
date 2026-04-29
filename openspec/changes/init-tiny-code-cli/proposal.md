## Why

当前目录下的 `tiny-code` 还是空项目，缺少可运行的 Go 项目骨架、TUI 入口、模型接入、权限模式和本地工具执行闭环。现在先把最小可运行版本的结构和约束定义清楚，可以避免后续在交互方式、权限边界和配置格式上反复返工。

## What Changes

- 初始化 `tiny-code` Go module 与基础目录结构
- 增加最小可运行的 TUI 入口，支持多轮输入、流式输出区域和基础状态展示
- 增加基于 HTTP 的 Anthropic / OpenAI Provider 封装，通过 JSON 配置切换模型参数
- 增加会话持久化目录 `.tinycode/` 及默认配置文件生成逻辑
- 增加 Claude 风格的权限模式控制：只读、可写、计划、不限
- 增加本地工具闭环：读文件、列目录、搜索、生成 diff、确认写入、执行 shell
- 增加 `subAgent` 工具，用于发起受控的子任务执行与结果回传
- 增加 TUI 内的 `Esc` 中断操作，用于取消当前执行中的流式生成或工具任务
- 增加 shell 白名单 / 黑名单配置与工作目录边界限制
- 明确首版不包含 Git 集成能力

## Capabilities

### New Capabilities
- `interactive-tui-session`: 提供接近 Claude Code 的最小 TUI 会话能力，包括输入、消息展示、状态栏和 slash commands
- `provider-configured-llm`: 通过 JSON 配置接入 Anthropic 与 OpenAI，并以统一接口完成请求发送与流式响应处理
- `permissioned-local-tools`: 提供受权限模式约束的本地文件、shell 与 `subAgent` 工具能力，写操作先展示 diff 再确认
- `interruptible-session-control`: 提供会话内的中断控制能力，支持用户通过 `Esc` 取消当前执行中的生成或工具任务
- `project-state-persistence`: 在 `.tinycode/` 下持久化会话、日志、缓存、状态，并生成默认配置文件

### Modified Capabilities

## Impact

- 新增 Go 项目骨架、内部模块目录和默认配置模板
- 引入 TUI 依赖与 HTTP 请求实现
- 增加会话状态、权限控制、工具调用、中断控制与持久化逻辑
- 首版接口与目录布局会成为后续功能扩展的基础约束
