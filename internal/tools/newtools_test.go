package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tiny-code/internal/safety"
)

func newWriteFixture(t *testing.T) *FileTool {
	t.Helper()
	root := t.TempDir()
	return NewFileTool(safety.NewChecker(root, "write", nil, nil))
}

func TestReadFileRangePages(t *testing.T) {
	tool := newWriteFixture(t)
	root := tool.Workspace()
	path := filepath.Join(root, "big.txt")
	content := ""
	for i := 1; i <= 10; i++ {
		content += fmt.Sprintf("line%d\n", i)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := tool.ReadFileRange(path, 3, 2)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"10 lines total", "showing 3-4", "3\tline3", "4\tline4"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "line2") || strings.Contains(out, "line5") {
		t.Errorf("range leaked lines outside [3,4]:\n%s", out)
	}

	// limit 0 = read to end
	out, err = tool.ReadFileRange(path, 9, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "showing 9-10") || !strings.Contains(out, "line10") {
		t.Errorf("limit 0 should read to end:\n%s", out)
	}

	// offset past end is a soft error, not a failure
	out, err = tool.ReadFileRange(path, 99, 5)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "past the end") {
		t.Errorf("expected past-the-end notice, got %q", out)
	}

	// tool wiring: offset/limit path goes through ReadFileRange
	readTool := &ReadFileTool{files: tool}
	res, err := readTool.Execute(context.Background(), map[string]string{"path": path, "offset": "1", "limit": "2"})
	if err != nil || res.Failed {
		t.Fatalf("read_file with offset/limit failed: %v %q", err, res.Output)
	}
	if !strings.Contains(res.Output, "showing 1-2") {
		t.Errorf("read_file offset/limit unexpected output:\n%s", res.Output)
	}
	// without offset/limit the raw content is returned (no headers)
	res, err = readTool.Execute(context.Background(), map[string]string{"path": path})
	if err != nil || res.Failed {
		t.Fatalf("read_file failed: %v %q", err, res.Output)
	}
	if strings.Contains(res.Output, "lines total") || !strings.Contains(res.Output, "line1") {
		t.Errorf("read_file without offset/limit should return raw content:\n%s", res.Output)
	}
}

