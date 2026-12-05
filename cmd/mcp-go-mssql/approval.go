package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// External approval of writes on writable dynamic aliases.
//
// A pending request is not an approval. confirm_operation grants it, and the
// following query consumes it. When MSSQL_APPROVAL_TOKEN is set, only a caller
// that presents that secret can grant it. The id is not the secret: it is in
// the rejection the orchestrator reads. The secret stays in this process.

const (
	approvalTTL        = 90 * time.Second
	approvalTokenEnv   = "MSSQL_APPROVAL_TOKEN"
	hideConfirmToolEnv = "MSSQL_HIDE_CONFIRM_TOOL"
)

// confirmationRequiredPayload is the structured block next to the rejection
// text. Text-only clients still see the same facts in the error string.
type confirmationRequiredPayload struct {
	Error      string   `json:"error"`
	ApprovalID string   `json:"approval_id"`
	Operation  string   `json:"operation"`
	Tables     []string `json:"tables"`
	Alias      string   `json:"alias"`
	Query      string   `json:"query"`
	QueryHash  string   `json:"query_hash"`
	ExpiresAt  string   `json:"expires_at"`
}

// confirmationError asks for external approval before a modification on a
// writable dynamic alias. It carries its own instruction, so the generic
// write-policy hint is not appended to it.
type confirmationError struct {
	msg     string
	payload confirmationRequiredPayload
}

func (e *confirmationError) Error() string { return e.msg } //nolint:staticcheck // multi-line user-facing message; capitalization + punctuation are intentional

// loadApprovalConfig freezes the approval secret and the catalog hide flag
// for this process. An empty or whitespace-only token means "not set":
// confirm_operation keeps today's behavior. The token value is never logged.
func (s *MCPMSSQLServer) loadApprovalConfig() {
	s.approvalToken = strings.TrimSpace(os.Getenv(approvalTokenEnv))
	s.hideConfirmTool = envFlag(hideConfirmToolEnv)
	if s.secLogger == nil {
		return
	}
	if s.approvalToken != "" {
		s.secLogger.Printf("External approval token is required for confirm_operation (MSSQL_APPROVAL_TOKEN is set; value not logged)")
	}
	if s.hideConfirmTool {
		s.secLogger.Printf("confirm_operation is hidden from tools/list (MSSQL_HIDE_CONFIRM_TOOL). Hiding is not the approval barrier")
	}
}

func envFlag(key string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "1", "true", "yes":
		return true
	default:
		return false
	}
}

// tokenMatches compares a presented token with the process secret.
// Both sides are hashed first so the comparison does not leak the length.
func tokenMatches(got, want string) bool {
	sumGot := sha256.Sum256([]byte(got))
	sumWant := sha256.Sum256([]byte(want))
	return subtle.ConstantTimeCompare(sumGot[:], sumWant[:]) == 1
}

func newApprovalID() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf[:]), nil
}

// freshApprovalIDLocked returns an id that is not already in the map.
// The caller holds confirmMu.
func (s *MCPMSSQLServer) freshApprovalIDLocked() (string, error) {
	if s.pendingApprovals == nil {
		s.pendingApprovals = make(map[string]*PendingConfirmation)
	}
	for range 8 {
		id, err := newApprovalID()
		if err != nil {
			return "", err
		}
		if _, exists := s.pendingApprovals[id]; !exists {
			return id, nil
		}
	}
	return "", errors.New("approval id space exhausted")
}

// storePendingLocked records a new pending request without dropping the others.
// pendingConfirmation stays the description-path slot (the latest request).
// The caller holds confirmMu.
func (s *MCPMSSQLServer) storePendingLocked(p *PendingConfirmation) {
	if s.pendingApprovals == nil {
		s.pendingApprovals = make(map[string]*PendingConfirmation)
	}
	if p.ApprovalID != "" {
		s.pendingApprovals[p.ApprovalID] = p
	}
	s.pendingConfirmation = p
}

// forgetLocked removes one pending request from both stores.
// The caller holds confirmMu.
func (s *MCPMSSQLServer) forgetLocked(p *PendingConfirmation) {
	if p == nil {
		return
	}
	if p.ApprovalID != "" && s.pendingApprovals != nil {
		delete(s.pendingApprovals, p.ApprovalID)
	}
	if s.pendingConfirmation == p {
		s.pendingConfirmation = nil
	}
}

