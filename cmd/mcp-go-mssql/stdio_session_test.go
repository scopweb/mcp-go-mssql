package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func startSession(t *testing.T, setup func(*stdioSession, *MCPMSSQLServer)) (*io.PipeWriter, <-chan string, func()) {
	t.Helper()
	server := newTestMCPServer()
	sess := newStdioSession(server, nil)
	sess.shutdownWait = 400 * time.Millisecond
	if setup != nil {
		setup(sess, server)
	}
	if sess.handle == nil {
		sess.handle = server.handleRequest
	}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	lines := make(chan string, 32)
	go func() {
		sc := bufio.NewScanner(outR)
		sc.Buffer(make([]byte, 64*1024), 8*1024*1024)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	done := make(chan struct{})
	go func() {
		_ = sess.serve(context.Background(), inR, outW)
		_ = outW.Close()
		close(done)
	}()
	stop := func() {
		_ = inW.Close()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("session did not exit")
		}
	}
	t.Cleanup(stop)
	return inW, lines, stop
}

func mustWrite(t *testing.T, w io.Writer, line string) {
	t.Helper()
	if _, err := io.WriteString(w, line+"\n"); err != nil {
		t.Fatalf("write: %v", err)
	}
}

func nextLine(t *testing.T, lines <-chan string) string {
	t.Helper()
	select {
	case line, ok := <-lines:
		if !ok {
			t.Fatal("session output closed")
		}
		return line
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for session output")
	}
	return ""
}

func handshake(t *testing.T, w io.Writer, lines <-chan string) {
	t.Helper()
	mustWrite(t, w, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`)
	line := nextLine(t, lines)
	if !strings.Contains(line, `"protocolVersion":"2025-11-25"`) {
		t.Fatalf("initialize response: %s", line)
	}
	mustWrite(t, w, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
}

func TestStudioPingNotBlockedByTool(t *testing.T) {
	release := make(chan struct{})
	var started atomic.Int32
	w, lines, _ := startSession(t, func(sess *stdioSession, server *MCPMSSQLServer) {
		sess.handle = func(req MCPRequest) *MCPResponse {
			if req.Method == "tools/call" {
				started.Add(1)
				<-release
				return &MCPResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]interface{}{"ok": true}}
			}
			return server.handleRequest(req)
		}
	})
	handshake(t, w, lines)
	mustWrite(t, w, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_database_info","arguments":{}}}`)
	deadline := time.Now().Add(time.Second)
	for started.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if started.Load() != 1 {
		t.Fatal("tool handler did not start")
	}
	mustWrite(t, w, `{"jsonrpc":"2.0","id":"ping-1","method":"ping"}`)
	ping := nextLine(t, lines)
	if !strings.Contains(ping, `"id":"ping-1"`) || !strings.Contains(ping, `"result":{}`) {
		t.Fatalf("ping was not answered while the tool was running: %s", ping)
	}
	close(release)
	tool := nextLine(t, lines)
	if !strings.Contains(tool, `"id":2`) {
		t.Fatalf("tool response: %s", tool)
	}
}

func TestTimeoutDoesNotReleaseExecutionSlot(t *testing.T) {
	release := make(chan struct{})
	var started atomic.Int32
	w, lines, _ := startSession(t, func(sess *stdioSession, server *MCPMSSQLServer) {
		sess.requestDeadline = 40 * time.Millisecond
		sess.handle = func(req MCPRequest) *MCPResponse {
			if req.Method == "tools/call" {
				n := started.Add(1)
				if n == 1 {
					<-release
				}
				return &MCPResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]interface{}{"n": n}}
			}
			return server.handleRequest(req)
		}
	})
	handshake(t, w, lines)
	mustWrite(t, w, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"query_database","arguments":{"query":"SELECT 1"}}}`)
	timeout := nextLine(t, lines)
	if !strings.Contains(timeout, `"code":-32603`) {
		t.Fatalf("expected timeout response, got %s", timeout)
	}
	mustWrite(t, w, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"dynamic_connect","arguments":{"alias":"APP"}}}`)
	time.Sleep(120 * time.Millisecond)
	if started.Load() != 1 {
		t.Fatalf("second call started while the timed-out handler was still running: %d", started.Load())
	}
	close(release)
	second := nextLine(t, lines)
	if !strings.Contains(second, `"id":3`) {
		t.Fatalf("second call response: %s", second)
	}
	if started.Load() != 2 {
		t.Fatalf("calls started = %d, want 2", started.Load())
	}
}

