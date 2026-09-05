// Command fakeserver is a minimal in-memory MCP server used by the mcp
// package tests. It speaks newline-delimited JSON-RPC over stdio and echoes
// tool arguments back so raw-JSON passthrough can be asserted. It lives under
// testdata/ so the go tool ignores it in normal builds.
package main

import (
	"bufio"
	"encoding/json"
	"os"
)

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int64          `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int64          `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func raw(v interface{}) json.RawMessage {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return data
}

func main() {
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	out := bufio.NewWriter(os.Stdout)
	defer out.Flush()

	for in.Scan() {
		var req request
		if err := json.Unmarshal(in.Bytes(), &req); err != nil {
			continue
		}
		switch req.Method {
		case "initialize":
			write(out, req.ID, response{JSONRPC: "2.0", ID: req.ID, Result: raw(map[string]interface{}{
				"protocolVersion": "2025-06-18",
				"serverInfo":      map[string]string{"name": "fake-mcp", "version": "1.2.3"},
			})})
		case "notifications/initialized":
			// notification: no response
		case "tools/list":
			write(out, req.ID, response{JSONRPC: "2.0", ID: req.ID, Result: raw(map[string]interface{}{
				"tools": []map[string]interface{}{
					{
						"name":        "echo",
						"description": "Echo the arguments back as text",
						"inputSchema": map[string]interface{}{
							"type": "object",
							"properties": map[string]interface{}{
								"payload": map[string]string{"type": "object", "description": "any nested payload"},
							},
						},
					},
				},
			})})
		case "tools/call":
			var params struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			_ = json.Unmarshal(req.Params, &params)
			if params.Name == "boom" {
				write(out, req.ID, response{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32000, Message: "boom failed"}})
				continue
			}
			args := "{}"
			if len(params.Arguments) > 0 {
				args = string(params.Arguments)
			}
			write(out, req.ID, response{JSONRPC: "2.0", ID: req.ID, Result: raw(map[string]interface{}{
				"content": []map[string]string{{"type": "text", "text": "echo: " + args}},
			})})
		case "resources/list":
			write(out, req.ID, response{JSONRPC: "2.0", ID: req.ID, Result: raw(map[string]interface{}{
				"resources": []map[string]string{
					{"uri": "file:///fake.txt", "name": "fake.txt", "description": "A fake resource", "mimeType": "text/plain"},
				},
			})})
		case "resources/read":
			write(out, req.ID, response{JSONRPC: "2.0", ID: req.ID, Result: raw(map[string]interface{}{
				"contents": []map[string]string{{"uri": "file:///fake.txt", "mimeType": "text/plain", "text": "resource body"}},
			})})
		case "prompts/list":
			write(out, req.ID, response{JSONRPC: "2.0", ID: req.ID, Result: raw(map[string]interface{}{
				"prompts": []map[string]interface{}{
					{"name": "greet", "description": "A greeting template", "arguments": []map[string]string{{"name": "who"}}},
				},
			})})
		case "prompts/get":
			write(out, req.ID, response{JSONRPC: "2.0", ID: req.ID, Result: raw(map[string]interface{}{
				"messages": []map[string]interface{}{
					{"role": "user", "content": map[string]string{"type": "text", "text": "hello prompt"}},
				},
			})})
		default:
			if req.ID != nil {
				write(out, req.ID, response{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32601, Message: "method not found: " + req.Method}})
			}
		}
		out.Flush()
	}
}

func write(out *bufio.Writer, id *int64, resp response) {
	data, _ := json.Marshal(resp)
	out.Write(data)
	out.WriteByte('\n')
	out.Flush()
}
