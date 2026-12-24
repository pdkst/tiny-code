package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"sync"
)

// maxLineBytes caps one ndjson frame; diffs and file contents ride in single
// messages, so the default 64 KiB scanner limit is far too small.
const maxLineBytes = 16 << 20

// rpcConn speaks newline-delimited JSON-RPC 2.0 on one direction pair.
// Inbound requests are dispatched to handler on their own goroutine (a
// session/prompt turn runs long and session/cancel must still get through);
// all writes are serialized to keep protocol frames intact.
type rpcConn struct {
	in  *bufio.Scanner
	out io.Writer

	outMu sync.Mutex
	// callMu guards the outgoing request id counter and pending map.
	callMu  sync.Mutex
	nextID  int64
	pending map[int64]chan *rpcMessage

	// onDrain runs when the inbound stream ends but before serve waits for
	// the in-flight request goroutines — the server cancels its active run so
	// those goroutines can finish writing their responses and let the
	// process exit instead of hanging on a forever-running prompt.
	onDrain func()
	wg      sync.WaitGroup

	closeOnce sync.Once
	done      chan struct{}
}

// handler processes one client request and returns the result (or error).
type handler func(method string, params json.RawMessage) (any, *rpcError)

// notifyHandler processes client notifications.
type notifyHandler func(method string, params json.RawMessage)

func newRPCConn(in io.Reader, out io.Writer) *rpcConn {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64<<10), maxLineBytes)
	return &rpcConn{
		in:      sc,
		out:     out,
		pending: map[int64]chan *rpcMessage{},
		done:    make(chan struct{}),
	}
}

// serve reads messages until the stream ends and the in-flight dispatches
// return. It never writes protocol errors for notifications.
func (c *rpcConn) serve(handle handler, onNotify notifyHandler) {
	for c.in.Scan() {
		line := c.in.Bytes()
		if len(line) == 0 {
			continue
		}
		var msg rpcMessage
		if err := json.Unmarshal(line, &msg); err != nil {
			c.replyErr(nil, &rpcError{Code: errParse, Message: "invalid JSON: " + err.Error()})
			continue
		}
		if msg.Method == "" {
			// A response to one of our outgoing calls (e.g. request_permission).
			c.resolveCall(&msg)
			continue
		}
		if msg.ID == nil {
			if onNotify != nil {
				onNotify(msg.Method, msg.Params)
			}
			continue
		}
		// Requests run concurrently so a long prompt turn does not starve
		// session/cancel or session/set_mode.
		c.wg.Add(1)
		go func(id json.RawMessage, method string, params json.RawMessage) {
			defer c.wg.Done()
			result, rpcErr := handle(method, params)
			if rpcErr != nil {
				c.replyErr(id, rpcErr)
				return
			}
			c.replyResult(id, result)
		}(append(json.RawMessage(nil), msg.ID...), msg.Method, msg.Params)
	}
	if c.onDrain != nil {
		c.onDrain()
	}
	c.wg.Wait()
	c.closeOnce.Do(func() { close(c.done) })
}

// wait waits until the inbound stream is closed (not the in-flight calls).
func (c *rpcConn) wait() { <-c.done }

// replyResult sends a successful response for the given request id.
func (c *rpcConn) replyResult(id json.RawMessage, result any) {
	data, err := json.Marshal(result)
	if err != nil {
		c.replyErr(id, &rpcError{Code: errInternal, Message: err.Error()})
		return
	}
	c.write(rpcMessage{JSONRPC: "2.0", ID: id, Result: data})
}

// replyErr sends an error response; a nil id (parse errors on notifications)
// is answered with a null id per JSON-RPC 2.0.
func (c *rpcConn) replyErr(id json.RawMessage, rpcErr *rpcError) {
	c.write(rpcMessage{JSONRPC: "2.0", ID: id, Error: rpcErr})
}

// notify sends a notification (no response expected).
func (c *rpcConn) notify(method string, params any) error {
	data, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return c.write(rpcMessage{JSONRPC: "2.0", Method: method, Params: data})
}

// call performs a server→client request and waits for the matching response.
func (c *rpcConn) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	c.callMu.Lock()
	c.nextID++
	id := c.nextID
	ch := make(chan *rpcMessage, 1)
	c.pending[id] = ch
	c.callMu.Unlock()

	idJSON, _ := json.Marshal(id)
	data, err := json.Marshal(params)
	if err != nil {
		c.dropPending(id)
		return nil, err
	}
	if err := c.write(rpcMessage{JSONRPC: "2.0", ID: idJSON, Method: method, Params: data}); err != nil {
		c.dropPending(id)
		return nil, err
	}
	select {
	case <-ctx.Done():
		c.dropPending(id)
		return nil, ctx.Err()
	case resp := <-ch:
		if resp.Error != nil {
			return nil, resp.Error
		}
		return resp.Result, nil
	case <-c.done:
		return nil, fmt.Errorf("connection closed")
	}
}

// resolveCall routes a client response to the pending outgoing call.
func (c *rpcConn) resolveCall(msg *rpcMessage) {
	var id int64
	if err := json.Unmarshal(msg.ID, &id); err != nil {
		return
	}
	c.callMu.Lock()
	ch, ok := c.pending[id]
	delete(c.pending, id)
	c.callMu.Unlock()
	if ok {
		ch <- msg
	}
}

func (c *rpcConn) dropPending(id int64) {
	c.callMu.Lock()
	delete(c.pending, id)
	c.callMu.Unlock()
}

// write emits one ndjson frame; all protocol writes funnel through here.
func (c *rpcConn) write(msg rpcMessage) error {
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	c.outMu.Lock()
	defer c.outMu.Unlock()
	if _, err := c.out.Write(append(data, '\n')); err != nil {
		return err
	}
	return nil
}

// parseID renders a request id for logging; ACP ids are numbers or strings.
func parseID(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "?"
	}
	if n, err := strconv.ParseInt(string(raw), 10, 64); err == nil {
		return strconv.FormatInt(n, 10)
	}
	return string(raw)
}
