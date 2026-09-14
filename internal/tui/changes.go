package tui

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"tiny-code/internal/agent"
	"tiny-code/internal/tools"
)

// Workspace change tracking: file mutations observed through the file tools
// during one agent turn (writes applied, dirs created, moves, deletes) are
// collected here and summarized in a card when the run finishes. Shell side
// effects can't be attributed this way and are intentionally out of scope.

const (
	changeCreated = "created"
	changeUpdated = "updated"
	changeDeleted = "deleted"
	changeMoved   = "moved"

	// maxChangeRows caps the per-file rows in the summary card.
	maxChangeRows = 20
)

type changeEntry struct {
	Action string `json:"action"`
	Path   string `json:"path"`
	Dst    string `json:"dst,omitempty"` // set for moved
}

// changesToJSON serializes entries for the persisted session line.
func changesToJSON(entries []changeEntry) string {
	data, err := json.Marshal(entries)
	if err != nil {
		return "[]"
	}
	return string(data)
}

// changesCardFromJSON rebuilds the summary card from a persisted line.
func changesCardFromJSON(s string, width int) changesCard {
	var entries []changeEntry
	if err := json.Unmarshal([]byte(s), &entries); err != nil {
		entries = []changeEntry{{Path: s}}
	}
	return changesCard{Entries: entries, Width: width}
}

// appliedWriteChange classifies a write that was actually applied to disk.
// IsNew is only set by write_file; edits always count as updates.
func appliedWriteChange(pending *tools.PendingWrite) changeEntry {
	action := changeUpdated
	if pending.IsNew {
		action = changeCreated
	}
	return changeEntry{Action: action, Path: pending.Path}
}

// workspaceChangeFromCall records the file tools that mutate the workspace
// immediately (no pending confirmation): mkdir, delete and move.
func workspaceChangeFromCall(call agent.ToolCall) (changeEntry, bool) {
	if !call.Succeeded {
		return changeEntry{}, false
	}
	var raw map[string]interface{}
	if call.Input != "" {
		if err := json.Unmarshal([]byte(call.Input), &raw); err != nil {
			return changeEntry{}, false
		}
	}
	str := func(key string) string {
		s, _ := raw[key].(string)
		return s
	}
	switch call.Name {
	case "mkdir":
		if path := str("path"); path != "" {
			return changeEntry{Action: changeCreated, Path: path}, true
		}
	case "delete":
		if path := str("path"); path != "" {
			return changeEntry{Action: changeDeleted, Path: path}, true
		}
	case "move":
		if src, dst := str("src"), str("dst"); src != "" && dst != "" {
			return changeEntry{Action: changeMoved, Path: src, Dst: dst}, true
		}
	}
	return changeEntry{}, false
}

// --- rendering ---

type changesCard struct {
	Entries []changeEntry
	Width   int
}

func (c changesCard) View() string {
	width := max(20, c.Width)
	header := joinHeaderRow(
		lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("15")).Render("⬒ workspace changes"),
		lipgloss.NewStyle().Foreground(lipgloss.Color("8")).Render(fmt.Sprintf("%d files", len(c.Entries))),
		width,
	)
	rows := []string{header}
	shown := min(len(c.Entries), maxChangeRows)
	for _, e := range c.Entries[:shown] {
		rows = append(rows, "  "+renderChangeEntry(e))
	}
	if rest := len(c.Entries) - shown; rest > 0 {
		rows = append(rows, styleHint.Render(fmt.Sprintf("  … +%d more", rest)))
	}
	return strings.Join(rows, "\n")
}

func renderChangeEntry(e changeEntry) string {
	row := changeBadge(e.Action) + " " + e.Path
	if e.Action == changeMoved && e.Dst != "" {
		row += " " + lipgloss.NewStyle().Foreground(lipgloss.Color("8")).Render("→ "+e.Dst)
	}
	return row
}

func changeBadge(action string) string {
	letter, color := "•", lipgloss.Color("8")
	switch action {
	case changeCreated:
		letter, color = "A", lipgloss.Color("10")
	case changeUpdated:
		letter, color = "M", lipgloss.Color("11")
	case changeDeleted:
		letter, color = "D", lipgloss.Color("9")
	case changeMoved:
		letter, color = "R", lipgloss.Color("6")
	}
	return lipgloss.NewStyle().Foreground(color).Render(letter)
}
