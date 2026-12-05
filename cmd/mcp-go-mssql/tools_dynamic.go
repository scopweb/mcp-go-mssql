package main

import (
	"fmt"
	"strings"
	"time"
)

// Dynamic alias tools and confirm_operation.

// toolDynamicAvailable handles the dynamic_available tool.
func (s *MCPMSSQLServer) toolDynamicAvailable(id interface{}, params CallToolParams) *MCPResponse {
	if !s.isDynamic {
		return &MCPResponse{
			JSONRPC: "2.0",
			ID:      id,
			Result: CallToolResult{
				Content: []ContentItem{{Type: "text", Text: "Error: dynamic tools are not available in this server instance (classic single-connection mode). This usually means the server was started with classic MSSQL_SERVER / MSSQL_DATABASE configuration."}},
				IsError: true,
			},
		}
	}
	s.dynamicMu.RLock()
	defer s.dynamicMu.RUnlock()

	var sb strings.Builder
	sb.WriteString("Available dynamic connections (loaded from MSSQL_DYNAMIC_* variables):\n\n")

	if len(s.dynamicAliases) == 0 {
		sb.WriteString("No dynamic aliases configured.\n")
		sb.WriteString("Define variables like MSSQL_DYNAMIC_APP_MAIN_SERVER, MSSQL_DYNAMIC_APP_MAIN_DATABASE, etc.\n")
	} else {
		for alias, a := range s.dynamicAliases {
			ro := "READ-ONLY"
			if !a.ReadOnly {
				if len(a.WhitelistTables) > 0 {
					ro = "WRITABLE (whitelist-restricted)"
				} else {
					ro = "WRITABLE (FULL ACCESS - no whitelist)"
				}
			}
			wl := ""
			if len(a.WhitelistTables) > 0 {
				wl = fmt.Sprintf(" | Whitelist: %s", strings.Join(a.WhitelistTables, ","))
			}
			// Marker only — never print the connection string (it may contain credentials).
			override := ""
			if a.ConnectionString != "" {
				override = " | ConnectionString: (custom override set)"
			}
			fmt.Fprintf(&sb, "- %s → %s/%s (%s%s%s)\n", alias, a.Server, a.Database, ro, wl, override)
		}
	}

	sb.WriteString("\nSecurity posture is applied **per alias** (much safer than global settings).\n")
	sb.WriteString("Use dynamic_connect with the alias name to switch the active connection.\n")
	return &MCPResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result: CallToolResult{
			Content: []ContentItem{{Type: "text", Text: sb.String()}},
		},
	}
}

// toolDynamicConnect handles the dynamic_connect tool.
func (s *MCPMSSQLServer) toolDynamicConnect(id interface{}, params CallToolParams) *MCPResponse {
	if !s.isDynamic {
		return &MCPResponse{
			JSONRPC: "2.0",
			ID:      id,
			Result: CallToolResult{
				Content: []ContentItem{{Type: "text", Text: "Error: dynamic_connect is not available in this server instance (classic single-connection mode)."}},
				IsError: true,
			},
		}
	}
	aliasIface := params.Arguments["alias"]
	alias := ""
	if s, ok := aliasIface.(string); ok {
		alias = strings.ToUpper(strings.TrimSpace(s))
	}
	if alias == "" {
		return &MCPResponse{
			JSONRPC: "2.0",
			ID:      id,
			Result: CallToolResult{
				Content: []ContentItem{{Type: "text", Text: "Error: 'alias' parameter is required (e.g. 'APP_MAIN', 'APP_IDENTITY')"}},
				IsError: true,
			},
		}
	}

	if err := s.connectToDynamicAlias(alias); err != nil {
		// In production the raw driver error goes only to the security log;
		// the client gets a generic message (consistent with the classic path).
		var errMsg string
		if s.devMode {
			errMsg = fmt.Sprintf("Error connecting to alias '%s': %v", alias, err)
		} else {
			s.secLogger.Printf("dynamic_connect failed for alias '%s': %v", alias, err)
			errMsg = fmt.Sprintf("Error connecting to alias '%s': connection failed. Verify the alias configuration, credentials and server reachability.", alias)
		}
		// Surface an actionable hint when the error is the well-known TLS 1.0
		// handshake rejection that legacy SQL Server 2000/2008/2012 instances
		// trigger with modern Go runtimes. The wording covers both
		// "protocol version 301" (Go's exact phrasing) and a broader
		// "unsupported protocol" fallback for forward compatibility.
		if isLegacyTLSPivotError(err) {
			errMsg += "\n\nHint: this server likely speaks only TLS 1.0 (SQL Server 2000/2008/2012). " +
				"Set MSSQL_DYNAMIC_<ALIAS>_CONNECTION_STRING to a URL-form DSN: " +
				"sqlserver://USER:PASS@HOST:1433?database=DB&encrypt=disable&trustservercertificate=true"
		}
		return &MCPResponse{
			JSONRPC: "2.0",
			ID:      id,
			Result: CallToolResult{
				Content: []ContentItem{{Type: "text", Text: errMsg}},
				IsError: true,
			},
		}
	}

	// Success - report the effective security posture of the newly active alias
	effective := s.getEffectiveConfig()
	roStatus := "READ-ONLY (safe)"
	if !effective.readOnly {
		if len(effective.whitelistTables) > 0 {
			roStatus = "WRITABLE (whitelist-restricted, confirmation required)"
		} else {
			roStatus = "WRITABLE (FULL ACCESS - no whitelist configured, confirmation required)"
		}
	}

	msg := fmt.Sprintf("Successfully connected to dynamic alias '%s'.\n\nEffective security posture for this connection:\n- Read-only mode: %s\n- Whitelisted tables for modification: %v\n\nAll subsequent queries will be validated against this alias's security rules.", alias, roStatus, effective.whitelistTables)

	if effective.readOnly {
		msg += "\n\nWrites are rejected on this alias. Do not retry a rejected write, rephrase it or look for another tool to run it through. If the task needs a change, produce the final SQL and tell the user to run it in their own client."
	} else {
		msg += "\n\nA write on this alias needs an explicit confirm_operation call first."
	}

	return &MCPResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result: CallToolResult{
			Content: []ContentItem{{Type: "text", Text: msg}},
		},
	}
}

