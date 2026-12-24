package uikit

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// plain 剥掉 ANSI 样式码，便于对内容做子串断言。
var ansiRe = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func plain(s string) string { return ansiRe.ReplaceAllString(s, "") }

// TestMain 强制 256 色档：go test 无 TTY 时 lipgloss 会降级为无色，动画
// 与配色断言需要确定性的样式输出。
func TestMain(m *testing.M) {
	lipgloss.SetColorProfile(termenv.ANSI256)
	os.Exit(m.Run())
}

// colorIndex 返回 c 在色带中的下标（-1 = 不在带内）。
func colorIndex(c Color, ramp []Color) int {
	for i, r := range ramp {
		if r == c {
			return i
		}
	}
	return -1
}

// --- animate ---

func TestFrameCyclesAndSparkStartsAtRefresh(t *testing.T) {
	if got := Frame(0, FramesSpark); got != "⟳" {
		t.Fatalf("frame 0 of spark should be ⟳, got %q", got)
	}
	if Frame(len(FramesDots), FramesDots) != Frame(0, FramesDots) {
		t.Fatal("Frame should cycle through the group")
	}
	if Frame(-3, FramesDots) != "⠋" {
		t.Fatal("negative seq should clamp to first frame")
	}
}

func TestPulsePingPongs(t *testing.T) {
	// n=5：一个往复周期是 8 步（01234321），端点不跳变。
	seq := []int{}
	for i := 0; i < 8; i++ {
		c := Pulse(i, 1, RampWarn)
		seq = append(seq, colorIndex(c, RampWarn))
	}
	want := []int{0, 1, 2, 3, 4, 3, 2, 1}
	for i := range want {
		if seq[i] != want[i] {
			t.Fatalf("pulse seq %v, want %v", seq, want)
		}
	}
	if Pulse(9, 1, []Color{"214"}) != Color("214") {
		t.Fatal("single-color ramp should be constant")
	}
}

func TestCycleWords(t *testing.T) {
	words := []string{"a", "b"}
	if Cycle(0, 4, words) != "a" || Cycle(4, 4, words) != "b" || Cycle(8, 4, words) != "a" {
		t.Fatal("Cycle should rotate words every period frames")
	}
}

// --- text ---

func TestTruncateWidthAware(t *testing.T) {
	if got := Truncate("hello", 10); got != "hello" {
		t.Fatalf("short string untouched: %q", got)
	}
	if got := Truncate("你好世界", 5); Width(got) > 5 || !strings.HasPrefix(got, "你好") {
		t.Fatalf("CJK truncate exceeds width: %q (width %d)", got, Width(got))
	}
	ansi := "\x1b[31mred\x1b[0m and more"
	if got := Truncate(ansi, 5); Width(got) > 5 {
		t.Fatalf("ANSI-aware truncate exceeds width: %q", got)
	}
}

func TestElideMiddleKeepsHeadAndTail(t *testing.T) {
	got := ElideMiddle("/long/prefix/and/deep/name.go", 15)
	if Width(got) > 15 || !strings.HasPrefix(got, "/long") || !strings.HasSuffix(got, ".go") {
		t.Fatalf("elide middle should keep head/tail: %q", got)
	}
	if got := ElideMiddle("短", 10); got != "短" {
		t.Fatalf("short input untouched: %q", got)
	}
}

func TestTruncateLinesTail(t *testing.T) {
	got := TruncateLines("a\nb\nc\nd", 2)
	if !strings.Contains(got, "… 还有 2 行") || strings.Contains(got, "\nc") {
		t.Fatalf("truncate lines keeps head + tail hint: %q", got)
	}
}

func TestRevealAndVisibleRuneSafety(t *testing.T) {
	s := "你好世界"
	pos := 0
	for i := 0; i < 50; i++ {
		pos = Reveal(s, pos)
		if v := Visible(s, pos); len(v) > len(s) {
			t.Fatalf("visible longer than source: %d", len(v))
		}
	}
	if pos != len(s) {
		t.Fatalf("reveal should reach the end, got %d", pos)
	}
}

// --- row ---

