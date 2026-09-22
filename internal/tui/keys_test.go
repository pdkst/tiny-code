package tui

import (
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

func TestStripMouseRemnant(t *testing.T) {
	cases := []struct {
		name        string
		in          string
		midSequence bool
		wantRest    string
		wantMatched bool
		wantTerm    bool
	}{
		{"非鼠标输入原样返回", "hello world", false, "hello world", false, false},
		{"无头完整序列整体吞掉", "<64;73;27M", false, "", true, true},
		{"无头不带终结符视为用户文本", "<12;34", false, "<12;34", false, false},
		{"无头普通词不误判", "<memory", false, "<memory", false, false},
		{"无头序列后跟正常输入", "<64;1;2Mhi", false, "hi", true, true},
		{"单条完整序列整体吞掉", "[<64;156;19M", false, "", true, true},
		{"单条序列后跟正常输入", "[<64;102;20Mhello", false, "hello", true, true},
		// 滚轮事件批量合并进一次读入（截图中的形态）
		{"连发多条序列整体吞掉", "[<65;73;13M[<65;73;27M[<64;73;27M[<64;65;38M", false, "", true, true},
		{"连发多条后跟正常输入", "[<65;73;13M[<64;73;27Mhi[<65;1;1M", false, "hi[<65;1;1M", true, true},
		// 尾部被读块截断：吞掉已到部分，等待下一块续上
		{"尾部序列不完整", "[<65;73;13M[<65;73;2", false, "", true, false},
		{"跨块续上后吞掉", ";13M", true, "", true, true},
		{"跨块续上重带头整体吞掉", "[<64;1;1M", true, "", true, true},
		{"非数字字符终止匹配", "[<6a4;1;1Mx", false, "[<6a4;1;1Mx", false, false},
		{"短序列头原样放行", "[<", false, "[<", false, false},
		// 读块裂在 "ESC[" 之后：bubbletea 吞掉 ESC[ 发出 Alt+[，
		// 续块以 "<65;73;13" / "M[<…" 等形态跟进（顶/底连滑的泄漏形态）
		{"续块仅剩序列头等待正文", "<65;73;13", true, "", true, false},
		{"续块带头含终结符并连带后续", "<65;73;13M[<64;1;1M", true, "", true, true},
		{"续块以终结符开头", "M[<64;1;1M", true, "", true, true},
		{"续块仅剩终结符", "M", true, "", true, true},
		{"续块重带完整序列头", "[<65;73;13", true, "", true, false},
		{"续块含终结符后跟正常输入", ";13Mabc", true, "abc", true, true},
		{"续块是正常文本则放弃", "hello", true, "hello", false, false},
	}
	for _, tc := range cases {
		rest, matched, term := stripMouseRemnant(tc.in, tc.midSequence)
		if rest != tc.wantRest || matched != tc.wantMatched || term != tc.wantTerm {
			t.Errorf("%s: stripMouseRemnant(%q, %v) = (%q, %v, %v), want (%q, %v, %v)",
				tc.name, tc.in, tc.midSequence, rest, matched, term, tc.wantRest, tc.wantMatched, tc.wantTerm)
		}
	}
}

// 一次滚轮连击在读块边界裂开：ESC[ 被 bubbletea 吞成 Alt+[，
// 之后 "<65;73;13"、";27M" 作为裸 rune 跟进，应逐条吞掉并最终清除状态。
func TestHandleNormalKeysSwallowsSplitMouseSequence(t *testing.T) {
	m := Model{mouseEnabled: true}
	step := func(msg tea.KeyMsg) Model {
		next, _ := m.handleNormalKeys(msg)
		return next.(Model)
	}
	m = step(tea.KeyMsg{Type: tea.KeyRunes, Alt: true, Runes: []rune{'['}})
	if !m.mouseJunkActive {
		t.Fatal("Alt+[ 标记后应置续块状态")
	}
	m = step(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("<65;73;13")})
	if !m.mouseJunkActive {
		t.Fatal("续块未收尾前应保持续块状态")
	}
	m = step(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(";27M")})
	if m.mouseJunkActive {
		t.Fatal("终结符到达后应清除续块状态")
	}
}

// 续块状态有时效：过期后不得再吞疑似片段，但新到的完整序列仍按首块正常剥离。
func TestHandleNormalKeysMouseJunkStateExpires(t *testing.T) {
	m := Model{
		mouseEnabled:    true,
		mouseJunkActive: true,
		mouseJunkAt:     time.Now().Add(-mouseJunkWindow - time.Second),
	}
	next, _ := m.handleNormalKeys(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("[<64;1;1M")})
	got := next.(Model)
	if got.mouseJunkActive {
		t.Fatal("过期状态下的完整序列不应残留续块状态")
	}
}

// 探针实测的消息序列：滚轮连击裂块后 bubbletea 依次发出 Alt+[、
// "<65;73;1"、"3M"，应逐条吞掉且不残留状态。
func TestHandleNormalKeysSwallowsProbeObservedBurst(t *testing.T) {
	m := Model{mouseEnabled: true}
	step := func(msg tea.KeyMsg) Model {
		next, _ := m.handleNormalKeys(msg)
		return next.(Model)
	}
	m = step(tea.KeyMsg{Type: tea.KeyRunes, Alt: true, Runes: []rune{'['}})
	if !m.mouseJunkActive {
		t.Fatal("Alt+[ 标记后应置续块状态")
	}
	m = step(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("<65;73;1")})
	if !m.mouseJunkActive {
		t.Fatal("续块未收尾前应保持续块状态")
	}
	m = step(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("3M")})
	if m.mouseJunkActive {
		t.Fatal("终结符到达后应清除续块状态")
	}
}

// 鼠标垃圾过滤不得误伤正常打字：普通文本、"<12;34" 这类疑似片段都要原样进输入框。
func TestHandleNormalKeysTypesNormally(t *testing.T) {
	ti := textinput.New()
	ti.Focus()
	m := Model{mouseEnabled: true, input: ti}
	type_ := func(s string) Model {
		next, _ := m.handleNormalKeys(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)})
		return next.(Model)
	}
	m = type_("hello ")
	m = type_("<12;34 ")
	m = type_("world")
	if got := m.input.Value(); got != "hello <12;34 world" {
		t.Fatalf("正常输入被误吞: %q", got)
	}
}
