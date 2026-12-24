package tui

import (
	"encoding/json"

	"tinycode/internal/agent"
	"tinycode/internal/tools"
	"tinycode/pkg/uikit"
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

// changesCard 是回合末的工作区变更汇总卡；域数据（JSON 条目）在这里翻译成
// uikit.ChangesCard 的展示条目，渲染交给 SDK。
type changesCard struct {
	Entries []changeEntry
	Width   int
}

func (c changesCard) View() string {
	entries := make([]uikit.ChangeEntry, len(c.Entries))
	for i, e := range c.Entries {
		badge, verb, color := uikit.ChangeBadge(e.Action)
		entries[i] = uikit.ChangeEntry{Badge: badge, Verb: verb, Color: color, Path: e.Path, Dst: e.Dst}
	}
	return uikit.ChangesCard{Title: "⬒ 工作区变更", Entries: entries, Width: c.Width}.View()
}