func TestLeaderExactWidth(t *testing.T) {
	row := Leader("ab", "cd", 20, Default.Faint)
	if Width(row) != 20 {
		t.Fatalf("leader width = %d, want 20: %q", Width(row), row)
	}
	if !strings.Contains(row, "·") {
		t.Fatal("leader should fill with dots")
	}
	tight := Leader(strings.Repeat("x", 30), "y", 10, Default.Faint)
	if Width(tight) > 11 {
		t.Fatalf("overflow leader should clamp left: width %d", Width(tight))
	}
}

// --- box / badge ---

func TestBoxFixedWidthAndCorners(t *testing.T) {
	box := Box("hello", 20, BorderOK)
	for _, want := range []string{"╭", "╰", "hello"} {
		if !strings.Contains(box, want) {
			t.Fatalf("box missing %q: %q", want, box)
		}
	}
	rows := strings.Split(box, "\n")
	if Width(rows[0]) != 20 {
		t.Fatalf("fixed box border width = %d, want 20", Width(rows[0]))
	}
	auto := Box("hi", 0, BorderOK)
	if !strings.Contains(auto, "hi") {
		t.Fatalf("auto box should keep content: %q", auto)
	}
}

func TestHeaderBarPushesRightToEdge(t *testing.T) {
	bar := HeaderBar("title", "✕", 30, Color("62"))
	if Width(bar) != 30 {
		t.Fatalf("header bar width = %d, want 30", Width(bar))
	}
	if tail := strings.TrimRight(plain(bar), " "); !strings.HasSuffix(tail, "✕") {
		t.Fatalf("right chip should sit at the edge: %q", bar)
	}
}

func TestPillWidth(t *testing.T) {
	if got := Pill("运行中", Default.Ink, Default.Warn); Width(got) != Width("运行中")+2 {
		t.Fatalf("pill width should pad 1 each side: %d", Width(got))
	}
}

// --- progress ---

func TestBarCellsAndClamp(t *testing.T) {
	bar := Bar(10, 0.5, Default.OK, Default.Faint)
	if Width(bar) != 10 {
		t.Fatalf("bar width = %d, want 10", Width(bar))
	}
	if strings.Count(bar, "█") != 5 {
		t.Fatalf("half bar should fill 5 cells: %q", bar)
	}
	if strings.Count(Bar(4, 2, Default.OK, Default.Faint), "█") != 4 {
		t.Fatal("ratio should clamp to 1")
	}
	if strings.Count(Bar(4, -1, Default.OK, Default.Faint), "░") != 4 {
		t.Fatal("negative ratio should clamp to 0")
	}
}

func TestBarAnimStableWidth(t *testing.T) {
	for f := 0; f < 12; f++ {
		if got := Width(BarAnim(8, 0.5, f, Default.OK, Default.Faint)); got != 8 {
			t.Fatalf("anim bar frame %d width = %d", f, got)
		}
	}
}

// --- diff ---

func TestDiffStatSkipsHeaders(t *testing.T) {
	added, deleted := DiffStat("--- a/f\n+++ b/f\n-a\n+b\n+c")
	if added != 2 || deleted != 1 {
		t.Fatalf("stat = +%d -%d, want +2 -1", added, deleted)
	}
}

func TestStatBarProportional(t *testing.T) {
	bar := StatBar(10, 8, 2)
	if strings.Count(bar, "█") != 10 {
		t.Fatalf("stat bar should fill all cells: %q", bar)
	}
	// 8:2 → 黄绿 8 红 2：与 lipgloss 自身渲染结果比对，不依赖具体 ANSI 码。
	g8 := lipgloss.NewStyle().Foreground(lipgloss.Color("154")).Render(strings.Repeat("█", 8))
	r2 := lipgloss.NewStyle().Foreground(lipgloss.Color("9")).Render(strings.Repeat("█", 2))
	if !strings.Contains(bar, g8) || !strings.Contains(bar, r2) {
		t.Fatalf("stat bar should split 8 yellow-green / 2 red: %q", bar)
	}
	if got := StatBar(6, 0, 0); strings.Count(got, "░") != 6 {
		t.Fatalf("empty stat should render dim track: %q", got)
	}
	if one := StatBar(10, 1, 0); !strings.Contains(one,
		lipgloss.NewStyle().Foreground(lipgloss.Color("154")).Render(strings.Repeat("█", 10))) {
		t.Fatalf("all-added stat should be full yellow-green: %q", one)
	}
}

