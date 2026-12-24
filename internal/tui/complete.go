package tui

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"tinycode/internal/skill"
	"tinycode/internal/slash"
)

// Completion popup: slash commands plus Claude-Code-style @file mentions.
// The popup state (slashSuggestions/slashIndex/slashOpen/slashRender) is
// shared; completionKind records which flavor the current popup serves.

// fileMentionRe matches a trailing @token in the input (the token being
// typed), so suggestions always target the mention under the cursor.
var fileMentionRe = regexp.MustCompile(`(?:^|\s)@([^\s@]*)$`)

// skillMentionRe matches a trailing $token / ¥token in the input: both symbols
// open the skill dropdown (¥ is what Shift+4 produces under a Chinese IME).
var skillMentionRe = regexp.MustCompile(`(?:^|\s)([$¥])([^\s$¥]*)$`)

// skillIndex caches discovered skills for the $/¥ mention popup.
type skillIndex struct {
	skills   []skill.Skill
	cachedAt time.Time
}

// fileIndex caches a workspace file walk for the mention popup.
type fileIndex struct {
	entries  []string
	cachedAt time.Time
}

// excludedIndexDirs are skipped while walking (VCS, build output, deps).
var excludedIndexDirs = map[string]bool{
	".git": true, ".tinycode": true, "node_modules": true,
	"dist": true, "build": true, "vendor": true, ".idea": true,
	"target": true, "__pycache__": true,
}

// maxIndexEntries caps the walk so a huge tree can't stall the UI thread.
const maxIndexEntries = 5000

// maxFileSuggestions caps the popup rows for file mentions.
const maxFileSuggestions = 12

// manualToolWords 与 agent 包的直连工具词一致：这些 @词是工具调用，
// 不弹文件补全（输入更多字符如 @readf 仍按文件补全）。
var manualToolWords = map[string]bool{
	"list": true, "read": true, "search": true,
	"write": true, "edit": true, "subagent": true,
}

// fileSuggestions returns workspace files matching the trailing @token.
// The returned bool reports whether the input ends in a mention at all.
func (m *Model) fileSuggestions(input string) ([]slash.Suggestion, bool) {
	match := fileMentionRe.FindStringSubmatch(input)
	if match == nil {
		return nil, false
	}
	token := match[1]
	if manualToolWords[token] {
		return nil, false
	}
	files := m.workspaceFiles()
	suggestions := make([]slash.Suggestion, 0, maxFileSuggestions)
	for _, path := range files {
		if token != "" && !strings.Contains(path, token) {
			continue
		}
		suggestions = append(suggestions, slash.Suggestion{
			Value:       path,
			Display:     path,
			Description: "引用文件",
		})
		if len(suggestions) >= maxFileSuggestions {
			break
		}
	}
	// An exact-ish match matters more than length here; the walk is sorted,
	// so path-contains filtering keeps a stable, predictable order.
	return suggestions, true
}

// workspaceFiles returns a (cached) sorted relative path list of workspace
// files. The index refreshes at most every 5 seconds.
func (m *Model) workspaceFiles() []string {
	if m.fileIdx != nil && time.Since(m.fileIdx.cachedAt) < 5*time.Second {
		return m.fileIdx.entries
	}
	idx := &fileIndex{cachedAt: time.Now()}
	root := m.state.Workspace
	if root != "" {
		_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return nil // unreadable entries are skipped silently
			}
			rel, relErr := filepath.Rel(root, path)
			if relErr != nil {
				return nil
			}
			if rel == "." {
				return nil
			}
			if d.IsDir() {
				if excludedIndexDirs[d.Name()] {
					return filepath.SkipDir
				}
				return nil
			}
			if len(idx.entries) >= maxIndexEntries {
				return filepath.SkipAll
			}
			idx.entries = append(idx.entries, filepath.ToSlash(rel))
			return nil
		})
	}
	m.fileIdx = idx
	return idx.entries
}

// availableSkills returns the discovered project/user skills (5s cache).
func (m *Model) availableSkills() []skill.Skill {
	if m.skillIdx != nil && time.Since(m.skillIdx.cachedAt) < 5*time.Second {
		return m.skillIdx.skills
	}
	idx := &skillIndex{skills: skill.Discover(m.state.Workspace), cachedAt: time.Now()}
	m.skillIdx = idx
	return idx.skills
}