func TestEditFileReplaceAll(t *testing.T) {
	tool := newWriteFixture(t)
	path := filepath.Join(tool.Workspace(), "multi.txt")
	if err := os.WriteFile(path, []byte("a foo b\nfoo c\nfoofoo\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// default: first occurrence only
	_, updated, err := tool.PreviewEdit(path, "foo", "bar", false)
	if err != nil {
		t.Fatal(err)
	}
	if updated != "a bar b\nfoo c\nfoofoo\n" {
		t.Fatalf("default edit should replace first only: %q", updated)
	}

	// replace_all
	_, updated, err = tool.PreviewEdit(path, "foo", "bar", true)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(updated, "bar") != 4 || strings.Contains(updated, "foo") {
		t.Fatalf("replace_all should replace every occurrence: %q", updated)
	}

	// tool param wiring
	editTool := &EditFileTool{files: tool}
	res, err := editTool.Execute(context.Background(), map[string]string{
		"path": path, "old_text": "foo", "new_text": "bar", "replace_all": "true",
	})
	if err != nil || res.Failed {
		t.Fatalf("edit_file replace_all failed: %v %q", err, res.Output)
	}
	if !strings.Contains(res.Output, "bar") {
		t.Errorf("diff missing replacement:\n%s", res.Output)
	}
}

func TestGrepIgnoreCaseAndContext(t *testing.T) {
	tool, root := newSearchFixture(t)
	_ = root

	// case-insensitive
	results, err := tool.Grep(context.Background(), tool.Workspace(), `todo`, "*.go", GrepOptions{IgnoreCase: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) == 0 || !strings.Contains(results[0], "util.go:3") {
		t.Fatalf("ignorecase should match 'TODO' in util.go, got %v", results)
	}

	// context lines around the hit, grep -nC format
	tool2, _ := newSearchFixture(t)
	_ = tool2
	results, err = tool.Grep(context.Background(), tool.Workspace(), `refactor this`, "*.go", GrepOptions{Context: 1})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(results, "\n")
	for _, want := range []string{"util.go:3:// TODO: refactor this", "util.go-4-func Helper() {}"} {
		if !strings.Contains(joined, want) {
			t.Errorf("context output missing %q:\n%s", want, joined)
		}
	}

	// tool param wiring
	grep := &GrepTool{files: tool}
	res, err := grep.Execute(context.Background(), map[string]string{
		"pattern": "TODO", "ignorecase": "true", "context": "1",
	})
	if err != nil || res.Failed {
		t.Fatalf("grep ignorecase/context failed: %v %q", err, res.Output)
	}
	if !strings.Contains(res.Output, "readme.md") {
		t.Errorf("expected readme.md match with ignorecase:\n%s", res.Output)
	}
}

func TestTodoWriteToolReplacesList(t *testing.T) {
	store := &TodoStore{}
	tool := &TodoWriteTool{store: store}

	raw, _ := json.Marshal(map[string]interface{}{
		"todos": []map[string]string{
			{"content": "write code", "status": "in_progress"},
			{"content": "test it", "status": "pending"},
		},
	})
	res, err := tool.ExecuteRaw(context.Background(), string(raw))
	if err != nil || res.Failed {
		t.Fatalf("todo_write failed: %v %q", err, res.Output)
	}
	for _, want := range []string{"[~] write code", "[ ] test it"} {
		if !strings.Contains(res.Output, want) {
			t.Errorf("todo output missing %q:\n%s", want, res.Output)
		}
	}
	if got := len(store.Items()); got != 2 {
		t.Fatalf("store should hold 2 items, got %d", got)
	}

	// full replacement semantics
	raw2, _ := json.Marshal(map[string]interface{}{
		"todos": []map[string]string{{"content": "done thing", "status": "completed"}},
	})
	res, err = tool.ExecuteRaw(context.Background(), string(raw2))
	if err != nil || res.Failed {
		t.Fatalf("todo_write replace failed: %v %q", err, res.Output)
	}
	if got := len(store.Items()); got != 1 || store.Items()[0].Status != "completed" {
		t.Fatalf("list should be fully replaced, got %+v", store.Items())
	}
	if !strings.Contains(res.Output, "[x] done thing") {
		t.Errorf("completed marker missing:\n%s", res.Output)
	}

	// invalid status rejected
	res, err = tool.ExecuteRaw(context.Background(), `{"todos":[{"content":"x","status":"bogus"}]}`)
	if err != nil || !res.Failed {
		t.Fatal("invalid status should fail the result")
	}

	// invalid JSON rejected
	res, err = tool.ExecuteRaw(context.Background(), `{not json`)
	if err != nil || !res.Failed {
		t.Fatal("invalid JSON should fail the result")
	}
}

func TestFileManagementTools(t *testing.T) {
	tool := newWriteFixture(t)
	root := tool.Workspace()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	// mkdir (with parents)
	mkdir := &MkdirTool{files: tool}
	res, err := mkdir.Execute(context.Background(), map[string]string{"path": filepath.Join(root, "x", "y")})
	if err != nil || res.Failed {
		t.Fatalf("mkdir failed: %v %q", err, res.Output)
	}
	if info, err := os.Stat(filepath.Join(root, "x", "y")); err != nil || !info.IsDir() {
		t.Fatal("mkdir did not create the directory")
	}

	// move file
	move := &MoveTool{files: tool}
	dst := filepath.Join(root, "x", "y", "b.txt")
	res, err = move.Execute(context.Background(), map[string]string{"src": filepath.Join(root, "a.txt"), "dst": dst})
	if err != nil || res.Failed {
		t.Fatalf("move failed: %v %q", err, res.Output)
	}
	if _, err := os.Stat(dst); err != nil {
		t.Fatal("moved file missing at destination")
	}

	// move onto existing destination refused
	os.WriteFile(filepath.Join(root, "c.txt"), []byte("c"), 0o644)
	res, err = move.Execute(context.Background(), map[string]string{"src": dst, "dst": filepath.Join(root, "c.txt")})
	if err != nil || !res.Failed {
		t.Fatal("move onto existing destination should fail")
	}

	// delete file
	del := &DeleteTool{files: tool}
	res, err = del.Execute(context.Background(), map[string]string{"path": dst})
	if err != nil || res.Failed {
		t.Fatalf("delete failed: %v %q", err, res.Output)
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatal("file should be gone")
	}

	// delete directory refused
	res, err = del.Execute(context.Background(), map[string]string{"path": filepath.Join(root, "x")})
	if err != nil || !res.Failed {
		t.Fatal("delete of a directory should be refused")
	}
}

func TestListFilesMarksDirectories(t *testing.T) {
	tool := newWriteFixture(t)
	root := tool.Workspace()
	os.Mkdir(filepath.Join(root, "sub"), 0o755)
	os.WriteFile(filepath.Join(root, "f.txt"), []byte("x"), 0o644)

	entries, err := tool.ListFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(entries, "\n")
	if !strings.Contains(joined, "sub/") {
		t.Errorf("directory should carry a trailing slash:\n%s", joined)
	}
	if strings.Contains(joined, "f.txt/") {
		t.Errorf("file should not carry a slash:\n%s", joined)
	}
}

func TestWebFetchTool(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/page":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<html><head><title>t</title><style>body{}</style></head><body>\n<h1>Hello</h1>\n<script>evil()</script>\n<p>World</p>\n</body></html>")
		case "/json":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ok":true}`)
		case "/notfound":
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	tool := &WebFetchTool{}

	res, err := tool.Execute(context.Background(), map[string]string{"url": srv.URL + "/page"})
	if err != nil || res.Failed {
		t.Fatalf("web_fetch html failed: %v %q", err, res.Output)
	}
	for _, want := range []string{"Hello", "World"} {
		if !strings.Contains(res.Output, want) {
			t.Errorf("html text missing %q:\n%s", want, res.Output)
		}
	}
	for _, banned := range []string{"<h1>", "<p>", "evil()", "body{}"} {
		if strings.Contains(res.Output, banned) {
			t.Errorf("html not stripped, contains %q:\n%s", banned, res.Output)
		}
	}

	res, err = tool.Execute(context.Background(), map[string]string{"url": srv.URL + "/json"})
	if err != nil || res.Failed || !strings.Contains(res.Output, `"ok":true`) {
		t.Fatalf("web_fetch json passthrough failed: %v %q", err, res.Output)
	}

	res, err = tool.Execute(context.Background(), map[string]string{"url": srv.URL + "/notfound"})
	if err != nil || !res.Failed || !strings.Contains(res.Output, "HTTP 404") {
		t.Fatalf("404 should fail with status, got %v %q", err, res.Output)
	}

	res, err = tool.Execute(context.Background(), map[string]string{"url": "ftp://example.com"})
	if err != nil || !res.Failed {
		t.Fatal("non-http scheme should be rejected")
	}
}
