package main

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
)

// JSON-RPC method dispatch for the stdio transport.

func (s *MCPMSSQLServer) dispatchRequest(req MCPRequest) *MCPResponse {
	defer func() {
		if r := recover(); r != nil && s.secLogger != nil {
			s.secLogger.Printf("Recovered panic in dispatchRequest for method %s: %v (request dropped, server stays alive)", req.Method, r)
		}
	}()
	switch req.Method {
	case "initialize":
		dbStatus := "disconnected"
		if s.getDB() != nil {
			dbStatus = "connected"
		}

		// A well-formed unknown version is negotiated. A malformed one is rejected.
		// Only 2025-11-25 is advertised; older revisions are not echoed.
		clientVersion, versionErr := negotiateProtocolVersion(req.Params)
		if versionErr != nil {
			return &MCPResponse{JSONRPC: "2.0", ID: req.ID, Error: versionErr}
		}

		return &MCPResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: InitializeResult{
				ProtocolVersion: clientVersion,
				Capabilities: Capabilities{
					Tools: ToolsCapability{
						ListChanged: false,
					},
					Logging: map[string]interface{}{},
				},
				ServerInfo: ServerInfo{
					Name:    fmt.Sprintf("mcp-go-mssql (%s)", dbStatus),
					Title:   "MSSQL Database Connector",
					Version: serverSoftwareVersion,
				},
				Instructions: s.buildInstructions(),
			},
		}

	case "ping":
		// MCP spec MUST: respond promptly to ping with empty result
		if req.ID == nil {
			return nil
		}
		return &MCPResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]interface{}{},
		}

	case "logging/setLevel":
		// A missing or unknown syslog level is invalid params. It is not silently
		// coerced: the client asked for a level this server does not understand.
		slogLevel, ok := parseLoggingLevel(req.Params)
		if !ok {
			return &MCPResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &MCPError{Code: -32602, Message: "Invalid params: level must be a syslog severity"},
			}
		}
		s.secLogger.levelVar.Set(slogLevel)
		if req.ID == nil {
			return nil
		}
		return &MCPResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]interface{}{},
		}

	case "notifications/cancelled":
		// The stdio session cancels the in-flight context before this runs.
		// QueryContext and ExecContext observe that cancel. No response is sent.
		return nil

	case "tools/list":
		return s.listTools(req.ID)

	case "tools/call":
		var params CallToolParams
		paramBytes, err := json.Marshal(req.Params)
		if err != nil {
			return &MCPResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error: &MCPError{
					Code:    -32602,
					Message: "Invalid params: failed to parse request parameters",
				},
			}
		}
		if err2 := json.Unmarshal(paramBytes, &params); err2 != nil {
			s.secLogger.Printf("Failed to unmarshal call params: %v", err2)
			return &MCPResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error: &MCPError{
					Code:    -32602,
					Message: "Invalid params: " + err2.Error(),
				},
			}
		}

		return s.handleToolCall(req.ID, params)

	case "notifications/initialized":
		// Notifications don't need a response
		return nil

	case "server/discover":
		if req.ID == nil {
			return nil
		}
		return &MCPResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  s.discoverResult(),
		}

	default:
		// Only respond to requests with IDs (not notifications)
		if req.ID != nil {
			return &MCPResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error: &MCPError{
					Code:    -32601,
					Message: "Method not found",
				},
			}
		}
		return nil
	}
}

// parseLoggingLevel accepts the RFC 5424 severities used by MCP logging.
func parseLoggingLevel(params interface{}) (slog.Level, bool) {
	m, ok := params.(map[string]interface{})
	if !ok {
		return slog.LevelInfo, false
	}
	level, ok := m["level"].(string)
	if !ok || level == "" {
		return slog.LevelInfo, false
	}
	switch strings.ToLower(level) {
	case "debug":
		return slog.LevelDebug, true
	case "info", "notice":
		return slog.LevelInfo, true
	case "warning":
		return slog.LevelWarn, true
	case "error", "critical", "alert", "emergency":
		return slog.LevelError, true
	default:
		return slog.LevelInfo, false
	}
}
