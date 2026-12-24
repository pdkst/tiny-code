package memory

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeMemory(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSplitFrontmatter(t *testing.T) {
	name, desc, typ, body := splitFrontmatter("---\nname: naming-prefs\ndescription: \"用户偏好\"\ntype: user\nignored: 1\n---\n事实正文\n")
	if name != "naming-prefs" {
		t.Errorf("name = %q, want naming-prefs", name)
	}
	if desc != "用户偏好" {
		t.Errorf("description = %q, want quoted value stripped", desc)
	}
	if typ != "user" {
		t.Errorf("type = %q, want user", typ)
	}
	if !strings.Contains(body, "事实正文") {
		t.Errorf("body = %q, want markdown body", body)
	}
	if strings.Contains(body, "type: user") {
		t.Errorf("body should not include frontmatter, got %q", body)
	}

	// No frontmatter — everything is body
	name, desc, typ, body = splitFrontmatter("just a fact")
	if name != "" || desc != "" || typ != "" || body != "just a fact" {
		t.Errorf("no-frontmatter parse = %q %q %q %q", name, desc, typ, body)
	}
}

func TestLoadFallsBackToFileName(t *testing.T) {
	dir := t.TempDir()
	writeMemory(t, dir, "db-conventions", "---\ndescription: fallback name test\n---\nbody here\n")
	m, err := Load(filepath.Join(dir, "db-conventions.md"), "project")
	if err != nil {
		t.Fatal(err)
	}
	if m.Name != "db-conventions" {
		t.Errorf("name = %q, want file-name fallback db-conventions", m.Name)
	}
	if m.Source != "project" {
		t.Errorf("source = %q, want project", m.Source)
	}
}

func TestLoadRejectsEmptyFile(t *testing.T) {
	dir := t.TempDir()
	writeMemory(t, dir, "blank", "\n")
	if _, err := Load(filepath.Join(dir, "blank.md"), "project"); err == nil {
		t.Fatal("expected error for empty memory file")
	}
}

func TestDiscoverProjectShadowsUser(t *testing.T) {
	project := t.TempDir()
	user := t.TempDir()
	writeMemory(t, user, "shared", "---\ndescription: user version\n---\nuser body\n")
	writeMemory(t, user, "prefs", "---\ndescription: user prefs\ntype: user\n---\nprefer Chinese\n")
	writeMemory(t, project, "shared", "---\ndescription: project version\n---\nproject body\n")

	got := discover(project, user)
	if len(got) != 2 {
		t.Fatalf("discover returned %d entries, want 2: %+v", len(got), got)
	}
	if got[0].Name != "prefs" || got[1].Name != "shared" {
		t.Errorf("entries not sorted by name: %+v", got)
	}
	if got[1].Description != "project version" {
		t.Errorf("project entry should shadow user, got %+v", got[1])
	}
	if got[0].Source != "user" {
		t.Errorf("user entry source = %q, want user", got[0].Source)
	}
}

func TestDiscoverSkipsMissingDirs(t *testing.T) {
	got := discover(filepath.Join(t.TempDir(), "absent-project"), filepath.Join(t.TempDir(), "absent-user"))
	if len(got) != 0 {
		t.Fatalf("discover on missing dirs returned %+v, want empty", got)
	}
}

func TestSaveRoundTrip(t *testing.T) {
	root := t.TempDir()
	path, err := Save(root, "db-conventions", "DDL 约定", "project", "project", "字段默认 NOT NULL", false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(path, ProjectDir(root)) {
		t.Errorf("path = %q, want inside project dir", path)
	}
	m, ok := Find(root, "db-conventions")
	if !ok {
		t.Fatal("saved memory not discovered")
	}
	if m.Description != "DDL 约定" || m.Type != "project" || !strings.Contains(m.Body, "NOT NULL") {
		t.Errorf("round trip = %+v", m)
	}

	// Duplicate save without overwrite fails
	if _, err := Save(root, "db-conventions", "", "", "", "other", false); err == nil {
		t.Fatal("expected duplicate save to fail without overwrite")
	}
	// ...and succeeds with overwrite
	if _, err := Save(root, "db-conventions", "new", "", "", "replaced", true); err != nil {
		t.Fatalf("overwrite save: %v", err)
	}
	m, _ = Find(root, "db-conventions")
	if m.Description != "new" || !strings.Contains(m.Body, "replaced") {
		t.Errorf("overwrite did not take effect: %+v", m)
	}
}

func TestSaveUserScope(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := t.TempDir()
	path, err := Save(root, "answer-prefs", "", "user", "user", "用中文回答", false)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, ".tinycode", "memory", "answer-prefs.md"); path != want {
		t.Errorf("path = %q, want %q", path, want)
	}
	got := Discover(root)
	if len(got) != 1 || got[0].Source != "user" {
		t.Fatalf("discover = %+v, want one user entry", got)
	}
}

func TestSaveRejectsUnsafeNames(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"../escape", "Foo Bar", "", "has/slash", "大写"} {
		if _, err := Save(root, name, "", "", "", "x", false); err == nil {
			t.Errorf("name %q should be rejected", name)
		}
	}
	// Uppercase input is normalized, not rejected
	if _, err := Save(root, "Mixed-Case", "", "", "", "x", false); err != nil {
		t.Errorf("Mixed-Case should normalize to a slug, got %v", err)
	}
}

