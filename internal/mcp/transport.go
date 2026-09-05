package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Transport carries JSON-RPC requests to one MCP server. Implementations must
// be safe for sequential use from one goroutine; the Client serializes calls.
type Transport interface {
	// Send performs a request and returns the result field of the response.
	Send(ctx context.Context, method string, params interface{}) (json.RawMessage, error)
	// Notify sends a notification (no response expected).
	Notify(method string, params interface{}) error
	Close() error
}

// --- stdio transport ---

// StdioTransport spawns the server process and speaks newline-delimited
// JSON-RPC over its stdin/stdout. A reader goroutine matches responses to
// pending calls and dispatches notifications to the handler.
type StdioTransport struct {
	name string

	cmd       *exec.Cmd
	stdin     io.WriteCloser
	stdout    io.ReadCloser
	stderr    io.ReadCloser
	stderrMu  sync.Mutex
	stderrBuf []byte

	mu       sync.Mutex
	nextID   int64
	pending  map[int64]chan *rpcResponse
	onNotify func(method string, params json.RawMessage)
	onClose  func()

	closeOnce sync.Once
	done      chan struct{}
}

// StdioConfig describes a server process to launch.
type StdioConfig struct {
	Name    string
	Command string
	Args    []string
	Env     map[string]string // overrides applied on top of the parent env
}

