package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// processProbe speaks newline-delimited JSON-RPC to the actual production binary.
// No SQL credentials, vault settings, or local .env are inherited by that binary.
type processProbe struct {
	cmd      *exec.Cmd
	input    io.WriteCloser
	output   io.ReadCloser
	lines    chan []byte
	readDone chan error
	exited   chan error
}

func buildProbeBinary(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("subprocess build disabled with -short")
	}
	name := "mssql-probe"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	binary := filepath.Join(t.TempDir(), name)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "build", "-o", binary, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build probe binary: %v\n%s", err, out)
	}
	return binary
}

func launchProbe(t *testing.T, binary string) *processProbe {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	cmd := exec.CommandContext(ctx, binary)
	cmd.Dir = filepath.Dir(binary)
	// Deliberately use an allowlist rather than inheriting environment secrets.
	for _, key := range []string{"SYSTEMROOT", "WINDIR", "TEMP", "TMP", "HOME", "USERPROFILE"} {
		if value, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	cmd.Env = append(cmd.Env, "MSSQL_IGNORE_LOCAL_ENV=true", "MSSQL_READ_ONLY=true", "MSSQL_DYNAMIC_MODE=false")
	cmd.Stderr = io.Discard
	input, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		_ = input.Close()
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		cancel()
		_ = input.Close()
		_ = output.Close()
		t.Fatal(err)
	}
	p := &processProbe{cmd: cmd, input: input, output: output, lines: make(chan []byte, 64), readDone: make(chan error, 1), exited: make(chan error, 1)}
	// Reader exits on EOF, a closed pipe, or the bounded process context.
	go func() {
		scanner := bufio.NewScanner(output)
		scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
		defer func() { p.readDone <- scanner.Err(); close(p.lines) }()
		for scanner.Scan() {
			line := append([]byte(nil), scanner.Bytes()...)
			select {
			case p.lines <- line:
			case <-ctx.Done():
				return
			}
		}
	}()
	// Wait only after the reader is finished, as required by StdoutPipe.
	go func() { <-p.readDone; p.exited <- cmd.Wait() }()
	t.Cleanup(func() {
		_ = input.Close()
		cancel()
		_ = output.Close()
		select {
		case <-p.exited:
		case <-time.After(3 * time.Second):
			t.Error("probe process did not exit during cleanup")
		}
	})
	return p
}

func (p *processProbe) send(t *testing.T, frame string) {
	t.Helper()
	if _, err := io.WriteString(p.input, frame+"\n"); err != nil {
		t.Fatalf("send frame: %v", err)
	}
}

func (p *processProbe) receive(t *testing.T) wireMessage {
	t.Helper()
	select {
	case raw, ok := <-p.lines:
		if !ok {
			t.Fatal("process stdout closed before a response")
		}
		var msg wireMessage
		if err := json.Unmarshal(raw, &msg); err != nil {
			t.Fatalf("non-JSON stdout: %v: %.200s", err, raw)
		}
		if msg.JSONRPC != "2.0" {
			t.Fatalf("non-MCP stdout: %.200s", raw)
		}
		if (msg.Error == nil) == (len(msg.Result) == 0) {
			t.Fatalf("response must have exactly one result or error: %.200s", raw)
		}
		return msg
	case <-time.After(4 * time.Second):
		t.Fatal("no response within 4 seconds")
	}
	return wireMessage{}
}

func (p *processProbe) initialize(t *testing.T, version string) {
	t.Helper()
	p.send(t, fmt.Sprintf("{\"jsonrpc\":\"2.0\",\"id\":\"init\",\"method\":\"initialize\",\"params\":{\"protocolVersion\":%q,\"capabilities\":{},\"clientInfo\":{\"name\":\"process-probe\",\"version\":\"1\"}}}", version))
	msg := p.receive(t)
	if msg.Error != nil {
		t.Fatalf("initialize: %+v", msg.Error)
	}
	var result InitializeResult
	if err := json.Unmarshal(msg.Result, &result); err != nil {
		t.Fatal(err)
	}
	if result.ProtocolVersion != supportedProtocolVersion {
		t.Fatalf("negotiated %q", result.ProtocolVersion)
	}
	p.send(t, "{\"jsonrpc\":\"2.0\",\"method\":\"notifications/initialized\"}")
}

func expectProbeError(t *testing.T, msg wireMessage, code int) {
	t.Helper()
	if msg.Error == nil || msg.Error.Code != code {
		t.Fatalf("expected %d, got %+v", code, msg)
	}
}

