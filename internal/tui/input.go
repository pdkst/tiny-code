package tui

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
)

// attachmentMarkerRe matches the inline attachment placeholders embedded in
// the input value: [Pasted text #2 +5 lines] and [Image #1].
var attachmentMarkerRe = regexp.MustCompile(`\[(?:Pasted text #\d+ \+\d+ lines|Image #\d+)\]`)

// inputTokenStyle colors inline elements (skill mentions and paste
// attachments) so they stand out from typed text.
var inputTokenStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("141"))

// inputSpan is a rune range [start,end) in the input value treated as one
// atomic element: an attachment marker or a known $skill / ¥skill mention.
type inputSpan struct {
	start, end int
	kind       string // "attach" | "skill"
}

// inputTokenSpans finds attachment markers and known skill mentions in the
// current input value, sorted by position.
func (m *Model) inputTokenSpans() []inputSpan {
	value := m.input.Value()
	runes := []rune(value)
	var spans []inputSpan
	markerEnd := make(map[int]int)
	for _, loc := range attachmentMarkerRe.FindAllStringIndex(value, -1) {
		start := utf8.RuneCountInString(value[:loc[0]])
		end := utf8.RuneCountInString(value[:loc[1]])
		spans = append(spans, inputSpan{start: start, end: end, kind: "attach"})
		for i := start; i < end; i++ {
			markerEnd[i] = end
		}
	}
	for i := 0; i < len(runes); {
		if end, ok := markerEnd[i]; ok {
			i = end
			continue
		}
		if unicode.IsSpace(runes[i]) {
			i++
			continue
		}
		j := i
		for j < len(runes) && !unicode.IsSpace(runes[j]) {
			if _, ok := markerEnd[j]; ok {
				break
			}
			j++
		}
		if j > i && m.isSkillToken(string(runes[i:j])) {
			spans = append(spans, inputSpan{start: i, end: j, kind: "skill"})
		}
		i = j
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].start < spans[j].start })
	return spans
}

// isSkillToken reports whether tok is [$¥]<name> naming an available skill.
func (m *Model) isSkillToken(tok string) bool {
	r := []rune(tok)
	if len(r) < 2 || (r[0] != '$' && r[0] != '¥') {
		return false
	}
	for _, c := range r[1:] {
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '_' || c == '.' || c == '-' || c == '/'
		if !ok {
			return false
		}
	}
	name := strings.ToLower(string(r[1:]))
	for _, s := range m.availableSkills() {
		if strings.ToLower(s.Name) == name {
			return true
		}
	}
	return false
}

// moveCursorAcrossToken moves the cursor over a whole token in one step.
// Returns false when the normal single-rune movement should run instead.
func (m *Model) moveCursorAcrossToken(dir int) bool {
	pos := m.input.Position()
	spans := m.inputTokenSpans()
	if dir < 0 {
		for _, sp := range spans {
			if sp.start < pos && pos <= sp.end {
				m.input.SetCursor(sp.start)
				return true
			}
		}
		return false
	}
	for _, sp := range spans {
		if sp.start <= pos && pos < sp.end {
			m.input.SetCursor(sp.end)
			return true
		}
	}
	return false
}

// deleteTokenBeforeCursor removes a whole token when Backspace is pressed at
// its end or inside it. Skill tokens also absorb their trailing space.
func (m *Model) deleteTokenBeforeCursor() bool {
	pos := m.input.Position()
	runes := []rune(m.input.Value())
	for _, sp := range m.inputTokenSpans() {
		match := sp.start < pos && pos <= sp.end
		if !match && sp.kind == "skill" && pos == sp.end+1 && sp.end < len(runes) && unicode.IsSpace(runes[sp.end]) {
			match = true
		}
		if !match {
			continue
		}
		deleteEnd := sp.end
		if sp.kind == "skill" && pos >= sp.end && deleteEnd < len(runes) && runes[deleteEnd] == ' ' {
			deleteEnd++
		}
		next := make([]rune, 0, len(runes)-(deleteEnd-sp.start))
		next = append(next, runes[:sp.start]...)
		next = append(next, runes[deleteEnd:]...)
		m.input.SetValue(string(next))
		m.input.SetCursor(sp.start)
		m.syncAttachments()
		m.refreshCompletion()
		return true
	}
	return false
}

// deleteTokenAfterCursor removes a whole token when Delete (forward) is
// pressed before or inside it.
func (m *Model) deleteTokenAfterCursor() bool {
	pos := m.input.Position()
	runes := []rune(m.input.Value())
	for _, sp := range m.inputTokenSpans() {
		if sp.start <= pos && pos < sp.end {
			deleteEnd := sp.end
			if sp.kind == "skill" && deleteEnd < len(runes) && runes[deleteEnd] == ' ' {
				deleteEnd++
			}
			next := make([]rune, 0, len(runes)-(deleteEnd-sp.start))
			next = append(next, runes[:sp.start]...)
			next = append(next, runes[deleteEnd:]...)
			m.input.SetValue(string(next))
			m.input.SetCursor(sp.start)
			m.syncAttachments()
			m.refreshCompletion()
			return true
		}
	}
	return false
}