// sweepExpiredLocked drops every pending request whose deadline has passed.
// A request that expires at exactly now is still valid, matching time.After.
// The caller holds confirmMu.
func (s *MCPMSSQLServer) sweepExpiredLocked(now time.Time) {
	for id, p := range s.pendingApprovals {
		if p == nil || now.After(p.ExpiresAt) {
			delete(s.pendingApprovals, id)
			if s.pendingConfirmation == p {
				s.pendingConfirmation = nil
			}
		}
	}
	if s.pendingConfirmation != nil && now.After(s.pendingConfirmation.ExpiresAt) {
		s.pendingConfirmation = nil
	}
}

// dropApprovalsForAlias invalidates pending requests for one alias.
// Requests for every other alias stay until they expire or that alias closes.
func (s *MCPMSSQLServer) dropApprovalsForAlias(alias string) {
	if alias == "" {
		return
	}
	s.confirmMu.Lock()
	defer s.confirmMu.Unlock()
	for id, p := range s.pendingApprovals {
		if p != nil && strings.EqualFold(p.Alias, alias) {
			delete(s.pendingApprovals, id)
			if s.pendingConfirmation == p {
				s.pendingConfirmation = nil
			}
		}
	}
	if s.pendingConfirmation != nil && strings.EqualFold(s.pendingConfirmation.Alias, alias) {
		s.pendingConfirmation = nil
	}
}

func newConfirmationError(p *PendingConfirmation) *confirmationError {
	tables := p.Tables
	if tables == nil {
		tables = []string{}
	}
	payload := confirmationRequiredPayload{
		Error:      "confirmation_required",
		ApprovalID: p.ApprovalID,
		Operation:  p.Operation,
		Tables:     tables,
		Alias:      p.Alias,
		Query:      p.Query,
		QueryHash:  p.QueryHash,
		ExpiresAt:  p.ExpiresAt.UTC().Format(time.RFC3339),
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		encoded = []byte("{\"error\":\"confirmation_required\"}")
	}
	msg := fmt.Sprintf("CONFIRMATION REQUIRED: This is a modification operation (%s) on a writable dynamic alias.\n\nExact description:\n\"%s\"\n\napproval_id: %s\nalias: %s\nexpires_at: %s\nquery: %s\n\nDo not approve this statement yourself. Approval is external and covers only the query below. It is not portable to another alias.\n\n%s",
		p.Operation, p.Description, p.ApprovalID, p.Alias, payload.ExpiresAt, p.Query, encoded)
	return &confirmationError{msg: msg, payload: payload}
}

// approvalMatches reports whether an already-granted approval covers this
// exact statement on this alias. It does not consume the approval.
func approvalMatches(p *PendingConfirmation, operation string, tables []string, alias, query string) bool {
	if p == nil || !p.Approved {
		return false
	}
	if !strings.EqualFold(p.Alias, alias) {
		return false
	}
	if p.QueryHash != queryHash(query) {
		return false
	}
	if !strings.EqualFold(p.Operation, operation) {
		return false
	}
	for _, have := range p.Tables {
		for _, want := range tables {
			if have == want {
				return true
			}
		}
	}
	return false
}

func descriptionMatchesPending(p *PendingConfirmation, description string) bool {
	pendingDesc := strings.ToLower(p.Description)
	userDesc := strings.ToLower(description)
	mentionsOperation := p.Operation != "" && strings.Contains(userDesc, strings.ToLower(p.Operation))
	mentionsTable := false
	for _, table := range p.Tables {
		if table != "" && strings.Contains(userDesc, strings.ToLower(table)) {
			mentionsTable = true
			break
		}
	}
	echoesPending := pendingDesc != "" && strings.Contains(userDesc, pendingDesc)
	return (mentionsOperation && mentionsTable) || echoesPending
}

func stringArg(args map[string]interface{}, key string) string {
	if args == nil {
		return ""
	}
	value, ok := args[key].(string)
	if !ok {
		return ""
	}
	return value
}

// queryToolError is a tool error that keeps the text and, for a confirmation
// rejection, also the structured payload the orchestrator decides on.
func queryToolError(id interface{}, text string, err error) *MCPResponse {
	result := CallToolResult{
		Content: []ContentItem{{Type: "text", Text: text}},
		IsError: true,
	}
	var cerr *confirmationError
	if errors.As(err, &cerr) && cerr.payload.Error != "" {
		result.StructuredContent = cerr.payload
	}
	return &MCPResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result:  result,
	}
}