// toolDynamicDisconnect handles the dynamic_disconnect tool.
func (s *MCPMSSQLServer) toolDynamicDisconnect(id interface{}, params CallToolParams) *MCPResponse {
	if !s.isDynamic {
		return &MCPResponse{
			JSONRPC: "2.0",
			ID:      id,
			Result: CallToolResult{
				Content: []ContentItem{{Type: "text", Text: "Error: dynamic_disconnect is not available in this server instance (classic single-connection mode)."}},
				IsError: true,
			},
		}
	}
	s.dynamicMu.Lock()
	defer s.dynamicMu.Unlock()

	if s.activeAlias == "" {
		return &MCPResponse{
			JSONRPC: "2.0",
			ID:      id,
			Result: CallToolResult{
				Content: []ContentItem{{Type: "text", Text: "No active dynamic connection to disconnect."}},
			},
		}
	}

	closedAlias := s.activeAlias

	// Close the connection
	if conn, ok := s.connections[s.activeAlias]; ok && conn != nil {
		_ = conn.Close()
		delete(s.connections, s.activeAlias)
	}

	s.dbMu.Lock()
	s.db = nil
	s.dbMu.Unlock()

	s.activeAlias = ""

	// Closing an alias invalidates only that alias's pending approvals.
	s.dropApprovalsForAlias(closedAlias)

	return &MCPResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result: CallToolResult{
			Content: []ContentItem{{Type: "text", Text: fmt.Sprintf("Disconnected from alias '%s'. No active database connection.", closedAlias)}},
		},
	}
}

// toolDynamicList handles the dynamic_list tool.
func (s *MCPMSSQLServer) toolDynamicList(id interface{}, params CallToolParams) *MCPResponse {
	if !s.isDynamic {
		return &MCPResponse{
			JSONRPC: "2.0",
			ID:      id,
			Result: CallToolResult{
				Content: []ContentItem{{Type: "text", Text: "Error: dynamic_list is not available in this server instance (classic single-connection mode)."}},
				IsError: true,
			},
		}
	}
	s.dynamicMu.RLock()
	defer s.dynamicMu.RUnlock()

	var sb strings.Builder
	sb.WriteString("Dynamic aliases currently loaded:\n\n")

	if len(s.dynamicAliases) == 0 {
		sb.WriteString("(none)\n")
	} else {
		for alias, a := range s.dynamicAliases {
			active := ""
			if alias == s.activeAlias {
				active = "  ← ACTIVE"
			}
			fmt.Fprintf(&sb, "- %s (%s/%s)%s\n", alias, a.Server, a.Database, active)
		}
	}

	fmt.Fprintf(&sb, "\nTotal: %d aliases\n", len(s.dynamicAliases))
	if s.activeAlias != "" {
		fmt.Fprintf(&sb, "Active connection: %s\n", s.activeAlias)
	} else {
		sb.WriteString("No active dynamic connection (use dynamic_connect <alias>)\n")
	}
	return &MCPResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result: CallToolResult{
			Content: []ContentItem{{Type: "text", Text: sb.String()}},
		},
	}
}

