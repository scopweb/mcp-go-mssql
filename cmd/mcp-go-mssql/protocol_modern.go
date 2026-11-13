package main

import "encoding/json"

// Dual-era protocol support.
//
// Legacy clients speak 2025-11-25 through initialize. Modern clients speak
// 2026-07-28: every request carries protocolVersion and clientCapabilities in
// params._meta, and server/discover replaces the handshake. The stdio session
// and the tool contract are unchanged. The official Go SDK was not adopted:
// this process already has a tested session (one execution, frame limits,
// cancellation) and replacing it would risk that boundary.

const (
	modernProtocolVersion = "2026-07-28"
	serverSoftwareName    = "mcp-go-mssql"
	serverSoftwareVersion = "1.1.0"

	metaKeyProtocolVersion    = "io.modelcontextprotocol/protocolVersion"
	metaKeyClientInfo         = "io.modelcontextprotocol/clientInfo"
	metaKeyClientCapabilities = "io.modelcontextprotocol/clientCapabilities"
	metaKeyServerInfo         = "io.modelcontextprotocol/serverInfo"

	codeUnsupportedProtocolVersion = -32022
	catalogCacheTTLMs              = 3_600_000
)

type modernAssessment struct {
	modern bool
	err    *MCPError
}

// handleRequest is the session entry point. Modern metadata is checked before
// any tool runs. A malformed modern request never reaches SQL.
func (s *MCPMSSQLServer) handleRequest(req MCPRequest) *MCPResponse {
	defer func() {
		if r := recover(); r != nil {
			if s.secLogger != nil {
				s.secLogger.Printf("Recovered panic in handleRequest for method %s: %v (request dropped, server stays alive)", req.Method, r)
			}
		}
	}()
	era := assessProtocol(req)
	if era.err != nil {
		if req.ID == nil {
			return nil
		}
		return &MCPResponse{JSONRPC: "2.0", ID: req.ID, Error: era.err}
	}
	resp := s.dispatchRequest(req)
	if era.modern {
		return finishModern(req.Method, resp)
	}
	return resp
}

// admitsBeforeInitialize reports a request the legacy handshake must not block.
// server/discover is the stdio probe. A request that carries _meta is modern
// even when a required field is missing, so the client gets -32602 or -32022
// instead of the legacy "not initialized" error.
func admitsBeforeInitialize(req MCPRequest) bool {
	return req.Method == "server/discover" || requestCarriesMeta(req)
}

func assessProtocol(req MCPRequest) modernAssessment {
	if req.Method == "initialize" || req.Method == "notifications/initialized" {
		return modernAssessment{}
	}
	meta, present := requestMeta(req)
	if req.Method == "server/discover" {
		present = true
	}
	if !present {
		return modernAssessment{}
	}
	if err := validateModernMeta(meta); err != nil {
		return modernAssessment{modern: true, err: err}
	}
	return modernAssessment{modern: true}
}

func requestCarriesMeta(req MCPRequest) bool {
	if len(req.Meta) > 0 {
		return true
	}
	_, ok := paramsMeta(req)
	return ok
}

func requestMeta(req MCPRequest) (map[string]interface{}, bool) {
	if len(req.Meta) > 0 {
		return req.Meta, true
	}
	return paramsMeta(req)
}

func paramsMeta(req MCPRequest) (map[string]interface{}, bool) {
	params, ok := req.Params.(map[string]interface{})
	if !ok || params == nil {
		return nil, false
	}
	raw, exists := params["_meta"]
	if !exists {
		return nil, false
	}
	meta, ok := raw.(map[string]interface{})
	if !ok || meta == nil {
		return nil, true
	}
	return meta, true
}

