package mcp

import (
	"context"
	"encoding/json"
	"testing"

	"tiny-code/internal/config"
	"tiny-code/internal/logger"
)

func testLogger(t *testing.T) *logger.Logger {
	t.Helper()
	l, _ := logger.New(t.TempDir(), true)
	return l
}

func newTestManager(t *testing.T, extra map[string]config.MCPServerConfig) *Manager {
	t.Helper()
	bin := buildFakeServer(t)
	servers := map[string]config.MCPServerConfig{
		"fake": {Command: bin, TimeoutSeconds: 10},
	}
	for name, cfg := range extra {
		servers[name] = cfg
	}
	return NewManager(servers, testLogger(t))
}

func TestManagerStartDiscoverAndCall(t *testing.T) {
	m := newTestManager(t, nil)
	m.Start(context.Background())

	status := m.Status()
	if len(status) != 1 || status[0].Name != "fake" || status[0].State != "connected" {
		t.Fatalf("status = %+v, want fake connected", status)
	}
	if status[0].ServerInfo != "fake-mcp 1.2.3" {
		t.Errorf("serverInfo = %q", status[0].ServerInfo)
	}
	if status[0].Tools != 1 || status[0].Resources != 1 || status[0].Prompts != 1 {
		t.Errorf("catalog counts = %d/%d/%d, want 1/1/1", status[0].Tools, status[0].Resources, status[0].Prompts)
	}

	tools := m.Tools()
	if len(tools) != 1 || tools[0].Server != "fake" || tools[0].Tool.Name != "echo" {
		t.Fatalf("tools = %+v", tools)
	}
	if !m.HasResources() || !m.HasPrompts() {
		t.Error("expected resources and prompts to be discovered")
	}

	result, err := m.CallTool(context.Background(), "fake", "echo", json.RawMessage(`{"a":1}`), 0)
	if err != nil {
		t.Fatal(err)
	}
	if result.Text() != `echo: {"a":1}` {
		t.Errorf("CallTool = %q", result.Text())
	}

	if _, err := m.CallTool(context.Background(), "missing-server", "echo", nil, 0); err == nil {
		t.Error("expected error calling tool on unknown server")
	}
	m.Close()
	if _, ok := m.Client("fake"); ok {
		t.Error("client should be gone after Close")
	}
}

func TestManagerDisabledAndFailingServers(t *testing.T) {
	m := newTestManager(t, map[string]config.MCPServerConfig{
		"off":      {Command: "anything", Disabled: true},
		"badcmd":   {Command: "definitely-not-a-real-binary-xyz"},
		"nofield":  {Args: []string{"a"}},
		"connfail": {URL: "http://127.0.0.1:1/nope", TimeoutSeconds: 1},
	})
	m.Start(context.Background())

	byName := map[string]ServerStatus{}
	for _, s := range m.Status() {
		byName[s.Name] = s
	}
	if s := byName["fake"]; s.State != "connected" {
		t.Errorf("fake state = %s (%s)", s.State, s.Error)
	}
	if s := byName["off"]; s.State != "disabled" {
		t.Errorf("off state = %s, want disabled", s.State)
	}
	if s := byName["badcmd"]; s.State != "error" || s.Error == "" {
		t.Errorf("badcmd = %+v, want error", s)
	}
	if s := byName["nofield"]; s.State != "error" {
		t.Errorf("nofield = %+v, want error (neither command nor url)", s)
	}
	if s := byName["connfail"]; s.State != "error" {
		t.Errorf("connfail = %+v, want error", s)
	}

	// EnabledServers skips disabled ones
	for _, name := range m.EnabledServers() {
		if name == "off" {
			t.Error("disabled server must not be in EnabledServers")
		}
	}

	// Reconnect of a disabled server flips it back to disabled cleanly.
	if err := m.Reconnect(context.Background(), "off"); err != nil {
		t.Errorf("Reconnect(off) = %v", err)
	}
	if _, ok := m.Client("fake"); !ok {
		t.Error("fake client should survive other reconnects")
	}
	m.Close()
}

func TestManagerRefreshPicksUpChanges(t *testing.T) {
	m := newTestManager(t, nil)
	m.Start(context.Background())
	if err := m.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(m.Tools()) != 1 {
		t.Errorf("tools after refresh = %d, want 1", len(m.Tools()))
	}
	m.Close()
}