func TestStdioProcess(t *testing.T) {
	binary := buildProbeBinary(t)
	t.Run("negotiation", func(t *testing.T) {
		for _, version := range []string{"2025-11-25", "2099-01-01", "2024-11-05"} {
			t.Run(version, func(t *testing.T) { p := launchProbe(t, binary); p.initialize(t, version) })
		}
	})
	t.Run("malformed_initialize_then_recovery", func(t *testing.T) {
		p := launchProbe(t, binary)
		p.send(t, "{\"jsonrpc\":\"2.0\",\"id\":0,\"method\":\"initialize\",\"params\":{\"protocolVersion\":42}}")
		expectProbeError(t, p.receive(t), -32602)
		p.initialize(t, "2025-11-25")
	})
	t.Run("jsonrpc_errors_then_recovery", func(t *testing.T) {
		p := launchProbe(t, binary)
		p.initialize(t, "2025-11-25")
		cases := []struct {
			name, frame string
			code        int
		}{
			{"broken_object", "{", -32700},
			{"broken_array", "[", -32700},
			{"broken_scalar", "tru", -32700},
			{"valid_scalar", "true", -32600},
			{"null_id", "{\"jsonrpc\":\"2.0\",\"id\":null,\"method\":\"ping\"}", -32600},
			{"fractional_id", "{\"jsonrpc\":\"2.0\",\"id\":1.5,\"method\":\"ping\"}", -32600},
			{"missing_method", "{\"jsonrpc\":\"2.0\",\"id\":3}", -32600},
			{"batch", "[{\"jsonrpc\":\"2.0\",\"id\":4,\"method\":\"ping\"}]", -32600},
			{"unknown_method", "{\"jsonrpc\":\"2.0\",\"id\":5,\"method\":\"unknown\"}", -32601},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) { p.send(t, tc.frame); expectProbeError(t, p.receive(t), tc.code) })
		}
		p.send(t, "{\"jsonrpc\":\"2.0\",\"id\":\"recovered\",\"method\":\"ping\"}")
		if msg := p.receive(t); msg.Error != nil || string(msg.ID) != "\"recovered\"" {
			t.Fatalf("recovery: %+v", msg)
		}
	})
	t.Run("ids_and_notifications", func(t *testing.T) {
		p := launchProbe(t, binary)
		p.initialize(t, "2025-11-25")
		p.send(t, "{\"jsonrpc\":\"2.0\",\"method\":\"ping\"}")
		p.send(t, "{\"jsonrpc\":\"2.0\",\"method\":\"notifications/cancelled\",\"params\":{\"requestId\":\"unknown\"}}")
		for _, id := range []string{"9007199254740993", "-9223372036854775809", "\"unicode-ñ\""} {
			p.send(t, fmt.Sprintf("{\"jsonrpc\":\"2.0\",\"id\":%s,\"method\":\"ping\"}", id))
			if msg := p.receive(t); msg.Error != nil || string(msg.ID) != id {
				t.Fatalf("id %s: %+v", id, msg)
			}
		}
	})
	t.Run("oversize_then_ping", func(t *testing.T) {
		p := launchProbe(t, binary)
		p.initialize(t, "2025-11-25")
		p.send(t, strings.Repeat("x", 4*1024*1024+1))
		expectProbeError(t, p.receive(t), -32600)
		p.send(t, "{\"jsonrpc\":\"2.0\",\"id\":\"after-size\",\"method\":\"ping\"}")
		if msg := p.receive(t); msg.Error != nil || string(msg.ID) != "\"after-size\"" {
			t.Fatalf("after oversize: %+v", msg)
		}
	})
	t.Run("tools_and_clean_eof", func(t *testing.T) {
		p := launchProbe(t, binary)
		p.initialize(t, "2025-11-25")
		p.send(t, "{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/list\"}")
		msg := p.receive(t)
		var list ToolsListResult
		if err := json.Unmarshal(msg.Result, &list); err != nil || len(list.Tools) != 6 {
			t.Fatalf("catalog: %+v, %v", msg, err)
		}
		if err := p.input.Close(); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-p.exited:
			if err != nil {
				t.Fatalf("EOF exit: %v", err)
			}
			// Return the observed exit to cleanup so it need not wait again.
			p.exited <- err
		case <-time.After(7 * time.Second):
			t.Fatal("EOF shutdown exceeded limit")
		}
	})
	t.Run("broken_output", func(t *testing.T) {
		p := launchProbe(t, binary)
		if err := p.output.Close(); err != nil {
			t.Fatal(err)
		}
		p.send(t, "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"ping\"}")
		select {
		case err := <-p.exited:
			p.exited <- err // A broken pipe may produce a nonzero exit on Unix.
		case <-time.After(7 * time.Second):
			t.Fatal("broken output did not stop process")
		}
	})
}
