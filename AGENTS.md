# AGENTS.md — tinycode

## 项目简介

Go 编写的本地 TUI 代码助手（Bubble Tea 框架）。支持 Anthropic/OpenAI provider，内置文件/shell/subAgent 工具，会话持久化。

## 常用命令

```bash
# 运行（需要 TTY 才能完整启动 TUI）
go run ./cmd/tc --config configs/config.json

# 管道/行模式运行（无 TTY 自动回退）
printf '/mode write\n@write .tinycode/demo.txt|hello\ny\n/exit\n' | go run ./cmd/tc --config configs/config.json

# 构建
make build        # -> dist/tc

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

也支持环境变量覆盖：`TC_PROVIDER_TYPE`、`TC_API_KEY`、`TC_BASE_URL`、`TC_MODEL`、`TC_MODE`。

## 架构

```
cmd/tc/main.go      → 入口，cli.Parse → app.Bootstrap → tui.Run（--acp 时分流 acp.Run）
internal/app/app.go        → 组装 Runtime（config, logger, session, agent, tools, skill, mcp；slash provider 接线、subagent 类型目录、自定义命令加载）
internal/tui/tui.go        → Bubble Tea TUI 主循环（Model 状态、Update 分发、View、agent 启动/压缩）
internal/tui/keys.go       → 按键处理（普通键/输入历史/Enter/鼠标、忙碌消息队列）
internal/tui/overlay.go    → 浮层（会话/模式/模型/Provider/agent/待写入/todo）按键与渲染
internal/tui/complete.go   → 补全弹窗（slash 命令 + @文件 mention + $/¥ 技能 mention）
internal/tui/paste.go      → 剪贴板粘贴（Ctrl+V 图片/文本、文本一律成为附件、图片存 .tinycode/attachments）
internal/tui/render.go     → 共享会话渲染（主会话与 sub-agent 面板同一 renderConversation）
internal/tui/card.go       → 工具/文件卡片，changes.go 工作区变更卡，float.go 悬浮窗（文件右侧、sub-agent 居中），linemode.go 无 TTY 行模式，theme.go 集中配色/状态栏/欢迎横幅
internal/agent/agent.go    → LLM agent 编排（@文件/$技能 mention 展开、/compact 用的 Compact、subagent 类型解析）
internal/llm/              → provider 客户端（anthropic.go, openai.go，均解析流式 usage 供 /cost /context）
internal/tools/            → file, shell, subAgent, skill, MCP 适配工具 + 注册表（With/Without 白名单裁剪）
internal/agentsmd/         → AGENTS.md 工作区指令发现与系统提示注入
internal/skill/            → SKILL.md 技能发现与 frontmatter 解析
internal/memory/           → 持久化记忆条目（双层目录发现、frontmatter 解析、save/delete/search、系统提示索引）
internal/mcp/              → MCP 客户端（stdio + streamable HTTP 传输，工具/资源/提示发现）
internal/acp/              → ACP 服务端（Agent Client Protocol，--acp 启动；stdio ndjson JSON-RPC，Zed 等编辑器接入）
internal/config/config.go  → JSON 配置加载 + 环境变量覆盖（含 keys/models/agents.json）；agentfile.go 发现 agents/*.md 定义池
internal/safety/           → 基于模式的权限检查（read/write/plan/bypass）
internal/session/          → 历史记录持久化（.tinycode/）+ ExportMarkdown 会话导出
internal/slash/            → slash 命令（Match 自路由、/help 分组渲染、status/todos/export/cost、custom.go 自定义命令）
internal/cli/              → CLI 参数解析 + 配置路径解析
pkg/types/version.go       → 版本号
pkg/uikit/                 → 通用 coding-agent 终端组件 SDK（调色板/动画帧/spinner/引导行/圆角盒/徽章/进度条/diff/渐变；ToolCard/FileCard/ChangesCard/SelectList/Banner/StatusBar；conversation.go 会话流组件 UserMessage/AssistantMessage/ThinkingBlock/ProcessFold/NoticeLine/SystemLine/ErrorLine/BusyLine/Separator；markdown.go 带缓存 Markdown 渲染器；工具图标-动词-摘要注册表可覆盖）
```

## 关键约定

- **UI SDK（pkg/uikit）**：会话渲染组件一律基于 `pkg/uikit` 而不是散写 lipgloss——所有组件是 `(数据, frame)` 纯函数，动画由调用方 tick 递增 frame 驱动（spinner/呼吸色/进度条游标），frame 停止画面静止、历史零成本；输出确定性可比较（跳过重绘依赖此契约）。工具图标/中文动词/配色/摘要提取在 uikit 注册表（SetToolMeta/SetToolSummary 可覆盖，MCP 等自定义工具也走这里）；tui 侧 render.go/card.go/changes.go/theme.go 只是「会话行 → SDK 入参」的适配层，不直接写会话视觉样式。会话流统一对齐网格：`SessionIndent`（2 列）放图标、正文从第 4 列（`SessionContentStart`）开始，用户消息、思考正文、assistant 结论、工具卡、工作区变更卡都遵循，宿主不再额外加缩进。流式思考头部展开态用旋转 spinner（历史行仍是灰点 ▾），运行中子任务卡帧 0 渲染 `⟳ 运行中` 保证与旧静态样式兼容
- **模式**：`read`（默认）→ `write` → `plan` → `bypass`，Shift+Tab 切换，`!` 前缀执行 shell
- **命令系统**：每个命令实现 `Match(input)` 自报前缀（registry 无硬编码路由表）；别名经 registry 跳转不出现在补全主列表；命令描述中文，`/help` 分组渲染（未注册命令自动跳过，帮助表可先落地）；新命令在 registry.go NewRegistry 注册 + 自建文件，带参数命令用 `matchName` 实现 Match
- **补全**：一个弹窗三种 flavor（complete.go completionKind）——`/` 前缀走 slash registry，`@词`（非 @read 等工具词）走工作区文件补全（5s 缓存 walk），行首/空白后 `$词` 或 `¥词`（中文输入法 Shift+4）走技能补全（skill.Discover 5s 缓存，按 name 子串匹配，Display 为 `$name`，选中插入「原符号+name+空格」，无匹配即关闭弹窗）；Tab/↑↓ 选择（Tab 把选中项写入输入框；Enter 对不接受参数的 slash 命令直接执行，不再先写入输入框；带参数/可选参数命令、文件与技能补全的 Enter 仍只写入输入框并关闭弹窗等待继续输入；slash 命令完整填入时自动关闭弹窗）；发送时 agent.Run 把 `@路径` 展开为带文件内容的引用块（≤8 个、每个 ≤400 行/16KB，相对路径按 workspace 解析），把 `$name`/`¥name` 中能匹配到技能的 token 展开为 `[引用技能 <name>]…[/引用技能]` 块（技能正文复用 16KB/400 行截断，同技能去重，≤4 个；未知名字如 `$100` 原样忽略不报错）
- **交互**：忙碌时 Enter 入消息队列（doneMsg 后逐条自动发送，errMsg/中断只提示不触发）；空输入 ↑/↓ 翻输入历史（有内容时滚动视口）；双击 Esc 清空输入与附件；Ctrl+L 重绘；Ctrl+T 打开任务清单浮层（状态栏同步显示 ☑ n/m 徽章，数据来自 tools.TodoStore，tui.Run 注入）；**粘贴/附件**：Ctrl+V 异步读剪贴板（macOS 用 osascript 取 PNGf/TIFF→sips 转 PNG，pbpaste 取文本；Linux wl-paste/xclip 同理），先图片后文本；图片存 `<workspace>/.tinycode/attachments/paste-*.png` 并把路径记入 `session.Line.Images`（渲染为 `[Image #N]` 标记），任何粘贴文本一律成为 `[Pasted text #N +M lines]` 附件（终端 bracketed paste 同规则；空 bracketed paste 视作 GUI 图片粘贴回退读剪贴板）；粘贴附件直接作为行内占位符嵌在输入框 value 里（input.go 的 `attachmentMarkerRe`，与已知 `$skill`/`¥skill` 同为 141 紫色 token），不再显示独立附件条；左右箭头一次跨过整个 token，Backspace/Delete 整块删除 token 并同步 `attachments`，发送时 `plainInputValue` 剥离占位符、附件照常走 `RunWithAttachments`；发送时图片路径交给 `agent.RunWithAttachments`（agent 读盘转 base64，≤4 张/每张≤10MB，Anthropic 发 image base64 block、OpenAI 发 image_url data URL），粘贴文本以 `[Pasted text #N +M lines]…[/Pasted text #N]` 原样追加在 @/$ 展开之后（不扫描其内部 @/$ token），会话重载时 `LinesToMessages` 按图片路径重新读入 base64；会话区渲染用 `compactPastedBlocks` 把粘贴文本块折叠成 `[Pasted text #N +M lines]` 标记（完整内容仍保存并发送给模型）；输入框里已知 `$skill`/`¥skill` 提及与粘贴附件占位符均为原子元素：左右箭头跨过整个 token，Backspace/Delete 一次删除整个 token（技能含尾随空格）
- **思考与过程折叠**：每轮对话按 `user`/`slash`/`clear`/`compact` 边界分段；轮内最后一个位于最后 `tool` 之后且正文非空的 `assistant` 行视为最终结论，渲染在总折叠之外；其余中间思考/输出/工具卡收进「执行过程 · 思考 N · 输出 N · 工具 N」总折叠（`expandedProcess[起始行]` 显式覆盖，默认仅运行中展开、执行结束即折叠并清除运行期覆盖，手动展开仍可查看）。思考块默认折叠（`expandedThinking` absent=false），标题「▸ 思考 · 持续了 N 秒」（时长记在 assistant 行的 Duration，重载会话仍在）；点击标题、空输入按 Enter 先展开过程折叠再展开思考；回答开始不再自动展开中间内容，子 Agent 回放面板复用同一分组渲染
- **会话卡片**：工具卡用中文动词标签（终端/读取/写入/编辑/搜索/子任务…，未知工具如 mcp__* 保留原名），文件卡固定单行只显示文件名与行数/±diffstat（+N 黄绿、−N 红），点击整卡在右侧悬浮窗看内容；执行时长、统计与状态均紧凑跟在左侧摘要末尾（`LeftRow`，不再用中缝 `···` 分隔符或右对齐区），文件卡的行数/±diffstat 统计项排在时长之前、左侧摘要之后（`ToolCard.headerRow`），sub_agent 卡摘要带 `类型 · 任务` 并外加圆角方框突出（运行中橙/失败红/完成紫），task_output 收取报告的行以**同一个 agent 身份**渲染（同名同框同摘要，点击/Enter 打开同一个回放模态框，不平铺进对话）；回合结束追加「工作区变更」汇总卡（`changes` 行，LinesToMessages 跳过、不入 LLM 上下文）
- **启动页**：空会话（新窗口）时视口内渲染居中启动页（uikit.StartupPage：两行块状渐变字标 + 标语/版本 + 人设/模型/模式/工作区信息条 + 「快速开始」快捷键面板 + 底部引导语），会话出现第一条消息后自动消失
- **悬浮窗**：`read_file`/`write_file`/`edit_file` 卡片固定单行只显示文件名 + 行数或 ±增删（+N 黄绿、−N 红），不再原地展开；点击卡片任意位置在右侧打开悬浮窗看内容/差异，再点一次或 Esc 关闭；sub-agent 回放改为**居中悬浮方框**盖在对话上方（宽约 4/5 终端、上下各留一行对话，标题带 subagent 类型与运行状态，右上角 ✕ 或 Esc 关闭，再点一次卡片同样关闭，框内点击/滚轮作用于回放、框外对话照常可点），与文件悬浮窗互斥；文件窗走 overlayRight 右侧合成、sub 窗走 overlayCentered 居中合成（float.go），主 viewport 始终全宽、开关不重排不滚动
- **Agent 人设与类型池**：`/agent` 打开选择浮层（或 `/agent <name>` 直接切换，选择随 config.json 持久化），同一池子兼任 sub_agent 的 `subagent_type`；定义三来源合并（同名后者覆盖）：`~/.tinycode/agents.json`（存量）→ `~/.tinycode/agents/*.md` → `<项目>/.tinycode/agents/*.md`（md 格式：frontmatter description/tools/model + 正文=系统提示，name 取文件名，Source 标注 builtin/user/project）；配置每轮重读，改动即时生效
- **后台子任务**：`sub_agent` 默认异步派发（`run_in_background=false` 才阻塞等待），立即返回任务 id，主流程继续、可并发派发多个；`subagent_type` 按类型池选执行者（prompt/tools 白名单/model 覆盖；白名单仍强制剔除 sub_agent/task_output/写工具）；报告经 `task_output` 收取（缺省等待唯一运行中任务，timeout_sec 分段等待，最长 120s）；派发瞬间主对话即出现「⟳ 运行中」卡片（完成后换正式工具卡），点击打开居中悬浮方框实时观看流程，回合结束后台任务继续流式更新、完成时追加提示行；行↔面板关联经 `session.Line.SubAgentID` 持久化（task_output 行按输入 task_id 关联；旧会话从派发输出提取 id、同步行用 `hist:<行号>` 兜底，relinkSubLines 行数变化时重建）；运行结束（同步 toolMsg 落行、异步 done/error 事件）把面板全部节点轨迹快照进派发行的 `session.Line.SubTrace`（增量落盘经 Manager.SetSubTrace，LinesToMessages 跳过不入 LLM 上下文），重载后点击从 SubTrace 完整还原回放所有节点（seedSubPaneFromHistory，旧会话无轨迹时回退任务+报告两条假行）；后台运行独立于派发时的工具超时（自带 10 分钟上限），Esc 中断主流程会一并取消（agent.go StartBackground 绑定、tools/subagent.go 任务注册表）
- **端点模型拉取**：`/models` 异步请求当前 provider 的 `/models` 端点（`llm.ListModels`：anthropic 走 `/v1/models` after_id 翻页，openai 兼容走 `GET /models`；一次性拉取不走 DynamicClient、不动 Client 接口），浮层展示实时列表（loading/错误态），Enter 切换当前模型（与 /model 相同的 SaveConfigToDisk 持久化路径）；`/models save` 把结果按 ID 去重合并进 `~/.tinycode/models.json`（静态清单条目优先；端点不提供 thinking/vision 标志故留零值，由 CurrentModel 零值回退兜底）
- **用量统计**：llm 各 provider 解析流式 usage（anthropic message_start/message_delta；openai 终帧 chunk.usage）→ agent 累计到 session.State（UsageIn/UsageOut/Requests，内存级不持久化）；`/cost`（别名 /usage）`/context` `/status` 经 slash.SetRuntimeInfoProvider 读取展示
- **AGENTS.md**：`<项目根>/AGENTS.md`（项目级）+ `~/.tinycode/AGENTS.md`（用户全局）每轮注入系统提示，改动即时生效；`/init` 让模型分析代码库生成/改进项目级文件（需 write 模式），`/memory` 查看、`/memory open` 用 $EDITOR 编辑
- **会话压缩**：`/compact` 用 agent.Compact 把整段历史总结成一条 user 摘要消息（无工具调用）；显示层记为 `compact` 类型行，重新加载会话时 LinesToMessages 会还原为摘要
- **自定义命令**：`<项目>/.tinycode/commands/*.md` + `~/.tinycode/commands/*.md`（项目同名覆盖），frontmatter description + 正文模板（$ARGUMENTS 替换命令后参数，无参数保留占位符）；启动时 slash.LoadCustomCommands 注册为 PromptCommand，走 ActionSubmitPrompt 管线（同 /init），内置命令不可被覆盖
- **Skill**：`SKILL.md` 放在项目 `.agents/skills/<name>/`、`.tinycode/skills/<name>/` 或用户 `~/.agents/skills/<name>/`、`~/.tinycode/skills/<name>/`（扫描顺序 user .agents → user .tinycode → project .agents → project .tinycode，后者同名覆盖前者；跟随符号链接目录），YAML frontmatter 只有 `name`/`description` 生效；技能列表注入系统提示，模型经 `skill` 工具加载全文；`/skill` 列出/查看
- **记忆**：跨会话事实条目存项目 `.tinycode/memory/<name>.md` 或用户 `~/.tinycode/memory/`（项目同名覆盖用户），frontmatter `name`/`description`/`type`（user/feedback/project/reference）+ 正文；`memory` 工具始终注册（action=list/read/search/save/delete，save 默认项目级、`scope=user` 存用户级，name 限 slug 防穿越），索引摘要每轮注入系统提示（改动即时生效，无落盘索引文件）；`/memories` 列出、`/memories open <名>` 用 $EDITOR 编辑（复用 ActionEditMemory）、`/memories delete <名>` 删除；与 `/memory`（AGENTS.md 工作区指令）互不相干
- **MCP**：服务器配置在 `~/.tinycode/mcp.json`（用户级）+ `.tinycode/mcp.json`（项目级覆盖），`command`（stdio）或 `url`（streamable HTTP）；工具注册为 `mcp__<server>__<tool>`，嵌套 JSON 参数经 `RawInputTool` 原样透传；连接失败不阻塞启动；`/mcp` 查看状态，`/mcp reconnect <name>`、`/mcp refresh` 管理连接与目录
- **ACP**：`--acp` 以 Agent Client Protocol（protocolVersion 1，stdio ndjson JSON-RPC，自研实现仿 mcp/transport 先例）替代 TUI，供 Zed 等编辑器接入（`agent.custom_servers` 配 `command: dist/tc, args: ["--acp"]`）；stdout 只出协议帧（日志走文件、横幅走 stderr）；实现 initialize / session/new / session/load（Lines 重放为 user/thought/message chunk 与 tool 卡、经 LinesToMessages 重建上下文）/ session/prompt / session/cancel / session/set_mode，声明 loadSession 能力；事件映射——emit 文本→`agent_message_chunk`、`\x00thinking:`→`agent_thought_chunk`、`\x00subagent:`→每任务一张 `tool_call` 卡、onTool→`tool_call`（name→kind：read/search/edit/delete/execute/fetch/think）、todo_write 后→`plan`；PendingWrite 走 ACP 权限流——`IsNew||bypass` 直接落盘，否则发 diff `tool_call(pending)` + `session/request_permission`（allow/reject）后 `runner.Continue` 续跑；持久化对齐 TUI（user 行→首条消息重命名+PersistCurrent→回合末 assistant 行+PersistCurrent）；客户端断开时 onDrain 先取消在途 run、再等请求 goroutine 写完响应退出
- **配置路径**：`--config` 指定或自动解析；开发时固定用 `configs/config.json`
- **会话数据**：存放在 `.tinycode/` 下（history, logs, cache, state），全部 gitignore
- **敏感文件**：`configs/config.json` 和 `configs/keys.json` 已 gitignore — 切勿提交真实凭证
- **非 TTY 环境**：自动回退到行模式，适合脚本/测试
