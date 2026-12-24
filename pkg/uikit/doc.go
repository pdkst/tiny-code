// Package uikit 是一套面向 coding agent 终端界面的通用组件 SDK。
//
// 目标读者是各类代码助手 TUI（会话流、工具执行卡、diff 展示、任务清单、
// 状态栏等），组件不绑定任何具体的会话/工具类型：入参一律是纯数据
// （字符串、宽度、状态、动画帧号），出参是带 ANSI 样式的字符串。
//
// 设计契约：
//
//   - 纯函数渲染：所有 View/渲染入口都是 (数据, frame) 的纯函数，不持锁、
//     不起 goroutine、不读全局状态。同样的输入永远得到同样的输出（动画帧
//     除外，帧号就是输入的一部分），调用方可以放心用"输出是否变化"做跳过
//     重绘的判断。
//   - 帧驱动动画：SDK 不内置定时器；调用方用自己的 tick（如 Bubble Tea 的
//     renderTick）递增帧号传进来即可获得 spinner、呼吸色、进度带头部动画。
//     frame 停止推进时画面自然静止，历史内容零成本。
//   - 宽度安全：所有单行组件保证显示宽度不超过给定宽度；CJK 宽字符与
//     ANSI 转义序列统一经 ansi.StringWidth 度量。传 width<=0 时组件退化为
//     自适应宽度，不 panic。
//   - 中文优先：动词标签、省略提示等默认文案使用中文（面向人的阅读体验），
//     全部可通过注册表/参数覆盖。
//
// 分层：
//
//   - 基础层（本包其余文件）：配色板 Palette、文本 Truncate/Elide、动画
//     Frame/Pulse、引导行 Leader、圆角盒 Box、徽章 Pill、进度条 Bar、
//     diff 渲染、渐变文字。无任何业务概念。
//   - 组件层：tools.go 的工具元数据注册表（图标/动词/配色/摘要提取，可
//     覆盖），card.go 的 ToolCard（含子任务方框变体与运行中动画）、
//     FileCard、ChangesCard、StartupPage（新窗口启动页），conversation.go
//     的会话流组件（UserMessage、AssistantMessage、ThinkingBlock、
//     ProcessFold、Separator、NoticeLine、SystemLine、ErrorLine、BusyLine），
//     以及 SelectList/Banner/StatusBar 等界面件。
//
// 一个典型的会话渲染器把每条历史行映射成上面的组件入参，把当前 tick
// 计数作为 frame 传入，就能得到与主流 coding agent 一致的阅读体验。
// 宿主 TUI 只做状态/数据适配（会话行 → 组件入参、宽度/点击热区换算），
// 不直接散写 lipgloss 视觉样式；视觉调整统一改本包组件与 Palette。
package uikit