// NewStdioTransport launches the server process.
func NewStdioTransport(cfg StdioConfig) (*StdioTransport, error) {
	if strings.TrimSpace(cfg.Command) == "" {
		return nil, fmt.Errorf("mcp server %q: command is required", cfg.Name)
	}
	cmd := exec.Command(cfg.Command, cfg.Args...)
	// Keep a minimal, predictable environment: inherit the parent plus overrides.
	cmd.Env = append(os.Environ(), flattenEnv(cfg.Env)...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("mcp server %q: stdin pipe: %w", cfg.Name, err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("mcp server %q: stdout pipe: %w", cfg.Name, err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, fmt.Errorf("mcp server %q: stderr pipe: %w", cfg.Name, err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("mcp server %q: start %s: %w", cfg.Name, cfg.Command, err)
	}
	t := &StdioTransport{
		name:    cfg.Name,
		cmd:     cmd,
		stdin:   stdin,
		stdout:  stdout,
		stderr:  stderr,
		pending: map[int64]chan *rpcResponse{},
		done:    make(chan struct{}),
	}
	go t.readLoop()
	go t.drainStderr()
	return t, nil
}

func flattenEnv(overrides map[string]string) []string {
	if len(overrides) == 0 {
		return nil
	}
	out := make([]string, 0, len(overrides))
	for k, v := range overrides {
		out = append(out, k+"="+v)
	}
	return out
}

func (t *StdioTransport) readLoop() {
	defer func() {
		t.failPending(fmt.Errorf("mcp server %q connection closed", t.name))
		t.closeOnce.Do(func() {
			if t.cmd.Process != nil {
				_ = t.cmd.Process.Kill()
			}
			_ = t.cmd.Wait()
			close(t.done)
			if t.onClose != nil {
				t.onClose()
			}
		})
	}()
	decoder := json.NewDecoder(t.stdout)
	for {
		var msg rpcResponse
		// Responses and requests both travel on stdout; only fields we care
		// about are decoded, notifications carry method without id.
		var raw map[string]json.RawMessage
		if err := decoder.Decode(&raw); err != nil {
			if err != io.EOF {
				t.writeStderr("decode error: " + err.Error())
			}
			return
		}
		if _, hasID := raw["id"]; !hasID {
			// Notification from the server
			var n struct {
				Method string          `json:"method"`
				Params json.RawMessage `json:"params"`
			}
			if err := json.Unmarshal(mustMarshal(raw), &n); err == nil && t.onNotify != nil {
				t.onNotify(n.Method, n.Params)
			}
			continue
		}
		if err := json.Unmarshal(mustMarshal(raw), &msg); err != nil {
			t.writeStderr("decode error: " + err.Error())
			continue
		}
		if msg.ID == nil {
			continue
		}
		t.mu.Lock()
		ch, ok := t.pending[*msg.ID]
		delete(t.pending, *msg.ID)
		t.mu.Unlock()
		if ok {
			ch <- &msg
		}
	}
}

// drainStderr swallows server stderr into a small ring for error reporting.
func (t *StdioTransport) drainStderr() {
	scanner := bufio.NewScanner(t.stderr)
	scanner.Buffer(make([]byte, 0, 64*1024), 64*1024)
	for scanner.Scan() {
		t.writeStderr(scanner.Text())
	}
}

func (t *StdioTransport) writeStderr(line string) {
	t.stderrMu.Lock()
	defer t.stderrMu.Unlock()
	t.stderrBuf = append(t.stderrBuf, []byte(line+"\n")...)
	if len(t.stderrBuf) > 8*1024 {
		t.stderrBuf = t.stderrBuf[len(t.stderrBuf)-8*1024:]
	}
}

// Stderr returns the tail of the server's stderr output for diagnostics.
func (t *StdioTransport) Stderr() string {
	t.stderrMu.Lock()
	defer t.stderrMu.Unlock()
	return string(t.stderrBuf)
}

func (t *StdioTransport) Send(ctx context.Context, method string, params interface{}) (json.RawMessage, error) {
	t.mu.Lock()
	t.nextID++
	id := t.nextID
	ch := make(chan *rpcResponse, 1)
	t.pending[id] = ch
	t.mu.Unlock()

	req := rpcRequest{JSONRPC: "2.0", ID: id, Method: method, Params: params}
	data, err := json.Marshal(req)
	if err != nil {
		t.dropPending(id)
		return nil, err
	}
	if _, err := t.stdin.Write(append(data, '\n')); err != nil {
		t.dropPending(id)
		return nil, fmt.Errorf("mcp server %q: write: %w", t.name, err)
	}
	select {
	case resp := <-ch:
		if resp.Error != nil {
			return nil, resp.Error
		}
		return resp.Result, nil
	case <-ctx.Done():
		t.dropPending(id)
		return nil, ctx.Err()
	case <-t.done:
		err := fmt.Errorf("mcp server %q connection closed", t.name)
		if tail := strings.TrimSpace(t.Stderr()); tail != "" {
			err = fmt.Errorf("%w; stderr tail: %s", err, tail)
		}
		return nil, err
	}
}

func (t *StdioTransport) dropPending(id int64) {
	t.mu.Lock()
	delete(t.pending, id)
	t.mu.Unlock()
}

func (t *StdioTransport) failPending(err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for id, ch := range t.pending {
		ch <- &rpcResponse{Error: &rpcError{Code: -1, Message: err.Error()}}
		delete(t.pending, id)
	}
}

func (t *StdioTransport) Notify(method string, params interface{}) error {
	data, err := json.Marshal(rpcNotification{JSONRPC: "2.0", Method: method, Params: params})
	if err != nil {
		return err
	}
	_, err = t.stdin.Write(append(data, '\n'))
	return err
}

func (t *StdioTransport) Close() error {
	_ = t.stdin.Close()
	select {
	case <-t.done:
	case <-time.After(3 * time.Second):
		t.closeOnce.Do(func() {
			if t.cmd.Process != nil {
				_ = t.cmd.Process.Kill()
			}
		})
	}
	return nil
}

// --- streamable HTTP transport ---

// HTTPConfig describes a streamable-HTTP MCP endpoint.
type HTTPConfig struct {
	Name    string
	URL     string
	Headers map[string]string
	Timeout time.Duration // per request; 0 = 30s
}

// HTTPTransport posts JSON-RPC messages to a single endpoint and reads JSON
// or SSE responses, tracking the Mcp-Session-Id the server may assign.
type HTTPTransport struct {
	name     string
	endpoint string
	headers  map[string]string
	client   *http.Client

	mu        sync.Mutex
	nextID    int64
	sessionID string
}

func NewHTTPTransport(cfg HTTPConfig) *HTTPTransport {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return &HTTPTransport{
		name:     cfg.Name,
		endpoint: cfg.URL,
		headers:  cfg.Headers,
		client:   &http.Client{Timeout: timeout},
	}
}

func (t *HTTPTransport) post(ctx context.Context, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.endpoint, strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	t.mu.Lock()
	if t.sessionID != "" {
		req.Header.Set("Mcp-Session-Id", t.sessionID)
	}
	t.mu.Unlock()
	for k, v := range t.headers {
		req.Header.Set(k, v)
	}
	return t.client.Do(req)
}

func (t *HTTPTransport) Send(ctx context.Context, method string, params interface{}) (json.RawMessage, error) {
	t.mu.Lock()
	t.nextID++
	id := t.nextID
	t.mu.Unlock()
	body, err := json.Marshal(rpcRequest{JSONRPC: "2.0", ID: id, Method: method, Params: params})
	if err != nil {
		return nil, err
	}
	resp, err := t.post(ctx, body)
	if err != nil {
		return nil, fmt.Errorf("mcp server %q: http post: %w", t.name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusAccepted {
		return nil, nil // notification accepted, no result
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("mcp server %q: http status %d", t.name, resp.StatusCode)
	}
	if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
		t.mu.Lock()
		t.sessionID = sid
		t.mu.Unlock()
	}
	ct := resp.Header.Get("Content-Type")
	switch {
	case strings.Contains(ct, "text/event-stream"):
		return readSSEResponse(resp.Body, id)
	default:
		var r rpcResponse
		if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
			return nil, fmt.Errorf("mcp server %q: decode response: %w", t.name, err)
		}
		if r.Error != nil {
			return nil, r.Error
		}
		return r.Result, nil
	}
}

// readSSEResponse scans the event stream until the JSON-RPC response with the
// wanted id arrives.
func readSSEResponse(body io.Reader, id int64) (json.RawMessage, error) {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var dataLines []string
	flush := func() (*rpcResponse, bool) {
		if len(dataLines) == 0 {
			return nil, false
		}
		payload := strings.Join(dataLines, "\n")
		dataLines = dataLines[:0]
		var r rpcResponse
		if err := json.Unmarshal([]byte(payload), &r); err != nil {
			return nil, false // may be a server->client request we ignore
		}
		return &r, true
	}
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case strings.HasPrefix(line, "data:"):
			dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		case line == "":
			if r, ok := flush(); ok {
				if r.ID != nil && *r.ID == id {
					if r.Error != nil {
						return nil, r.Error
					}
					return r.Result, nil
				}
			}
		}
	}
	if r, ok := flush(); ok {
		if r.ID != nil && *r.ID == id {
			if r.Error != nil {
				return nil, r.Error
			}
			return r.Result, nil
		}
	}
	return nil, fmt.Errorf("mcp server: sse stream ended without response")
}

func (t *HTTPTransport) Notify(method string, params interface{}) error {
	body, err := json.Marshal(rpcNotification{JSONRPC: "2.0", Method: method, Params: params})
	if err != nil {
		return err
	}
	resp, err := t.post(context.Background(), body)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return nil
}

func (t *HTTPTransport) Close() error {
	// HTTP has no persistent connection; DELETE the session per spec when one exists.
	t.mu.Lock()
	sid := t.sessionID
	t.sessionID = ""
	t.mu.Unlock()
	if sid == "" || t.endpoint == "" {
		return nil
	}
	req, err := http.NewRequest(http.MethodDelete, t.endpoint, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Mcp-Session-Id", sid)
	resp, err := t.client.Do(req)
	if err != nil {
		return nil
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return nil
}

func mustMarshal(v interface{}) json.RawMessage {
	data, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("{}")
	}
	return data
}
