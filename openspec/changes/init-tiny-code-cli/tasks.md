## 1. 项目骨架与依赖

- [ ] 1.1 使用 `tiny-code` 初始化 Go module，并建立 `cmd/`、`internal/`、`pkg/`、`configs/`、`.tinycode/` 基础目录
- [ ] 1.2 添加首版所需依赖，并确保包含 `bubbletea` 与基础样式库
- [ ] 1.3 创建默认 JSON 配置模板，包含 provider、model、mode、shell 白名单与黑名单字段
- [ ] 1.4 创建 `.tinycode/sessions`、`.tinycode/logs`、`.tinycode/cache`、`.tinycode/state` 初始化逻辑

## 2. CLI 与 TUI 启动链路

- [ ] 2.1 实现 `cmd/tiny-code/main.go` 入口与基础参数解析（help、version、config、workdir、mode）
- [ ] 2.2 实现最小 TUI 主循环，包含消息区、输入区、状态栏
- [ ] 2.3 实现 slash commands：`/help`、`/clear`、`/exit`、`/model`、`/mode`、`/tools`、`/history`
- [ ] 2.4 将用户输入、slash commands 和普通消息分流到对应处理逻辑
- [ ] 2.5 为 TUI 增加 `Esc` 中断当前流式生成或活动工具任务的处理逻辑

## 3. 配置、会话与状态管理

- [ ] 3.1 实现 JSON 配置加载，并支持命令行参数覆盖环境变量与配置文件
- [ ] 3.2 定义会话状态结构，保存消息历史、当前模式、模型信息和工作目录
- [ ] 3.3 在每轮交互后持久化会话快照到 `.tinycode/sessions/` 或 `.tinycode/state/`
- [ ] 3.4 为日志输出提供项目内落盘位置与基础日志接口

## 4. LLM Provider 抽象与流式输出

- [ ] 4.1 定义统一的 LLM 请求、响应和流式事件模型
- [ ] 4.2 实现 Anthropic HTTP Client，仅封装首版必需字段与流式解析
- [ ] 4.3 实现 OpenAI HTTP Client，仅封装首版必需字段与流式解析
- [ ] 4.4 将 Provider 流式事件接入 TUI，实现增量渲染 assistant 输出

## 5. 权限模式与本地工具

- [ ] 5.1 定义只读、可写、计划、不限四种权限模式及读/写/执行判定规则
- [ ] 5.2 实现工作目录边界校验与越界确认机制
- [ ] 5.3 实现 `read_file`、`list_files`、`glob_files`、`search_text` 工具
- [ ] 5.4 实现 `write_file` 与 `edit_file` 的 diff 生成、`y/n` 确认和落盘流程
- [ ] 5.5 实现 `run_shell` 工具，并接入 shell 白名单 / 黑名单校验与超时控制
- [ ] 5.6 实现 `subAgent` 工具，并确保其继承父会话的权限模式与工作目录限制

## 6. Agent 闭环与验收

- [ ] 6.1 实现“模型决定工具调用 → 执行工具 → 回传结果 → 继续响应”的最小 agent 循环
- [ ] 6.2 为工具调用记录输入、输出、耗时和状态，供调试与日志使用
- [ ] 6.3 跑通最小人工验证路径：启动 TUI、读取配置、发送模型请求、调用至少一个文件工具和一个 shell 工具
- [ ] 6.4 完善 README 或最小使用说明，说明如何配置 provider 与启动项目
