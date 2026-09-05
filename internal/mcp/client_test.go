package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// buildFakeServer compiles the testdata fake MCP server once per test run.
func buildFakeServer(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "fakeserver")
	cmd := exec.Command("go", "build", "-o", bin, "./testdata/fakeserver")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build fake server: %v\n%s", err, out)
	}
	return bin
}

// local JSON-RPC types for driving the test HTTP server
type testRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int64          `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type testResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int64          `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
}

func testRaw(v interface{}) json.RawMessage {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return data
}

func TestStdioClientLifecycle(t *testing.T) {
	bin := buildFakeServer(t)
	transport, err := NewStdioTransport(StdioConfig{Name: "fake", Command: bin})
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClient("fake", transport, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	if info := client.ServerDescription(); info.Name != "fake-mcp" || info.Version != "1.2.3" {
		t.Errorf("serverInfo = %+v, want fake-mcp 1.2.3", info)
	}

	ctx := context.Background()
	tools, err := client.ListTools(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 1 || tools[0].Name != "echo" {
		t.Fatalf("tools = %+v, want [echo]", tools)
	}

	// Nested JSON arguments must survive the round trip verbatim.
	args := json.RawMessage(`{"payload":{"nested":[1,2,"three"]}}`)
	result, err := client.CallTool(ctx, "echo", args)
	if err != nil {
		t.Fatal(err)
	}
	want := `echo: {"payload":{"nested":[1,2,"three"]}}`
	if result.Text() != want {
		t.Errorf("CallTool text = %q, want %q", result.Text(), want)
	}

	resources, err := client.ListResources(ctx)
	if err != nil || len(resources) != 1 || resources[0].URI != "file:///fake.txt" {
		t.Errorf("ListResources = %+v err = %v", resources, err)
	}
	read, err := client.ReadResource(ctx, "file:///fake.txt")
	if err != nil || read.Text() != "resource body" {
		t.Errorf("ReadResource = %q err = %v", read.Text(), err)
	}

	prompts, err := client.ListPrompts(ctx)
	if err != nil || len(prompts) != 1 || prompts[0].Name != "greet" {
		t.Errorf("ListPrompts = %+v err = %v", prompts, err)
	}
	prompt, err := client.GetPrompt(ctx, "greet", nil)
	if err != nil || prompt.Text() != "user: hello prompt" {
		t.Errorf("GetPrompt = %q err = %v", prompt.Text(), err)
	}
}

func TestStdioClientToolError(t *testing.T) {
	bin := buildFakeServer(t)
	transport, err := NewStdioTransport(StdioConfig{Name: "fake", Command: bin})
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClient("fake", transport, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	_, err = client.CallTool(context.Background(), "boom", nil)
	if err == nil || !strings.Contains(err.Error(), "boom failed") {
		t.Errorf("err = %v, want boom failed", err)
	}
}

func TestStdioServerExitFailsPending(t *testing.T) {
	bin := buildFakeServer(t)
	transport, err := NewStdioTransport(StdioConfig{Name: "fake", Command: bin})
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClient("fake", transport, 10)
	if err != nil {
		t.Fatal(err)
	}
	// Kill the process directly; pending calls must fail instead of hanging.
	if transport.cmd.Process == nil {
		t.Fatal("no process")
	}
	_ = transport.cmd.Process.Kill()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = client.CallTool(ctx, "echo", nil)
	if err == nil {
		t.Fatal("expected error after server exit")
	}
}

func TestHTTPTransportJSONAndSSE(t *testing.T) {
	var sessionID atomic.Value
	sessionID.Store("")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			// Session teardown from Close(): acknowledge and drop the session.
			w.WriteHeader(http.StatusOK)
			return
		}
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
			http.Error(w, "bad method", http.StatusMethodNotAllowed)
			return
		}
		var req testRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		// Session echo: server assigns on initialize, client must send it back.
		if sid := r.Header.Get("Mcp-Session-Id"); sid != "" && req.Method == "tools/list" {
			if sid != sessionID.Load().(string) {
				t.Errorf("session id = %q, want %q", sid, sessionID.Load())
			}
		}
		respond := func(result interface{}) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Mcp-Session-Id", sessionID.Load().(string))
			json.NewEncoder(w).Encode(testResponse{JSONRPC: "2.0", ID: req.ID, Result: testRaw(result)})
		}
		switch req.Method {
		case "initialize":
			sessionID.Store("sess-42")
			respond(map[string]interface{}{
				"protocolVersion": "2025-06-18",
				"serverInfo":      map[string]string{"name": "fake-http"},
			})
		case "tools/list":
			respond(map[string]interface{}{"tools": []map[string]string{{"name": "http_tool"}}})
		case "tools/call":
			// SSE-framed response
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Mcp-Session-Id", sessionID.Load().(string))
			flusher := w.(http.Flusher)
			fmt.Fprintf(w, ": keepalive\n\n")
			flusher.Flush()
			fmt.Fprintf(w, "data: %s\n\n", testRaw(testResponse{JSONRPC: "2.0", ID: req.ID, Result: testRaw(map[string]interface{}{
				"content": []map[string]string{{"type": "text", "text": "via sse"}},
			})}))
			flusher.Flush()
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	transport := NewHTTPTransport(HTTPConfig{Name: "http-fake", URL: srv.URL, Timeout: 5 * time.Second})
	client, err := NewClient("http-fake", transport, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if info := client.ServerDescription(); info.Name != "fake-http" {
		t.Errorf("serverInfo = %+v", info)
	}

	ctx := context.Background()
	tools, err := client.ListTools(ctx)
	if err != nil || len(tools) != 1 || tools[0].Name != "http_tool" {
		t.Fatalf("tools = %+v err = %v", tools, err)
	}
	result, err := client.CallTool(ctx, "echo", nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.Text() != "via sse" {
		t.Errorf("CallTool = %q, want via sse", result.Text())
	}
}

func TestStdioTransportMissingCommand(t *testing.T) {
	if _, err := NewStdioTransport(StdioConfig{Name: "x"}); err == nil {
		t.Fatal("expected error for missing command")
	}
	if _, err := NewStdioTransport(StdioConfig{Name: "x", Command: "definitely-not-a-real-binary-xyz"}); err == nil {
		t.Fatal("expected error for nonexistent binary")
	}
}

func TestMain(m *testing.M) {
	// `go build` inside tests needs a writable cache; the sandbox provides one
	// via the environment. Nothing special to do here, kept for clarity.
	os.Exit(m.Run())
}
