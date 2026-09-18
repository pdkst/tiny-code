# tiny-code 整体优化方案（2026-09-18）

对标：Claude Code（官方 commands / interactive-mode 文档）、Codex CLI、Gemini CLI。

## 现状问题（全部经代码核实）

### 命令系统
- `/help` 只把命令名 join 成一行，无描述无分组（help.go helpOutput）。
- registry.Handle / CompletePublic 用硬编码 prefix map 路由（registry.go:73、95），每加带参命令要改三处。
- 别名（/h /q /quit /history /resume）作为独立条目混进补全与 Commands() 列表。
- 命令描述全英文，与中文 UI 割裂。
- 缺主流命令：/status /context /cost /export /copy /todos；缺自定义命令（Claude/Gemini/Codex 都有 .claude/commands 机制）。

### 交互 / UI
- busy 时 Enter 直接丢弃输入 → 无消息队列（Claude Code busy 排队）。
- 无输入历史召回（空输入 ↑↓ 被视口滚动占用；主流工具 ↑=历史）。
- `@` placeholder 宣称「引用文件」但没有文件补全，也没有 mention 注入。
- todo_write 工具存在但 TUI 完全不展示（无状态栏计数、无清单面板；Claude Code 有 Ctrl+T）。
- provider 不解析 usage → 无法 /context /cost（known gap）。
- Esc 无「双击清空输入」；无 Ctrl+L 重绘。
- tui.go 2186 行承载全部按键/overlay/补全逻辑，偏大。

### subagent（用户点名）
- sub_agent 人设固定英文 prompt、固定只读工具集，不能按任务选类型（Claude Code 有 agents 池 + subagent_type 自动/显式委派 + /agents 管理）。
- agents.json 只有 {name, description, prompt}，无工具范围/模型/来源，且只有用户级一处。

## 设计

### 1. 命令系统重构（批次1）
- Command 接口加 `Match(input) bool`：命令自报能否处理（消灭硬编码 prefix map）；Handle/CompletePublic 按此路由。
- 别名只作跳转，不出现在补全与 /help 主列表（/help 主名后括号标注）。
- 全部命令描述中文化；/help 分组渲染（会话/模型与模式/信息/扩展与项目/其他）+ 快捷键速查。
- 新别名：/reset→/new、/sessions→/session、/usage→/cost、/agents→/agent。
- 新命令：/status /context /cost /export /copy /todos（见批次4/6）。

### 2. subagent Claude 风格可切换（批次2，核心）
- AgentDef 扩展：`{name, description, prompt, tools[], model, source}`。
- 定义三来源合并（同名后者覆盖前者）：agents.json（用户，兼容存量）→ ~/.tinycode/agents/*.md → <项目>/.tinycode/agents/*.md。
  md 格式：frontmatter name/description/tools(逗号分隔)/model + 正文=系统提示。
- 主对话人设与 subagent 类型同池：/agent 切主对话；sub_agent 用 `subagent_type` 参数任选池中定义。
- sub_agent 工具：新增 subagent_type 参数；Description 动态拼接可用类型清单（TypesFunc）；未指定/未知类型回退内置 default（现行为）。
- runSubAgent 按 def 应用：prompt=def.Prompt；工具集=只读基集，def.tools 非空时按白名单过滤（仍强制剔除 sub_agent/task_output 防递归）；model=def.model 非空则覆盖。
- 系统提示注入「可用 subagent 类型」段落（app.go SystemPrompt 拼接，随定义即时生效）。
- TUI：sub_agent 卡与悬浮窗标题显示类型；/agent 浮层显示 描述+来源（内置/用户/项目），底部提示 Enter 切主对话人设。
- 发现带目录 mtime 缓存，定义改动即时生效（与 AGENTS.md 同哲学）。

### 3. 交互增强（批次3）
- 消息队列：busy 时 Enter 入队（system 行回显），doneMsg/errMsg 后逐条自动发送。
- 输入历史：空输入 ↑/↓ 召回/回翻（有内容时仍是滚动）；提交去重。
- Esc-Esc（<500ms）清空输入；Ctrl+L 重绘（tea.ClearScreen + applyLayout）。
- todo UI：Model 接入 TodoStore；状态栏右侧 ☑ 进行中/总数；Ctrl+T 浮层查看完整清单。
- /todos 命令（line mode 输出文本，TUI 打开同一浮层）。

### 4. usage 解析与用量命令（批次4）
- llm.Response 加 Usage{Input,Output}；anthropic 解析 message_start/message_delta 的 usage；openai 解析 chunk.usage。
- session.State 累计（持久化）；/context（消息数+累计 token+模型）、/cost（累计 in/out token）、/status（provider/model/agent/mode/workspace/会话/todo/MCP 概览）。
- 状态栏不加 token（保持简洁），用量进命令。

### 5. @ 文件补全 + mention 注入（批次5）
- 输入含 `@词`（非 @read/@write/@edit/@search/@list/@subagent 工具词）时，补全面板列工作区文件（walk 索引 + mtime 缓存，前缀/子串过滤，最多 20 条），Tab/Enter 应用。
- 发送时 agent.Run 解析非工具词 @path：读文件（≤8 个、每个 ≤400 行 16KB）以 `<file path>` 块注入 user 消息尾部。
- @ 工具前缀语义保留不变。

### 6. 自定义命令 + 导出（批次6）
- `<项目>/.tinycode/commands/*.md` + `~/.tinycode/commands/*.md`（项目覆盖同名）：frontmatter description + 正文模板，支持 $ARGUMENTS；启动扫描注册为 slash 命令（ActionSubmitPrompt 路径，与 /init 同管线）。
- /export [文件]：会话导出 Markdown（默认 .tinycode/exports/）；/copy：最后一条助手回复写系统剪贴板（pbcopy/wl-copy/xclip/clip.exe 检测，失败给出提示）。

### 7. 结构整理（批次7）
- tui.go 纯搬移拆出 overlay.go（浮层）、keys.go（按键）、complete.go（slash+@ 补全），不改逻辑。
- README/AGENTS.md 同步；全量 go test + go vet + pty 手测。

## 明确不做（本轮）
vim 模式、图片粘贴、/rewind 检查点、Ctrl+R 历史搜索、/theme 主题切换、模糊会话搜索 —— 记录于此，后续按需排期。
