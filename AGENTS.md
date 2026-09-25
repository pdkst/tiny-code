# AGENTS.md — litecode

## 项目简介

Go 编写的本地 TUI 代码助手（Bubble Tea 框架）。支持 Anthropic/OpenAI provider，内置文件/shell/subAgent 工具，会话持久化。

## 常用命令

```bash
# 运行（需要 TTY 才能完整启动 TUI）
go run ./cmd/litecode --config configs/config.json

# 管道/行模式运行（无 TTY 自动回退）
printf '/mode write\n@write .litecode/demo.txt|hello\ny\n/exit\n' | go run ./cmd/litecode --config configs/config.json

# 构建
make build        # -> dist/litecode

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

也支持环境变量覆盖：`LITECODE_PROVIDER_TYPE`、`LITECODE_API_KEY`、`LITECODE_BASE_URL`、`LITECODE_MODEL`、`LITECODE_MODE`。

## 架构

```
cmd/litecode/main.go      → 入口，cli.Parse → app.Bootstrap → tui.Run
internal/app/app.go        → 组装 Runtime（config, logger, session, agent, tools, skill, mcp；slash provider 接线、subagent 类型目录、自定义命令加载）
internal/tui/tui.go        → Bubble Tea TUI 主循环（Model 状态、Update 分发、View、agent 启动/压缩）
internal/tui/keys.go       → 按键处理（普通键/输入历史/Enter/鼠标、忙碌消息队列）
internal/tui/overlay.go    → 浮层（会话/模式/模型/Provider/agent/待写入/todo）按键与渲染
internal/tui/complete.go   → 补全弹窗（slash 命令 + @文件 mention）
internal/tui/render.go     → 共享会话渲染（主会话与 sub-agent 面板同一 renderConversation）
internal/tui/card.go       → 工具/文件卡片，changes.go 工作区变更卡，float.go 悬浮窗（文件右侧、sub-agent 居中），linemode.go 无 TTY 行模式，theme.go 集中配色/状态栏/欢迎横幅
internal/agent/agent.go    → LLM agent 编排（@mention 展开、/compact 用的 Compact、subagent 类型解析）
internal/llm/              → provider 客户端（anthropic.go, openai.go，均解析流式 usage 供 /cost /context）
internal/tools/            → file, shell, subAgent, skill, MCP 适配工具 + 注册表（With/Without 白名单裁剪）
internal/agentsmd/         → AGENTS.md 工作区指令发现与系统提示注入
internal/skill/            → SKILL.md 技能发现与 frontmatter 解析
internal/mcp/              → MCP 客户端（stdio + streamable HTTP 传输，工具/资源/提示发现）
internal/config/config.go  → JSON 配置加载 + 环境变量覆盖（含 keys/models/agents.json）；agentfile.go 发现 agents/*.md 定义池
internal/safety/           → 基于模式的权限检查（read/write/plan/bypass）
internal/session/          → 历史记录持久化（.litecode/）+ ExportMarkdown 会话导出
internal/slash/            → slash 命令（Match 自路由、/help 分组渲染、status/todos/export/cost、custom.go 自定义命令）
internal/cli/              → CLI 参数解析 + 配置路径解析
pkg/types/version.go       → 版本号
pkg/uikit/                 → 通用 coding-agent 终端组件 SDK（调色板/动画帧/spinner/引导行/圆角盒/徽章/进度条/diff/渐变；ToolCard/FileCard/ChangesCard/SelectList/Banner/StatusBar；工具图标-动词-摘要注册表可覆盖）
```

## 关键约定

- **UI SDK（pkg/uikit）**：会话渲染组件一律基于 `pkg/uikit` 而不是散写 lipgloss——所有组件是 `(数据, frame)` 纯函数，动画由调用方 tick 递增 frame 驱动（spinner/呼吸色/进度条游标），frame 停止画面静止、历史零成本；输出确定性可比较（跳过重绘依赖此契约）。工具图标/中文动词/配色/摘要提取在 uikit 注册表（SetToolMeta/SetToolSummary 可覆盖，MCP 等自定义工具也走这里）；tui 侧 card.go/theme.go/changes.go 只是「会话行 → SDK 入参」的适配层。流式思考头部展开态用旋转 spinner（历史行仍是灰点 ▾），运行中子任务卡帧 0 渲染 `⟳ 运行中` 保证与旧静态样式兼容
- **模式**：`read`（默认）→ `write` → `plan` → `bypass`，Shift+Tab 切换，`!` 前缀执行 shell
- **命令系统**：每个命令实现 `Match(input)` 自报前缀（registry 无硬编码路由表）；别名经 registry 跳转不出现在补全主列表；命令描述中文，`/help` 分组渲染（未注册命令自动跳过，帮助表可先落地）；新命令在 registry.go NewRegistry 注册 + 自建文件，带参数命令用 `matchName` 实现 Match
- **补全**：一个弹窗两种 flavor（complete.go completionKind）——`/` 前缀走 slash registry，`@词`（非 @read 等工具词）走工作区文件补全（5s 缓存 walk，Tab/↑↓ 选择）；发送时 agent.Run 把 `@路径` 展开为带文件内容的引用块（≤8 个、每个 ≤400 行/16KB，相对路径按 workspace 解析）
- **交互**：忙碌时 Enter 入消息队列（doneMsg 后逐条自动发送，errMsg/中断只提示不触发）；空输入 ↑/↓ 翻输入历史（有内容时滚动视口）；双击 Esc 清空输入；Ctrl+L 重绘；Ctrl+T 打开任务清单浮层（状态栏同步显示 ☑ n/m 徽章，数据来自 tools.TodoStore，tui.Run 注入）
- **思考显示**：zcode 风格——思考块默认展开、内容直接可读，标题「思考 · 持续了 N 秒」（时长记在 assistant 行的 Duration，重载会话仍在）；点击标题或空输入按 Enter 折叠；回答开始不自动折叠（推理型模型的叙述多在 reasoning 里）
- **会话卡片**：工具卡用中文动词标签（终端/读取/写入/编辑/搜索/子任务…，未知工具如 mcp__* 保留原名），文件卡显示 ±diffstat 并按点击区域分流（文件名区开悬浮窗、其余原地展开）；执行时长跟在左侧摘要末尾（不再放进右侧对齐区，右区只留状态 ✓/✕ 与展开提示），sub_agent 卡摘要带 `类型 · 任务` 并外加圆角方框突出（运行中橙/失败红/完成紫），task_output 收取报告的行以**同一个 agent 身份**渲染（同名同框同摘要，点击/Enter 打开同一个回放模态框，不平铺进对话）；回合结束追加「工作区变更」汇总卡（`changes` 行，LinesToMessages 跳过、不入 LLM 上下文）
- **悬浮窗**：`read_file`/`write_file`/`edit_file` 卡片显示文件名 + 行数或 ±增删，仍可原地展开/收起；点击卡片左侧文件名区在右侧打开悬浮窗看内容/差异，点击其余区域（及展开后的正文行）切换原地展开；sub-agent 回放改为**居中悬浮方框**盖在对话上方（宽约 4/5 终端、上下各留一行对话，标题带 subagent 类型与运行状态，右上角 ✕ 或 Esc 关闭，再点一次卡片同样关闭，框内点击/滚轮作用于回放、框外对话照常可点），与文件悬浮窗互斥；文件窗走 overlayRight 右侧合成、sub 窗走 overlayCentered 居中合成（float.go），主 viewport 始终全宽、开关不重排不滚动
- **Agent 人设与类型池**：`/agent` 打开选择浮层（或 `/agent <name>` 直接切换，选择随 config.json 持久化），同一池子兼任 sub_agent 的 `subagent_type`；定义三来源合并（同名后者覆盖）：`~/.litecode/agents.json`（存量）→ `~/.litecode/agents/*.md` → `<项目>/.litecode/agents/*.md`（md 格式：frontmatter description/tools/model + 正文=系统提示，name 取文件名，Source 标注 builtin/user/project）；配置每轮重读，改动即时生效
- **后台子任务**：`sub_agent` 默认异步派发（`run_in_background=false` 才阻塞等待），立即返回任务 id，主流程继续、可并发派发多个；`subagent_type` 按类型池选执行者（prompt/tools 白名单/model 覆盖；白名单仍强制剔除 sub_agent/task_output/写工具）；报告经 `task_output` 收取（缺省等待唯一运行中任务，timeout_sec 分段等待，最长 120s）；派发瞬间主对话即出现「⟳ 运行中」卡片（完成后换正式工具卡），点击打开居中悬浮方框实时观看流程，回合结束后台任务继续流式更新、完成时追加提示行；行↔面板关联经 `session.Line.SubAgentID` 持久化（task_output 行按输入 task_id 关联；旧会话从派发输出提取 id、同步行用 `hist:<行号>` 兜底，relinkSubLines 行数变化时重建）；运行结束（同步 toolMsg 落行、异步 done/error 事件）把面板全部节点轨迹快照进派发行的 `session.Line.SubTrace`（增量落盘经 Manager.SetSubTrace，LinesToMessages 跳过不入 LLM 上下文），重载后点击从 SubTrace 完整还原回放所有节点（seedSubPaneFromHistory，旧会话无轨迹时回退任务+报告两条假行）；后台运行独立于派发时的工具超时（自带 10 分钟上限），Esc 中断主流程会一并取消（agent.go StartBackground 绑定、tools/subagent.go 任务注册表）
- **用量统计**：llm 各 provider 解析流式 usage（anthropic message_start/message_delta；openai 终帧 chunk.usage）→ agent 累计到 session.State（UsageIn/UsageOut/Requests，内存级不持久化）；`/cost`（别名 /usage）`/context` `/status` 经 slash.SetRuntimeInfoProvider 读取展示
- **AGENTS.md**：`<项目根>/AGENTS.md`（项目级）+ `~/.litecode/AGENTS.md`（用户全局）每轮注入系统提示，改动即时生效；`/init` 让模型分析代码库生成/改进项目级文件（需 write 模式），`/memory` 查看、`/memory open` 用 $EDITOR 编辑
- **会话压缩**：`/compact` 用 agent.Compact 把整段历史总结成一条 user 摘要消息（无工具调用）；显示层记为 `compact` 类型行，重新加载会话时 LinesToMessages 会还原为摘要
- **自定义命令**：`<项目>/.litecode/commands/*.md` + `~/.litecode/commands/*.md`（项目同名覆盖），frontmatter description + 正文模板（$ARGUMENTS 替换命令后参数，无参数保留占位符）；启动时 slash.LoadCustomCommands 注册为 PromptCommand，走 ActionSubmitPrompt 管线（同 /init），内置命令不可被覆盖
- **Skill**：`SKILL.md` 放在项目 `.litecode/skills/<name>/` 或用户 `~/.litecode/skills/<name>/`（项目同名覆盖用户），YAML frontmatter 只有 `name`/`description` 生效；技能列表注入系统提示，模型经 `skill` 工具加载全文；`/skill` 列出/查看
- **MCP**：服务器配置在 `~/.litecode/mcp.json`（用户级）+ `.litecode/mcp.json`（项目级覆盖），`command`（stdio）或 `url`（streamable HTTP）；工具注册为 `mcp__<server>__<tool>`，嵌套 JSON 参数经 `RawInputTool` 原样透传；连接失败不阻塞启动；`/mcp` 查看状态，`/mcp reconnect <name>`、`/mcp refresh` 管理连接与目录
- **配置路径**：`--config` 指定或自动解析；开发时固定用 `configs/config.json`
- **会话数据**：存放在 `.litecode/` 下（history, logs, cache, state），全部 gitignore
- **敏感文件**：`configs/config.json` 和 `configs/keys.json` 已 gitignore — 切勿提交真实凭证
- **非 TTY 环境**：自动回退到行模式，适合脚本/测试