func TestDeleteRemovesProjectEntryFirst(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home) // Delete/Find resolve the user dir via os.UserHomeDir
	writeMemory(t, UserDir(), "shared", "---\ndescription: user\n---\nu\n")
	writeMemory(t, ProjectDir(project), "shared", "---\ndescription: project\n---\np\n")

	if err := Delete(project, "shared"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	// Project copy gone, user copy survives and is now discoverable.
	if _, err := os.Stat(filepath.Join(project, "shared.md")); !os.IsNotExist(err) {
		t.Errorf("project copy should be removed, stat err = %v", err)
	}
	got := Discover(project)
	if len(got) != 1 || got[0].Source != "user" {
		t.Fatalf("after delete discover = %+v, want the user copy", got)
	}
	if err := Delete(project, "shared"); err != nil {
		t.Fatalf("delete user copy: %v", err)
	}
	if err := Delete(project, "shared"); err == nil {
		t.Error("deleting an unknown memory should fail")
	}
}

func TestSearchMatchesNameDescriptionBody(t *testing.T) {
	project := t.TempDir()
	dir := ProjectDir(project)
	writeMemory(t, dir, "ddl-rules", "---\ndescription: 建表约定\ntype: project\n---\n字段 NOT NULL 带默认值\n")
	writeMemory(t, dir, "editor", "---\ndescription: 编辑器偏好\n---\n喜欢 vim 快捷键\n")

	got := Search(project, "NOT NULL")
	if len(got) != 1 || got[0].Name != "ddl-rules" {
		t.Fatalf("body search = %+v, want ddl-rules", got)
	}
	got = Search(project, "编辑器")
	if len(got) != 1 || got[0].Name != "editor" {
		t.Fatalf("description search = %+v, want editor", got)
	}
	got = Search(project, "DDL")
	if len(got) != 1 || got[0].Name != "ddl-rules" {
		t.Fatalf("name search should be case-insensitive, got %+v", got)
	}
	if got := Search(project, ""); len(got) != 2 {
		t.Fatalf("empty query = %+v, want all entries", got)
	}
	if got := Search(project, "不存在"); len(got) != 0 {
		t.Fatalf("no-hit query = %+v, want empty", got)
	}
}

func TestPromptSectionAlwaysExplainsTool(t *testing.T) {
	root := t.TempDir()
	// Zero entries: the section still tells the model memory exists.
	empty := PromptSection(root)
	if !strings.Contains(empty, "memory") || !strings.Contains(empty, "none yet") {
		t.Errorf("empty section = %q, want tool usage with none-yet marker", empty)
	}

	writeMemory(t, ProjectDir(root), "ddl-rules", "---\ndescription: 建表约定\ntype: project\n---\nNOT NULL\n")
	full := PromptSection(root)
	if !strings.Contains(full, "[project] ddl-rules: 建表约定") {
		t.Errorf("section = %q, want the entry line", full)
	}
}

func TestStatusListsEntries(t *testing.T) {
	root := t.TempDir()
	empty := Status(root)
	if !strings.Contains(empty, "memories (0)") {
		t.Errorf("empty status = %q", empty)
	}
	writeMemory(t, ProjectDir(root), "ddl-rules", "---\ndescription: 建表约定\ntype: project\n---\nNOT NULL\n")
	full := Status(root)
	if !strings.Contains(full, "ddl-rules [project/project]") || !strings.Contains(full, "(1 lines)") {
		t.Errorf("status = %q, want the entry line", full)
	}
}