func TestCancelDoesNotRetryOrRespond(t *testing.T) {
	var started atomic.Int32
	w, lines, _ := startSession(t, func(sess *stdioSession, server *MCPMSSQLServer) {
		sess.handle = func(req MCPRequest) *MCPResponse {
			if req.Method == "tools/call" {
				started.Add(1)
				<-server.requestContext().Done()
				return &MCPResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]interface{}{"late": true}}
			}
			return server.handleRequest(req)
		}
	})
	handshake(t, w, lines)
	mustWrite(t, w, `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"query_database","arguments":{"query":"UPDATE t SET a=1"}}}`)
	deadline := time.Now().Add(time.Second)
	for started.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	mustWrite(t, w, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":7,"reason":"user cancelled"}}`)
	mustWrite(t, w, `{"jsonrpc":"2.0","id":"after-cancel","method":"ping"}`)
	line := nextLine(t, lines)
	if strings.Contains(line, `"id":7`) {
		t.Fatalf("cancelled request must not receive a response: %s", line)
	}
	if !strings.Contains(line, `"id":"after-cancel"`) {
		t.Fatalf("ping after cancel: %s", line)
	}
	if started.Load() != 1 {
		t.Fatalf("cancelled call was retried: started=%d", started.Load())
	}
}

func TestPrematureRequestAndRepeatedInitialize(t *testing.T) {
	w, lines, _ := startSession(t, nil)
	mustWrite(t, w, `{"jsonrpc":"2.0","id":"early","method":"tools/list"}`)
	early := nextLine(t, lines)
	if !strings.Contains(early, `"code":-32600`) {
		t.Fatalf("premature tools/list: %s", early)
	}
	mustWrite(t, w, `{"jsonrpc":"2.0","id":"early-ping","method":"ping"}`)
	ping := nextLine(t, lines)
	if !strings.Contains(ping, `"result":{}`) {
		t.Fatalf("ping before initialize: %s", ping)
	}
	handshake(t, w, lines)
	mustWrite(t, w, `{"jsonrpc":"2.0","id":9,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`)
	repeat := nextLine(t, lines)
	if !strings.Contains(repeat, `"code":-32600`) {
		t.Fatalf("repeated initialize after operational: %s", repeat)
	}
}

func TestJSONRPCWireRules(t *testing.T) {
	w, lines, _ := startSession(t, nil)
	mustWrite(t, w, "{")
	parse := nextLine(t, lines)
	if !strings.Contains(parse, `"code":-32700`) || !strings.Contains(parse, `"id":null`) {
		t.Fatalf("parse error: %s", parse)
	}
	mustWrite(t, w, `{"jsonrpc":"2.0","id":null,"method":"ping"}`)
	nullID := nextLine(t, lines)
	if !strings.Contains(nullID, `"code":-32600`) || !strings.Contains(nullID, "must not be null") {
		t.Fatalf("null id: %s", nullID)
	}
	mustWrite(t, w, `{"jsonrpc":"2.0","method":"ping"}`)
	mustWrite(t, w, `{"jsonrpc":"2.0","id":9007199254740993,"method":"ping"}`)
	big := nextLine(t, lines)
	if !strings.Contains(big, `"id":9007199254740993`) {
		t.Fatalf("integer id was not preserved: %s", big)
	}
	mustWrite(t, w, `[{"jsonrpc":"2.0","id":1,"method":"ping"}]`)
	batch := nextLine(t, lines)
	if !strings.Contains(batch, `"code":-32600`) || !strings.Contains(batch, "batching") {
		t.Fatalf("batch: %s", batch)
	}
	mustWrite(t, w, `{"jsonrpc":"2.0","id":"still-alive","method":"ping"}`)
	alive := nextLine(t, lines)
	if !strings.Contains(alive, `"id":"still-alive"`) {
		t.Fatalf("session desynced after rejected frames: %s", alive)
	}
}

func TestOversizeFrameDoesNotCloseSession(t *testing.T) {
	w, lines, _ := startSession(t, func(sess *stdioSession, _ *MCPMSSQLServer) {
		sess.maxFrameBytes = 80
	})
	mustWrite(t, w, strings.Repeat("x", 90))
	rejected := nextLine(t, lines)
	if !strings.Contains(rejected, `"code":-32600`) || !strings.Contains(rejected, "maximum size") {
		t.Fatalf("oversize: %s", rejected)
	}
	mustWrite(t, w, `{"jsonrpc":"2.0","id":"after-size","method":"ping"}`)
	ping := nextLine(t, lines)
	if !strings.Contains(ping, `"id":"after-size"`) {
		t.Fatalf("session closed or desynced after oversize frame: %s", ping)
	}
}