// toolConfirmOperation handles the confirm_operation tool.
// approval_id selects one pending request and is authoritative. Without it,
// the description-path slot (the latest request) is used, which is the
// behavior existing clients and tests rely on. When an approval token is
// configured, a missing or wrong token rejects the call and changes nothing.
func (s *MCPMSSQLServer) toolConfirmOperation(id interface{}, params CallToolParams) *MCPResponse {
	if !s.isDynamic {
		return &MCPResponse{
			JSONRPC: "2.0",
			ID:      id,
			Result: CallToolResult{
				Content: []ContentItem{{Type: "text", Text: "Error: confirm_operation is only relevant for writable dynamic aliases and is not available in classic single-connection mode."}},
				IsError: true,
			},
		}
	}
	description := strings.TrimSpace(stringArg(params.Arguments, "description"))
	if description == "" {
		return &MCPResponse{
			JSONRPC: "2.0",
			ID:      id,
			Result: CallToolResult{
				Content: []ContentItem{{Type: "text", Text: "Error: 'description' parameter is required. Describe clearly what operation you want to perform."}},
				IsError: true,
			},
		}
	}
	approvalID := strings.TrimSpace(stringArg(params.Arguments, "approval_id"))
	if s.approvalToken != "" && !tokenMatches(strings.TrimSpace(stringArg(params.Arguments, "token")), s.approvalToken) {
		if s.secLogger != nil {
			s.secLogger.LogApprovalDenied(approvalID, "approval token rejected")
		}
		return &MCPResponse{
			JSONRPC: "2.0",
			ID:      id,
			Result: CallToolResult{
				Content: []ContentItem{{Type: "text", Text: "Approval rejected: a valid approval token is required. The pending operation was not approved and was not consumed."}},
				IsError: true,
			},
		}
	}

	s.dynamicMu.RLock()
	activeAlias := s.activeAlias
	s.dynamicMu.RUnlock()

	s.confirmMu.Lock()
	defer s.confirmMu.Unlock()

	pending := s.pendingForApprovalLocked(approvalID)
	if pending == nil {
		text := "No pending operation requires confirmation at this moment."
		if approvalID != "" {
			text = "No pending approval matches that approval_id."
		}
		return &MCPResponse{
			JSONRPC: "2.0",
			ID:      id,
			Result: CallToolResult{
				Content: []ContentItem{{Type: "text", Text: text}},
				IsError: true,
			},
		}
	}
	if time.Now().After(pending.ExpiresAt) {
		s.forgetLocked(pending)
		s.sweepExpiredLocked(time.Now())
		return &MCPResponse{
			JSONRPC: "2.0",
			ID:      id,
			Result: CallToolResult{
				Content: []ContentItem{{Type: "text", Text: "The previous confirmation request has expired. Please try the operation again to generate a new confirmation request."}},
				IsError: true,
			},
		}
	}
	s.sweepExpiredLocked(time.Now())
	if pending.Alias != "" && !strings.EqualFold(pending.Alias, activeAlias) {
		return &MCPResponse{
			JSONRPC: "2.0",
			ID:      id,
			Result: CallToolResult{
				Content: []ContentItem{{Type: "text", Text: fmt.Sprintf("This approval is bound to alias %s and cannot be granted on the active alias.", pending.Alias)}},
				IsError: true,
			},
		}
	}

	// Accept only when the description names the operation and a target table,
	// or echoes the pending description. A long vague sentence is not intent.
	if !descriptionMatchesPending(pending, description) {
		return &MCPResponse{
			JSONRPC: "2.0",
			ID:      id,
			Result: CallToolResult{
				Content: []ContentItem{{Type: "text", Text: fmt.Sprintf("The description you provided does not sufficiently match the pending operation.\n\nPending operation was: %s\n\nPlease call confirm_operation again with a description that clearly references the intended action.", pending.Description)}},
				IsError: true,
			},
		}
	}

	pending.Approved = true
	if s.secLogger != nil {
		s.secLogger.LogApprovalGranted(pending, s.approvalToken != "")
	}
	accepted := "Confirmation accepted. You may now execute the exact modification query that generated this approval. This confirmation is valid once."
	if pending.ApprovalID != "" {
		accepted += "\n\napproval_id: " + pending.ApprovalID
	}
	return &MCPResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result: CallToolResult{
			Content: []ContentItem{{Type: "text", Text: accepted}},
		},
	}
}

// pendingForApprovalLocked selects the request confirm_operation will grant.
// An approval_id is authoritative. Without one, only the description-path
// slot is visible, so a newer request cannot be confirmed by describing an
// older one. The caller holds confirmMu.
func (s *MCPMSSQLServer) pendingForApprovalLocked(approvalID string) *PendingConfirmation {
	if approvalID == "" {
		return s.pendingConfirmation
	}
	if s.pendingApprovals == nil {
		return nil
	}
	return s.pendingApprovals[approvalID]
}