func TestStatBadgeColors(t *testing.T) {
	badge := StatBadge(6, 0)
	add := lipgloss.NewStyle().Foreground(lipgloss.Color("154")).Render("+6")
	del := lipgloss.NewStyle().Foreground(lipgloss.Color("9")).Render("−0")
	if !strings.Contains(badge, add) || !strings.Contains(badge, del) {
		t.Fatalf("StatBadge should color +N yellow-green and -N red: %q", badge)
	}
}

func TestDiffLineColorsByPrefix(t *testing.T) {
	base := lipgloss.NewStyle().Foreground(Default.Body)
	if got := DiffLine("+add", base); !strings.Contains(got, "48;5;") {
		t.Fatalf("+ line should carry a background: %q", got)
	}
	if got := DiffLine("-del", base); !strings.Contains(got, "48;5;") {
		t.Fatalf("- line should carry a background: %q", got)
	}
	if got := DiffLine("plain", base); strings.Contains(got, "48;5;") {
		t.Fatalf("plain line should not carry a background: %q", got)
	}
}

// --- gradient ---

func TestGradientPreservesWidth(t *testing.T) {
	s := "tinycode"
	g := Gradient(s, GradientTitle)
	if Width(g) != len([]rune(s)) {
		t.Fatalf("gradient width = %d, want %d", Width(g), len([]rune(s)))
	}
	if !strings.Contains(g, "\x1b[") {
		t.Fatal("gradient should style every rune")
	}
}

// --- tools registry ---

func TestToolMetaDefaultsAndOverride(t *testing.T) {
	if m := ToolMetaFor("run_shell"); m.Verb != "终端" || m.Icon != "⚡" {
		t.Fatalf("shell meta = %+v", m)
	}
	if m := ToolMetaFor("mcp__x__y"); m.Verb != "mcp__x__y" || m.Icon != "⚙" {
		t.Fatalf("unknown tool should keep raw name: %+v", m)
	}
	SetToolMeta("mcp__x__y", ToolMeta{Icon: "◉", Verb: "远程", Color: Default.Info})
	if m := ToolMetaFor("mcp__x__y"); m.Verb != "远程" {
		t.Fatalf("override should win: %+v", m)
	}
	if !IsFileTool("edit_file") || IsFileTool("grep") {
		t.Fatal("IsFileTool misclassifies")
	}
}

func TestToolSummaryExtraction(t *testing.T) {
	cases := []struct{ name, input, want string }{
		{"run_shell", `{"command":"git status"}`, "git status"},
		{"grep", `{"pattern":"x","glob":"*.go"}`, "x in *.go"},
		{"sub_agent", `{"task":"scan","subagent_type":"explore"}`, "explore · scan"},
		{"todo_write", `{"todos":[{"status":"completed"},{"status":"pending"}]}`, "1/2 done"},
		{"custom", `{"zeta":1,"alpha":2}`, "alpha=2"},
	}
	for _, c := range cases {
		if got := ToolSummary(c.name, c.input); got != c.want {
			t.Errorf("summary(%s) = %q, want %q", c.name, got, c.want)
		}
	}
	// 非 JSON 手动输入。
	if got := ToolSummary("run_shell", "!ls -la"); got != "ls -la" {
		t.Fatalf("manual shell input = %q", got)
	}
	if got := ToolSummary("run_shell", ""); got != "" {
		t.Fatalf("empty input = %q", got)
	}
}

// --- ToolCard ---