func TestWriteFailureStopsSession(t *testing.T) {
	server := newTestMCPServer()
	sess := newStdioSession(server, nil)
	sess.shutdownWait = 200 * time.Millisecond
	inR, inW := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- sess.serve(context.Background(), inR, failWriter{})
	}()
	_, _ = io.WriteString(inW, `{"jsonrpc":"2.0","id":1,"method":"ping"}`+"\n")
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("write failure must surface")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("session did not stop after a write failure")
	}
	_ = inW.Close()
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestPublishedSchemaSubset(t *testing.T) {
	server := newTestMCPServer()
	resp := server.listTools("schema")
	if resp.Error != nil {
		t.Fatalf("published schemas rejected: %+v", resp.Error)
	}
	raw, _ := json.Marshal(resp.Result)
	if strings.Contains(string(raw), "outputSchema") {
		t.Fatal("outputSchema is published without a structured-result check")
	}
	if err := validatePublishedSchema("bad", InputSchema{Type: "array"}); err == nil {
		t.Fatal("non-object schema must be rejected")
	}
}

func TestErrorTable(t *testing.T) {
	server := newTestMCPServer()
	unknownMethod := server.handleRequest(MCPRequest{JSONRPC: "2.0", ID: "m", Method: "nope"})
	if unknownMethod.Error == nil || unknownMethod.Error.Code != -32601 {
		t.Fatalf("unknown method: %+v", unknownMethod.Error)
	}
	unknownTool := server.handleRequest(MCPRequest{
		JSONRPC: "2.0", ID: "t", Method: "tools/call",
		Params: CallToolParams{Name: "not_a_tool"},
	})
	if unknownTool.Error == nil || unknownTool.Error.Code != -32602 {
		t.Fatalf("unknown tool: %+v", unknownTool.Error)
	}
	badLevel := server.handleRequest(MCPRequest{
		JSONRPC: "2.0", ID: "l", Method: "logging/setLevel",
		Params: map[string]interface{}{"level": "verbose"},
	})
	if badLevel.Error == nil || badLevel.Error.Code != -32602 {
		t.Fatalf("bad logging level: %+v", badLevel.Error)
	}
	execution := server.handleRequest(MCPRequest{
		JSONRPC: "2.0", ID: "q", Method: "tools/call",
		Params: CallToolParams{Name: "query_database", Arguments: map[string]interface{}{}},
	})
	if execution.Error != nil {
		t.Fatalf("argument mismatch must be a tool error, not protocol error: %+v", execution.Error)
	}
	result, ok := execution.Result.(CallToolResult)
	if !ok || !result.IsError {
		t.Fatalf("execution/argument failure: %+v", execution.Result)
	}
}

func TestNegotiateDoesNotAdvertiseOldVersions(t *testing.T) {
	server := newTestMCPServer()
	for _, ver := range []string{"2024-11-05", "2025-06-18", "2099-01-01"} {
		resp := server.handleRequest(MCPRequest{
			JSONRPC: "2.0", ID: ver, Method: "initialize",
			Params: InitializeParams{ProtocolVersion: ver},
		})
		raw, _ := json.Marshal(resp.Result)
		var result InitializeResult
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatalf("version %s: %v (%s)", ver, err, raw)
		}
		if result.ProtocolVersion != supportedProtocolVersion {
			t.Fatalf("version %s advertised %s", ver, result.ProtocolVersion)
		}
	}
}

func TestQueueFullStillAnswersPing(t *testing.T) {
	var started atomic.Int32
	w, lines, _ := startSession(t, func(sess *stdioSession, server *MCPMSSQLServer) {
		sess.maxPending = 1
		sess.handle = func(req MCPRequest) *MCPResponse {
			if req.Method == "tools/call" {
				n := started.Add(1)
				if n == 1 {
					<-server.requestContext().Done()
				}
				return &MCPResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]interface{}{"n": n}}
			}
			return server.handleRequest(req)
		}
	})
	handshake(t, w, lines)
	mustWrite(t, w, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"query_database","arguments":{"query":"SELECT 1"}}}`)
	deadline := time.Now().Add(time.Second)
	for started.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	mustWrite(t, w, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"query_database","arguments":{"query":"SELECT 2"}}}`)
	mustWrite(t, w, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"dynamic_connect","arguments":{"alias":"APP"}}}`)
	mustWrite(t, w, `{"jsonrpc":"2.0","id":"qping","method":"ping"}`)
	sawBusy, sawPing := false, false
	for !sawBusy || !sawPing {
		line := nextLine(t, lines)
		if strings.Contains(line, `"id":3`) {
			t.Fatalf("queued call ran or was rejected early: %s", line)
		}
		if strings.Contains(line, `"id":4`) && strings.Contains(line, `"code":-32603`) {
			sawBusy = true
		}
		if strings.Contains(line, `"id":"qping"`) {
			sawPing = true
		}
	}
	if started.Load() != 1 {
		t.Fatalf("calls started while the queue was full: %d", started.Load())
	}
}