// skillSuggestions returns skills matching the trailing $/¥ token. The bool
// reports whether the input ends in a skill trigger at all.
func (m *Model) skillSuggestions(input string) ([]slash.Suggestion, bool) {
	match := skillMentionRe.FindStringSubmatch(input)
	if match == nil {
		return nil, false
	}
	token := strings.ToLower(match[2])
	skills := m.availableSkills()
	suggestions := make([]slash.Suggestion, 0, len(skills))
	for _, s := range skills {
		if token != "" && !strings.Contains(strings.ToLower(s.Name), token) {
			continue
		}
		desc := s.Description
		if desc == "" {
			desc = "skill · " + s.Source
		}
		suggestions = append(suggestions, slash.Suggestion{
			Value:       s.Name,
			Display:     "$" + s.Name,
			Description: desc,
		})
	}
	return suggestions, true
}

// replaceLastSkillMention swaps the trailing $token / ¥token for the symbol
// plus the skill name and a trailing space (preserving which symbol was typed).
func replaceLastSkillMention(input, name string) string {
	loc := skillMentionRe.FindStringSubmatchIndex(input)
	if loc == nil {
		return input
	}
	// loc[2]:loc[3] is the trigger symbol group ($ or ¥).
	return input[:loc[2]] + input[loc[2]:loc[3]] + name + " "
}

// replaceLastMention swaps the trailing @token for @path + a space.
func replaceLastMention(input, path string) string {
	loc := fileMentionRe.FindStringSubmatchIndex(input)
	if loc == nil {
		return input
	}
	// loc[2] is the start of the token group; the "@" sits right before it.
	return input[:loc[2]-1] + "@" + path + " "
}

// refreshCompletion updates the popup for the current input: an @mention
// (when not a manual @tool word) lists files, otherwise slash commands run.
func (m *Model) refreshCompletion() {
	if m.pending != nil || m.busy || m.overlay != overlayNone {
		m.closeSlashCompletion()
		return
	}
	currentInput := m.input.Value()
	if currentInput == m.lastSlashInput && m.slashOpen {
		return
	}
	m.lastSlashInput = currentInput
	if suggestions, ok := m.fileSuggestions(currentInput); ok {
		if len(suggestions) == 0 {
			m.closeSlashCompletion()
			return
		}
		m.completionKind = "file"
		m.setSuggestions(suggestions)
		return
	}
	if suggestions, ok := m.skillSuggestions(currentInput); ok {
		if len(suggestions) == 0 {
			m.closeSlashCompletion()
			return
		}
		m.completionKind = "skill"
		m.setSuggestions(suggestions)
		return
	}
	suggestions := slash.Complete(currentInput)
	if len(suggestions) == 0 {
		m.closeSlashCompletion()
		return
	}
	m.completionKind = "slash"
	m.setSuggestions(suggestions)
}

// setSuggestions installs a suggestion list and repaints the popup.
func (m *Model) setSuggestions(suggestions []slash.Suggestion) {
	m.slashSuggestions = suggestions
	m.slashOpen = true
	if m.slashIndex >= len(m.slashSuggestions) {
		m.slashIndex = 0
	}
	m.slashRender = buildSlashRender(m.slashSuggestions, m.slashIndex)
}

func (m *Model) closeSlashCompletion() {
	m.slashSuggestions = nil
	m.slashIndex = 0
	m.slashOpen = false
	m.lastSlashInput = ""
	m.slashRender = ""
	m.completionKind = ""
}

// applyCurrentSuggestion commits the highlighted popup row: file mentions are
// spliced into the input, slash commands go through the registry.
func (m *Model) applyCurrentSuggestion() {
	if !m.slashOpen || len(m.slashSuggestions) == 0 {
		return
	}
	if m.completionKind == "file" {
		path := m.slashSuggestions[m.slashIndex].Value
		m.input.SetValue(replaceLastMention(m.input.Value(), path))
		m.input.CursorEnd()
		m.refreshCompletion()
		return
	}
	if m.completionKind == "skill" {
		name := m.slashSuggestions[m.slashIndex].Value
		m.input.SetValue(replaceLastSkillMention(m.input.Value(), name))
		m.input.CursorEnd()
		m.refreshCompletion()
		return
	}
	suggestion := m.slashSuggestions[m.slashIndex]
	applied := slash.ApplySuggestion(m.input.Value(), suggestion)
	m.input.SetValue(applied)
	m.input.CursorEnd()
	// A command that was fully filled in closes the popup so the next Enter
	// runs it; typing arguments reopens completion via refreshCompletion.
	if strings.HasPrefix(suggestion.Value, "/") && strings.TrimSpace(applied) == suggestion.Value {
		m.closeSlashCompletion()
		return
	}
	m.refreshCompletion()
}