func validateModernMeta(meta map[string]interface{}) *MCPError {
	if meta == nil {
		return invalidModernParams("_meta must be an object with protocolVersion and clientCapabilities")
	}
	ver, ok := meta[metaKeyProtocolVersion].(string)
	if !ok || ver == "" {
		return invalidModernParams("io.modelcontextprotocol/protocolVersion is required")
	}
	if !protocolVersionPattern.MatchString(ver) {
		return invalidModernParams("protocolVersion must be a YYYY-MM-DD string")
	}
	if ver != modernProtocolVersion {
		return &MCPError{
			Code:    codeUnsupportedProtocolVersion,
			Message: "Unsupported protocol version",
			Data: map[string]interface{}{
				"supported": []string{modernProtocolVersion, supportedProtocolVersion},
				"requested": ver,
			},
		}
	}
	caps, ok := meta[metaKeyClientCapabilities]
	if !ok || caps == nil {
		return invalidModernParams("io.modelcontextprotocol/clientCapabilities is required")
	}
	if _, ok := caps.(map[string]interface{}); !ok {
		return invalidModernParams("io.modelcontextprotocol/clientCapabilities must be an object")
	}
	info, exists := meta[metaKeyClientInfo]
	if !exists || info == nil {
		return nil
	}
	client, ok := info.(map[string]interface{})
	if !ok {
		return invalidModernParams("io.modelcontextprotocol/clientInfo must be an object")
	}
	name, _ := client["name"].(string)
	version, _ := client["version"].(string)
	if name == "" || version == "" {
		return invalidModernParams("io.modelcontextprotocol/clientInfo requires name and version")
	}
	return nil
}

func invalidModernParams(message string) *MCPError {
	return &MCPError{Code: -32602, Message: "Invalid params: " + message}
}

func (s *MCPMSSQLServer) discoverResult() map[string]interface{} {
	instructions := ""
	if s != nil {
		instructions = s.buildInstructions()
	}
	if instructions != "" {
		instructions += "\n"
	}
	instructions += "MCP revisions: 2026-07-28 via per-request _meta, and 2025-11-25 via initialize. Logging, roots and sampling are not advertised."
	return map[string]interface{}{
		"resultType":        "complete",
		"supportedVersions": []string{modernProtocolVersion, supportedProtocolVersion},
		"capabilities": map[string]interface{}{
			"tools": map[string]interface{}{"listChanged": false},
		},
		"instructions": instructions,
		"ttlMs":        catalogCacheTTLMs,
		"cacheScope":   "public",
	}
}

func finishModern(method string, resp *MCPResponse) *MCPResponse {
	if resp == nil || resp.Error != nil {
		return resp
	}
	resp.Result = decorateModernResult(method, resp.Result)
	return resp
}

func decorateModernResult(method string, result interface{}) interface{} {
	raw, err := json.Marshal(result)
	if err != nil || len(raw) == 0 || string(raw) == "null" {
		raw = []byte("{}")
	}
	var decoded map[string]interface{}
	if err := json.Unmarshal(raw, &decoded); err != nil || decoded == nil {
		decoded = map[string]interface{}{}
	}
	if _, ok := decoded["resultType"]; !ok {
		decoded["resultType"] = "complete"
	}
	if method == "tools/list" || method == "server/discover" {
		if _, ok := decoded["ttlMs"]; !ok {
			decoded["ttlMs"] = catalogCacheTTLMs
		}
		if _, ok := decoded["cacheScope"]; !ok {
			decoded["cacheScope"] = "public"
		}
	}
	meta, _ := decoded["_meta"].(map[string]interface{})
	if meta == nil {
		meta = map[string]interface{}{}
	}
	if _, ok := meta[metaKeyServerInfo]; !ok {
		meta[metaKeyServerInfo] = map[string]interface{}{
			"name":    serverSoftwareName,
			"version": serverSoftwareVersion,
		}
	}
	decoded["_meta"] = meta
	return decoded
}

func serverInfoValue() ServerInfo {
	return ServerInfo{
		Name:    serverSoftwareName,
		Title:   "MSSQL Database Connector",
		Version: serverSoftwareVersion,
	}
}
