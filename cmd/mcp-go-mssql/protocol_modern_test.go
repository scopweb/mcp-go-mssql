package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func modernParams(extra string) string {
	meta := `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{},"io.modelcontextprotocol/clientInfo":{"name":"t","version":"1"}}`
	if extra == "" {
		return "{" + meta + "}"
	}
	return "{" + meta + "," + extra + "}"
}

func TestDiscoverBeforeInitialize(t *testing.T) {
	w, lines, _ := startSession(t, nil)
	mustWrite(t, w, `{"jsonrpc":"2.0","id":"discover-1","method":"server/discover","params":`+modernParams("")+`}`)
	line := nextLine(t, lines)
	var resp struct {
		Result map[string]interface{} `json:"result"`
		Error  *MCPError              `json:"error"`
	}
	if err := json.Unmarshal([]byte(line), &resp); err != nil {
		t.Fatalf("decode %s: %v", line, err)
	}
	if resp.Error != nil {
		t.Fatalf("discover error: %+v", resp.Error)
	}
	if resp.Result["resultType"] != "complete" {
		t.Fatalf("resultType = %v", resp.Result["resultType"])
	}
	versions, _ := resp.Result["supportedVersions"].([]interface{})
	got := map[string]bool{}
	for _, v := range versions {
		s, _ := v.(string)
		got[s] = true
	}
	if !got[modernProtocolVersion] || !got[supportedProtocolVersion] {
		t.Fatalf("supportedVersions = %v", versions)
	}
	caps, _ := resp.Result["capabilities"].(map[string]interface{})
	if _, ok := caps["logging"]; ok {
		t.Fatalf("modern discover advertised logging: %s", line)
	}
	if resp.Result["cacheScope"] != "public" {
		t.Fatalf("cacheScope = %v", resp.Result["cacheScope"])
	}
	meta, _ := resp.Result["_meta"].(map[string]interface{})
	info, _ := meta[metaKeyServerInfo].(map[string]interface{})
	if info["name"] != serverSoftwareName || info["version"] != serverSoftwareVersion {
		t.Fatalf("serverInfo = %v", info)
	}
}

func TestLegacyRequestStillRequiresInitialize(t *testing.T) {
	w, lines, _ := startSession(t, nil)
	mustWrite(t, w, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	line := nextLine(t, lines)
	if !strings.Contains(line, "not initialized") {
		t.Fatalf("legacy tools/list before initialize: %s", line)
	}
}

func TestModernToolsListDoesNotRequireInitialize(t *testing.T) {
	w, lines, _ := startSession(t, nil)
	mustWrite(t, w, `{"jsonrpc":"2.0","id":3,"method":"tools/list","params":`+modernParams("")+`}`)
	line := nextLine(t, lines)
	if strings.Contains(line, "not initialized") || strings.Contains(line, `"error"`) {
		t.Fatalf("modern tools/list: %s", line)
	}
	if !strings.Contains(line, `"resultType":"complete"`) || !strings.Contains(line, `"ttlMs"`) {
		t.Fatalf("modern tools/list missing cache fields: %s", line)
	}
}

func TestLegacyInitializeOmitsModernFields(t *testing.T) {
	s := newTestMCPServer()
	resp := s.handleRequest(MCPRequest{
		JSONRPC: "2.0",
		ID:      1,
		Method:  "initialize",
		Params:  map[string]interface{}{"protocolVersion": "2025-11-25"},
	})
	if resp == nil || resp.Error != nil {
		t.Fatalf("initialize: %+v", resp)
	}
	raw, err := json.Marshal(resp.Result)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "resultType") {
		t.Fatalf("legacy initialize must not carry resultType: %s", raw)
	}
	if !strings.Contains(string(raw), supportedProtocolVersion) {
		t.Fatalf("legacy initialize: %s", raw)
	}
}

func TestUnsupportedModernVersion(t *testing.T) {
	s := newTestMCPServer()
	resp := s.handleRequest(MCPRequest{
		JSONRPC: "2.0",
		ID:      1,
		Method:  "server/discover",
		Params: map[string]interface{}{
			"_meta": map[string]interface{}{
				metaKeyProtocolVersion:    "1900-01-01",
				metaKeyClientCapabilities: map[string]interface{}{},
			},
		},
	})
	if resp == nil || resp.Error == nil || resp.Error.Code != codeUnsupportedProtocolVersion {
		t.Fatalf("error = %+v", resp)
	}
	data, ok := resp.Error.Data.(map[string]interface{})
	if !ok {
		t.Fatalf("data = %#v", resp.Error.Data)
	}
	supported, _ := data["supported"].([]string)
	if len(supported) != 2 || supported[0] != modernProtocolVersion || supported[1] != supportedProtocolVersion {
		t.Fatalf("supported = %#v", data["supported"])
	}
	if data["requested"] != "1900-01-01" {
		t.Fatalf("requested = %#v", data["requested"])
	}
}

func TestModernMetaMissingCapabilities(t *testing.T) {
	s := newTestMCPServer()
	resp := s.handleRequest(MCPRequest{
		JSONRPC: "2.0",
		ID:      1,
		Method:  "tools/list",
		Params: map[string]interface{}{
			"_meta": map[string]interface{}{
				metaKeyProtocolVersion: modernProtocolVersion,
			},
		},
	})
	if resp == nil || resp.Error == nil || resp.Error.Code != -32602 {
		t.Fatalf("error = %+v", resp)
	}
}

func TestModernPingCarriesResultType(t *testing.T) {
	w, lines, _ := startSession(t, nil)
	mustWrite(t, w, `{"jsonrpc":"2.0","id":4,"method":"ping","params":`+modernParams("")+`}`)
	line := nextLine(t, lines)
	if !strings.Contains(line, `"resultType":"complete"`) {
		t.Fatalf("modern ping: %s", line)
	}
}

func TestLegacyPingStaysEmpty(t *testing.T) {
	w, lines, _ := startSession(t, nil)
	mustWrite(t, w, `{"jsonrpc":"2.0","id":5,"method":"ping"}`)
	line := nextLine(t, lines)
	if strings.Contains(line, "resultType") {
		t.Fatalf("legacy ping must stay empty: %s", line)
	}
}