func TestToolCardCollapsedAndExpanded(t *testing.T) {
	card := ToolCard{
		Icon: "⚡", Verb: "终端", Color: Color("220"),
		Summary: "git status", Duration: "1.5s",
		Output: "M README.md\n?? demo.txt", Width: 60,
	}
	view := card.View()
	for _, want := range []string{"⚡ 终端", "git status", "1.5s", "2 行", "✓"} {
		if !strings.Contains(view, want) {
			t.Fatalf("collapsed card missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "M README.md") || strings.Contains(view, "╭") {
		t.Fatalf("collapsed card hides output and box:\n%s", view)
	}
	expanded := card
	expanded.Echo = "git status"
	expanded.Expanded = true
	view = plain(expanded.View())
	for _, want := range []string{"⎿ M README.md", "╭", "╰", "$ git status"} {
		if !strings.Contains(view, want) {
			t.Fatalf("expanded card missing %q:\n%s", want, view)
		}
	}
}

func TestLeftRowKeepsStatusBesideContent(t *testing.T) {
	row := LeftRow("ab", "cd", 20)
	if row != "ab cd" {
		t.Fatalf("LeftRow = %q, want compact left-aligned row", row)
	}
	if strings.Contains(row, "·") {
		t.Fatalf("LeftRow must not insert leader dots: %q", row)
	}
	tight := LeftRow(strings.Repeat("x", 30), "y", 10)
	if got := Width(tight); got > 10 {
		t.Fatalf("overflow LeftRow should clamp to width: %d", got)
	}
	if !strings.HasSuffix(tight, "y") {
		t.Fatalf("overflow LeftRow should keep the status: %q", tight)
	}
}

func TestToolCardStatsBeforeDuration(t *testing.T) {
	card := ToolCard{
		Icon: "✎", Verb: "写入", Summary: "OrderFacadeImpl.java",
		Stats: StatBadge(1, 1), Duration: "0s", Output: "--- a/f\n+++ b/f\n-old\n+new", Width: 80,
	}
	row := plain(card.View())
	stats, dur := strings.Index(row, "+1"), strings.Index(row, "0s")
	if stats < 0 || dur < 0 {
		t.Fatalf("missing stats/duration: %q", row)
	}
	if strings.Contains(row, "·") {
		t.Fatalf("header must not use middle-dot separators: %q", row)
	}
	if !(stats < dur) {
		t.Fatalf("stats should sit before duration on the left: %q", row)
	}
	if strings.Contains(row, "▸") || !strings.HasSuffix(strings.TrimSpace(row), "✓") {
		t.Fatalf("status should trail the left-aligned summary: %q", row)
	}
}

func TestToolCardRunningAnimates(t *testing.T) {
	card := ToolCard{Icon: "◈", Verb: "子任务", Summary: "scan",
		State: StateRunning, Duration: "5s", Width: 60, Hint: "⤢ 实时"}
	f0 := plain(card.View())
	if !strings.Contains(f0, "⟳ 运行中") || !strings.Contains(f0, "5s") {
		t.Fatalf("running frame0 should look static-compatible:\n%s", f0)
	}
	if strings.Contains(f0, "✓") || strings.Contains(f0, "✕") {
		t.Fatal("running card should not show final status")
	}
	card.Frame = 3
	if card.View() == f0 {
		t.Fatal("running card should change with frame")
	}
}

func TestToolCardFailedAndBoxed(t *testing.T) {
	failed := ToolCard{Icon: "⌕", Verb: "搜索", Output: "boom", State: StateFailed, Expanded: true, Width: 40}
	if v := failed.View(); !strings.Contains(v, "✕") || !strings.Contains(v, "╭") {
		t.Fatalf("failed card shows ✕ and red box:\n%s", v)
	}
	boxed := ToolCard{Icon: "◈", Verb: "子任务", Summary: "scan", Boxed: true, Width: 60}
	v := boxed.View()
	if !strings.Contains(v, "╭") || !strings.Contains(v, "◈ 子任务") {
		t.Fatalf("boxed card should frame the header:\n%s", v)
	}
}

func TestToolCardOutputCapped(t *testing.T) {
	out := strings.Repeat("l\n", 30) + "tail"
	card := ToolCard{Icon: "▤", Verb: "读取", Output: out, Expanded: true, Width: 40, MaxLines: 5}
	if v := card.View(); !strings.Contains(v, "… 还有 26 行") {
		t.Fatalf("expanded output should cap with tail hint:\n%s", v)
	}
}

// --- FileCard ---

func TestFileCardStatsAndDiff(t *testing.T) {
	diff := "--- a/demo.txt\n+++ b/demo.txt\n-old\n+new\n+more"
	collapsed := FileCard{Path: "demo.txt", Diff: diff, Width: 60}.View()
	if !strings.Contains(collapsed, "✎ demo.txt") || !strings.Contains(collapsed, "+2") || !strings.Contains(collapsed, "−1") {
		t.Fatalf("collapsed file card missing stats:\n%s", collapsed)
	}
	if strings.Contains(collapsed, "╭") {
		t.Fatalf("collapsed file card should hide diff:\n%s", collapsed)
	}
	expanded := FileCard{Path: "demo.txt", Diff: diff, Width: 60, Expanded: true}.View()
	if !strings.Contains(expanded, "+new") || !strings.Contains(expanded, "╰") {
		t.Fatalf("expanded file card shows diff:\n%s", expanded)
	}
}

// --- ChangesCard ---

func TestChangesCardListsEntries(t *testing.T) {
	entries := []ChangeEntry{
		{Badge: "A", Verb: "新增", Color: Default.OK, Path: "a.go"},
		{Badge: "R", Verb: "移动", Color: Default.Info, Path: "b.go", Dst: "c.go"},
	}
	view := plain(ChangesCard{Title: "⬒ 工作区变更", Entries: entries, Width: 60}.View())
	for _, want := range []string{"工作区变更", "2 个文件", "A 新增 a.go", "R 移动 b.go", "→ c.go"} {
		if !strings.Contains(view, want) {
			t.Fatalf("changes card missing %q:\n%s", want, view)
		}
	}
	many := make([]ChangeEntry, 25)
	for i := range many {
		many[i] = ChangeEntry{Badge: "M", Verb: "更新", Color: Color("215"), Path: "f" + itoa(i)}
	}
	view = ChangesCard{Title: "t", Entries: many, Width: 60, MaxRows: 20}.View()
	if !strings.Contains(view, "… 还有 5 项") {
		t.Fatalf("overflow entries fold into hint:\n%s", view)
	}
}

func TestChangeBadgeBuiltins(t *testing.T) {
	if b, v, _ := ChangeBadge("created"); b != "A" || v != "新增" {
		t.Fatalf("created badge = %s %s", b, v)
	}
	if b, _, _ := ChangeBadge("moved"); b != "R" {
		t.Fatalf("moved badge = %s", b)
	}
}

// --- durations ---

func TestShortAndHumanDuration(t *testing.T) {
	if got := ShortDuration("1.523s"); got != "1.5s" {
		t.Fatalf("short duration = %q", got)
	}
	if got := ShortDuration(""); got != "" {
		t.Fatalf("empty duration = %q", got)
	}
	if got := HumanDuration(500 * time.Millisecond); got != "不到 1 秒" {
		t.Fatalf("human sub-second = %q", got)
	}
	if got := HumanDuration(65 * time.Second); got != "1 分 5 秒" {
		t.Fatalf("human minute = %q", got)
	}
}

// --- list / banner / statusbar ---

func TestSelectListMarksCurrentAndSelected(t *testing.T) {
	view := plain(SelectList("Select mode:", []string{"read", "write"}, "read", 1))
	if !strings.Contains(view, "> ") || !strings.Contains(view, "read (current)") {
		t.Fatalf("select list should mark cursor and current:\n%s", view)
	}
	if strings.Count(plain(view), "read (current)") != 1 {
		t.Fatalf("current marked once:\n%s", view)
	}
}

func TestStatusBarFillsGapAndDropsRight(t *testing.T) {
	left := []Segment{{Text: "read", Fg: Default.Ink, Bg: Default.OK, Bold: true}}
	right := []Segment{{Text: "⌂ ~/w", Fg: Default.Faint}}
	bar := StatusBar(left, right, 40, Default.BarBg)
	if Width(bar) != 40 {
		t.Fatalf("status bar width = %d, want 40", Width(bar))
	}
	narrow := StatusBar(left, right, 8, Default.BarBg)
	if !strings.Contains(narrow, "read") {
		t.Fatalf("narrow bar keeps left: %q", narrow)
	}
}

func TestBannerRendersTitleAndTips(t *testing.T) {
	view := Banner{
		Title: "✦ tinycode", Version: "v1.0",
		Subtitle: "coder · gpt-x",
		Items:    []MenuItem{{"/help", "命令"}, {"@path", "引用"}},
	}.View()
	for _, want := range []string{"✦ tinycode", "v1.0", "coder · gpt-x", "/help", "命令"} {
		if !strings.Contains(plain(view), want) {
			t.Fatalf("banner missing %q:\n%s", want, view)
		}
	}
	if !strings.Contains(view, "\x1b[") {
		t.Fatal("banner title should be gradient-styled")
	}
}

// --- StartupPage ---

func TestStartupPageRendersHeroPanelAndFooter(t *testing.T) {
	page := StartupPage{
		Logo:       []string{"▀█▀ █ █▄ █ █▄█ █▀▀ █▀█ █▀▄ █▀▀", " █  █ █ ▀█  █  █▄▄ █▄█ █▄▀ ███"},
		Tagline:    "本地 AI 编码搭档",
		Version:    "v0.2.0",
		Meta:       []string{"✦ coder", "glm-5.3", "read", "⌂ ~/proj"},
		PanelTitle: "快速开始",
		Sections: []StartupSection{{Tips: []StartupTip{
			{"/help", "查看全部命令"}, {"@路径", "引用文件"},
			{"Shift+Tab", "切换权限模式"}, {"!命令", "执行 shell"},
			{"Ctrl+T", "任务清单"}, {"/compact", "压缩上下文"},
			{"/models", "切换模型"}, {"Esc", "中断 / 关闭"},
		}}},
		Footer: "输入你的任务开始 · Enter 发送",
		Width:  100,
		Height: 30,
	}.View()
	text := plain(page)
	for _, want := range []string{
		"▀█▀ █ █▄ █", "本地 AI 编码搭档 v0.2.0", "✦ coder", "glm-5.3",
		"╭─ 快速开始", "/help", "查看全部命令", "Shift+Tab", "压缩上下文",
		"输入你的任务开始",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("startup page missing %q:\n%s", want, text)
		}
	}
	if !strings.Contains(page, "\x1b[") {
		t.Fatal("startup page logo should be gradient-styled")
	}
	rows := strings.Split(page, "\n")
	if len(rows) > 30 {
		t.Fatalf("startup page exceeds height: %d rows", len(rows))
	}
	for i, l := range rows {
		if Width(l) > 100 {
			t.Fatalf("row %d wider than page: %d > 100: %q", i, Width(l), plain(l))
		}
	}
	if strings.TrimSpace(plain(rows[0])) != "" {
		t.Fatalf("startup page should be vertically centered, first row = %q", plain(rows[0]))
	}
	// 提示面板整体水平居中：边框左侧留白应大于 0 且左右对称。
	panelRow := -1
	for i, l := range rows {
		if strings.Contains(plain(l), "╭─ 快速开始") {
			panelRow = i
			break
		}
	}
	if panelRow < 0 {
		t.Fatal("startup page panel not found")
	}
	pl := plain(rows[panelRow])
	left := len(pl) - len(strings.TrimLeft(pl, " "))
	right := 100 - Width(pl)
	if left <= 0 || left-right > 1 || right-left > 1 {
		t.Fatalf("panel should be horizontally centered: left=%d right=%d row=%q", left, right, pl)
	}
}

func TestStartupPageNarrowFallsBackToSingleColumn(t *testing.T) {
	page := StartupPage{
		Tagline:    "本地 AI 编码搭档",
		PanelTitle: "快速开始",
		Sections: []StartupSection{{Tips: []StartupTip{
			{"/help", "查看全部命令"},
			{"Shift+Tab", "切换权限模式"},
			{"Ctrl+T", "任务清单"},
			{"Esc", "中断 / 关闭"},
		}}},
		Footer: "输入你的任务开始",
		Width:  44,
	}.View()
	for i, l := range strings.Split(page, "\n") {
		if Width(l) > 44 {
			t.Fatalf("narrow row %d overflows: %d > 44: %q", i, Width(l), plain(l))
		}
	}
	text := plain(page)
	// 单列时第二个条目应排在第一条之后的新行，而不是同行并排。
	helpRow := strings.Index(text, "/help")
	shiftRow := strings.Index(text, "Shift+Tab")
	if helpRow < 0 || shiftRow < 0 {
		t.Fatalf("tips missing:\n%s", text)
	}
	if strings.Contains(text[helpRow:shiftRow], "/help") && strings.Count(text[helpRow:shiftRow], "\n") == 0 {
		t.Fatalf("narrow layout should stack tips vertically:\n%s", text)
	}
}
