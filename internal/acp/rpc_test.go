package acp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"
)

// startTestConn wires a conn to the test through two pipes and runs serve in
// the background. The test plays the protocol peer: writeTo sends frames,
// readFrom receives them.
func startTestConn(handle handler, onNotify notifyHandler) (writeTo io.WriteCloser, readFrom io.ReadCloser) {
	serverInR, clientW := io.Pipe()
	clientR, serverW := io.Pipe()
	conn := newRPCConn(serverInR, serverW)
	go conn.serve(handle, onNotify)
	return clientW, clientR
}

func sendLine(t *testing.T, w io.Writer, v any) {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if _, err := w.Write(append(data, '\n')); err != nil {
		t.Fatalf("write: %v", err)
	}
}

// recvLine reads one ndjson frame with a timeout so a broken server fails the
// test instead of hanging it.
func recvLine(t *testing.T, r io.Reader) map[string]any {
	t.Helper()
	type result struct {
		line string
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		line, err := bufio.NewReader(r).ReadString('\n')
		ch <- result{line, err}
	}()
	select {
	case res := <-ch:
		if res.err != nil {
			t.Fatalf("read: %v", res.err)
		}
		var msg map[string]any
		if err := json.Unmarshal([]byte(res.line), &msg); err != nil {
			t.Fatalf("unmarshal %q: %v", res.line, err)
		}
		return msg
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for a protocol frame")
		return nil
	}
}

func TestServeRepliesToRequests(t *testing.T) {
	w, r := startTestConn(func(method string, params json.RawMessage) (any, *rpcError) {
		if method != "ping" {
			return nil, &rpcError{Code: errMethodNotFound, Message: "nope"}
		}
		return map[string]string{"pong": "ok"}, nil
	}, nil)

	sendLine(t, w, map[string]any{"jsonrpc": "2.0", "id": 7, "method": "ping"})
	resp := recvLine(t, r)
	if resp["id"].(float64) != 7 {
		t.Fatalf("id mismatch: %v", resp["id"])
	}
	result := resp["result"].(map[string]any)
	if result["pong"] != "ok" {
		t.Fatalf("result mismatch: %v", result)
	}

	sendLine(t, w, map[string]any{"jsonrpc": "2.0", "id": 8, "method": "nope"})
	resp = recvLine(t, r)
	errObj := resp["error"].(map[string]any)
	if errObj["code"].(float64) != errMethodNotFound {
		t.Fatalf("expected -32601, got %v", errObj)
	}
}

func TestServeMalformedLine(t *testing.T) {
	w, r := startTestConn(func(string, json.RawMessage) (any, *rpcError) { return nil, nil }, nil)
	if _, err := w.Write([]byte("this is not json\n")); err != nil {
		t.Fatalf("write: %v", err)
	}
	resp := recvLine(t, r)
	errObj := resp["error"].(map[string]any)
	if errObj["code"].(float64) != errParse {
		t.Fatalf("expected parse error, got %v", errObj)
	}
}

func TestServeDispatchesNotifications(t *testing.T) {
	notified := make(chan string, 1)
	w, _ := startTestConn(nil, func(method string, params json.RawMessage) {
		notified <- method
	})
	sendLine(t, w, map[string]any{"jsonrpc": "2.0", "method": "hello", "params": map[string]any{"x": 1}})
	select {
	case method := <-notified:
		if method != "hello" {
			t.Fatalf("unexpected notification %q", method)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("notification not delivered")
	}
}

func TestConnCallRoundTrip(t *testing.T) {
	// The conn sits on the "server" side; the test peer answers its outgoing
	// calls like a client would for session/request_permission.
	serverInR, clientW := io.Pipe()
	clientR, serverW := io.Pipe()
	conn := newRPCConn(serverInR, serverW)

	// The test peer: read the request, echo a result with the same id.
	go func() {
		reader := bufio.NewReader(clientR)
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			var msg rpcMessage
			if json.Unmarshal([]byte(line), &msg) != nil {
				continue
			}
			resp := map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(msg.ID), "result": map[string]any{"outcome": "selected"}}
			data, _ := json.Marshal(resp)
			clientW.Write(append(data, '\n'))
		}
	}()

	go conn.serve(func(string, json.RawMessage) (any, *rpcError) { return nil, nil }, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	raw, err := conn.call(ctx, "session/request_permission", map[string]any{"q": 1})
	if err != nil {
		t.Fatalf("call failed: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal result: %v", err)
	}
	if out["outcome"] != "selected" {
		t.Fatalf("unexpected result %v", out)
	}
}

func TestConnCallError(t *testing.T) {
	serverInR, clientW := io.Pipe()
	clientR, serverW := io.Pipe()
	conn := newRPCConn(serverInR, serverW)
	go func() {
		reader := bufio.NewReader(clientR)
		line, _ := reader.ReadString('\n')
		var msg rpcMessage
		_ = json.Unmarshal([]byte(line), &msg)
		fmt.Fprintf(clientW, `{"jsonrpc":"2.0","id":%s,"error":{"code":-1,"message":"denied"}}`+"\n", msg.ID)
	}()
	go conn.serve(nil, nil)
	_, err := conn.call(context.Background(), "session/request_permission", nil)
	if err == nil || err.Error() != "denied" {
		t.Fatalf("expected denied error, got %v", err)
	}
}

func TestConnNotify(t *testing.T) {
	var out bytes.Buffer
	conn := newRPCConn(nil, &out)
	if err := conn.notify("session/update", map[string]any{"a": 1}); err != nil {
		t.Fatalf("notify: %v", err)
	}
	if want := `"method":"session/update"`; !strings.Contains(out.String(), want) {
		t.Fatalf("frame %q missing %q", out.String(), want)
	}
}