// insertAttachment embeds the attachment marker into the input value at the
// cursor and registers the pending attachment.
func (m *Model) insertAttachment(att pendingAttachment) {
	runes := []rune(m.input.Value())
	pos := clampInt(m.input.Position(), 0, len(runes))
	marker := []rune(att.marker())
	next := make([]rune, 0, len(runes)+len(marker))
	next = append(next, runes[:pos]...)
	next = append(next, marker...)
	next = append(next, runes[pos:]...)
	m.input.SetValue(string(next))
	m.input.SetCursor(pos + len(marker))
	m.attachments = append(m.attachments, att)
	m.closeSlashCompletion()
}

// syncAttachments drops attachments whose marker is no longer present in the
// input value (e.g. after deleting the token or replacing the input value).
func (m *Model) syncAttachments() {
	if len(m.attachments) == 0 {
		return
	}
	value := m.input.Value()
	var live []pendingAttachment
	for _, att := range m.attachments {
		if strings.Contains(value, att.marker()) {
			live = append(live, att)
		}
	}
	m.attachments = live
}

// plainInputValue returns the typed text with attachment markers stripped.
func (m Model) plainInputValue() string {
	value := m.input.Value()
	for _, att := range m.attachments {
		value = strings.ReplaceAll(value, att.marker(), "")
	}
	return strings.TrimSpace(value)
}

// renderInputView renders the input line with inline tokens colored and a
// reverse-video cursor cell, scrolling horizontally to keep the cursor visible.
func (m Model) renderInputView() string {
	prompt := m.input.PromptStyle.Render(m.input.Prompt)
	promptW := lipgloss.Width(prompt)
	budget := max(10, m.input.Width-promptW)

	if m.input.Value() == "" {
		return prompt + m.renderInputPlaceholder(budget)
	}

	runes := []rune(m.input.Value())
	pos := clampInt(m.input.Position(), 0, len(runes))
	tokenRune := make([]bool, len(runes))
	if m.overlay == overlayNone {
		for _, sp := range m.inputTokenSpans() {
			for i := sp.start; i < sp.end && i < len(runes); i++ {
				tokenRune[i] = true
			}
		}
	}
	styleFor := func(i int) lipgloss.Style {
		if tokenRune[i] {
			return inputTokenStyle
		}
		return m.input.TextStyle
	}

	type seg struct {
		text  string
		style lipgloss.Style
	}
	var segs []seg
	for i := 0; i < len(runes); {
		if i == pos {
			segs = append(segs, seg{text: string(runes[i]), style: styleFor(i).Reverse(true)})
			i++
			continue
		}
		isTok := tokenRune[i]
		j := i + 1
		for j < len(runes) && j != pos && tokenRune[j] == isTok {
			j++
		}
		segs = append(segs, seg{text: string(runes[i:j]), style: styleFor(i)})
		i = j
	}
	if pos >= len(runes) {
		segs = append(segs, seg{text: " ", style: m.input.TextStyle.Reverse(true)})
	}

	cursorCol := 0
	for i := 0; i < pos && i < len(runes); i++ {
		cursorCol += lipgloss.Width(string(runes[i]))
	}
	totalW := 0
	for _, r := range runes {
		totalW += lipgloss.Width(string(r))
	}
	if pos >= len(runes) {
		totalW++
	}

	var out strings.Builder
	if totalW <= budget {
		for _, s := range segs {
			out.WriteString(s.style.Render(s.text))
		}
		out.WriteString(strings.Repeat(" ", budget-totalW))
		return prompt + out.String()
	}

	cursorW := 1
	if pos < len(runes) {
		cursorW = max(1, lipgloss.Width(string(runes[pos])))
	}
	startCol := 0
	if cursorCol+cursorW > budget {
		startCol = cursorCol + cursorW - budget
	}
	endCol := startCol + budget
	col := 0
	renderedW := 0
	for _, s := range segs {
		var b strings.Builder
		for _, r := range s.text {
			rw := lipgloss.Width(string(r))
			if rw == 0 {
				b.WriteRune(r)
				continue
			}
			if col >= startCol && col+rw <= endCol {
				b.WriteRune(r)
				renderedW += rw
			}
			col += rw
		}
		if b.Len() > 0 {
			out.WriteString(s.style.Render(b.String()))
		}
	}
	if renderedW < budget {
		out.WriteString(strings.Repeat(" ", budget-renderedW))
	}
	return prompt + out.String()
}

func (m Model) renderInputPlaceholder(width int) string {
	placeholder := m.input.Placeholder
	if placeholder == "" {
		return m.input.TextStyle.Reverse(true).Render(" ") + strings.Repeat(" ", max(0, width-1))
	}
	runes := []rune(placeholder)
	cursor := m.input.PlaceholderStyle.Reverse(true).Render(string(runes[0]))
	cursorW := max(1, lipgloss.Width(string(runes[0])))
	rest := truncateInputToWidth(string(runes[1:]), max(0, width-cursorW))
	textW := cursorW + lipgloss.Width(rest)
	pad := max(0, width-textW)
	return cursor + m.input.PlaceholderStyle.Render(rest) + strings.Repeat(" ", pad)
}

func truncateInputToWidth(s string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}
	var b strings.Builder
	w := 0
	for _, r := range s {
		rw := lipgloss.Width(string(r))
		if w+rw > maxWidth {
			break
		}
		b.WriteRune(r)
		w += rw
	}
	return b.String()
}

func clampInt(v, low, high int) int {
	if high < low {
		return low
	}
	if v < low {
		return low
	}
	if v > high {
		return high
	}
	return v
}
