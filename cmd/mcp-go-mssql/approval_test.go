package main

import (
	"bytes"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func confirmationFrom(err error) (confirmationRequiredPayload, bool) {
	var cerr *confirmationError
	if !errors.As(err, &cerr) {
		return confirmationRequiredPayload{}, false
	}
	return cerr.payload, cerr.payload.Error != ""
}

func TestConcurrentApprovalsStayIndependent(t *testing.T) {
	s := newTestMCPServer()
	s.isDynamic = true
	const (
		queryA = "DELETE FROM temp_a WHERE id = 1"
		queryB = "UPDATE temp_b SET n = 1"
	)
	var errA, errB error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		errA = s.requireConfirmationForModification("DELETE", []string{"temp_a"}, "ALIAS_A", queryA)
	}()
	go func() {
		defer wg.Done()
		errB = s.requireConfirmationForModification("UPDATE", []string{"temp_b"}, "ALIAS_B", queryB)
	}()
	wg.Wait()

	payA, okA := confirmationFrom(errA)
	payB, okB := confirmationFrom(errB)
	if !okA || !okB {
		t.Fatalf("both writes must require confirmation, got %v and %v", errA, errB)
	}
	if payA.ApprovalID == "" || payA.ApprovalID == payB.ApprovalID {
		t.Fatalf("approval ids must be distinct, got %q and %q", payA.ApprovalID, payB.ApprovalID)
	}
	if payA.Query != queryA || payB.Query != queryB {
		t.Fatalf("payload queries = %q and %q", payA.Query, payB.Query)
	}
	if strings.Contains(errA.Error(), "You must first call") {
		t.Fatal("the rejection must not tell the caller to self-approve")
	}

	s.confirmMu.Lock()
	if len(s.pendingApprovals) != 2 {
		t.Fatalf("want 2 pending approvals, got %d", len(s.pendingApprovals))
	}
	expiresB := s.pendingApprovals[payB.ApprovalID].ExpiresAt
	s.confirmMu.Unlock()

	s.activeAlias = "ALIAS_A"
	approvedA := s.handleToolCall(1, CallToolParams{
		Name: "confirm_operation",
		Arguments: map[string]interface{}{
			"approval_id": payA.ApprovalID,
			"description": "DELETE on tables: temp_a (alias ALIAS_A)",
		},
	})
	if approvedA.Result.(CallToolResult).IsError {
		t.Fatalf("approve A: %+v", approvedA.Result)
	}

	s.confirmMu.Lock()
	kept := s.pendingApprovals[payB.ApprovalID]
	if kept == nil || kept.Approved || !kept.ExpiresAt.Equal(expiresB) {
		t.Fatalf("approving A must not consume or expire B: %+v", kept)
	}
	s.confirmMu.Unlock()

	s.activeAlias = "ALIAS_B"
	approvedB := s.handleToolCall(2, CallToolParams{
		Name: "confirm_operation",
		Arguments: map[string]interface{}{
			"approval_id": payB.ApprovalID,
			"description": "UPDATE on tables: temp_b (alias ALIAS_B)",
		},
	})
	if approvedB.Result.(CallToolResult).IsError {
		t.Fatalf("approve B: %+v", approvedB.Result)
	}
	if !s.isOperationConfirmed("DELETE", []string{"temp_a"}, "ALIAS_A", queryA) {
		t.Fatal("A should be consumable on its own alias")
	}
	s.confirmMu.Lock()
	if _, ok := s.pendingApprovals[payB.ApprovalID]; !ok {
		t.Fatal("consuming A must not consume B")
	}
	s.confirmMu.Unlock()
	if !s.isOperationConfirmed("UPDATE", []string{"temp_b"}, "ALIAS_B", queryB) {
		t.Fatal("B should still be consumable")
	}
	if s.isOperationConfirmed("UPDATE", []string{"temp_b"}, "ALIAS_B", queryB) {
		t.Fatal("B must be single use")
	}
}

func TestApprovalTokenRejectsWrongSecret(t *testing.T) {
	s := newTestMCPServer()
	s.isDynamic = true
	s.activeAlias = "AIWORK"
	s.approvalToken = "orchestrator-secret"
	var buf bytes.Buffer
	s.secLogger = newSecurityLogger(&buf)

	query := "DELETE FROM temp_ai WHERE id = 7"
	err := s.requireConfirmationForModification("DELETE", []string{"temp_ai"}, "AIWORK", query)
	payload, ok := confirmationFrom(err)
	if !ok {
		t.Fatal(err)
	}

	bad := s.handleToolCall(1, CallToolParams{
		Name: "confirm_operation",
		Arguments: map[string]interface{}{
			"approval_id": payload.ApprovalID,
			"description": "DELETE on tables: temp_ai (alias AIWORK)",
			"token":       "wrong",
		},
	})
	if !bad.Result.(CallToolResult).IsError {
		t.Fatal("wrong token must be rejected")
	}
	s.confirmMu.Lock()
	pending := s.pendingApprovals[payload.ApprovalID]
	s.confirmMu.Unlock()
	if pending == nil || pending.Approved {
		t.Fatal("wrong token must not approve or consume the pending request")
	}
	if strings.Contains(buf.String(), "orchestrator-secret") || strings.Contains(buf.String(), "wrong") {
		t.Fatalf("token leaked into the audit log: %s", buf.String())
	}

	missing := s.handleToolCall(2, CallToolParams{
		Name: "confirm_operation",
		Arguments: map[string]interface{}{
			"approval_id": payload.ApprovalID,
			"description": "DELETE on tables: temp_ai (alias AIWORK)",
		},
	})
	if !missing.Result.(CallToolResult).IsError || pending.Approved {
		t.Fatal("missing token must be rejected and must not approve")
	}

	good := s.handleToolCall(3, CallToolParams{
		Name: "confirm_operation",
		Arguments: map[string]interface{}{
			"approval_id": payload.ApprovalID,
			"description": "DELETE on tables: temp_ai (alias AIWORK)",
			"token":       "orchestrator-secret",
		},
	})
	if good.Result.(CallToolResult).IsError {
		t.Fatalf("correct token should approve: %+v", good.Result)
	}
	if !pending.Approved {
		t.Fatal("correct token should grant the pending request")
	}
	logged := buf.String()
	for _, want := range []string{payload.ApprovalID, query, "AIWORK", "orchestrator"} {
		if !strings.Contains(logged, want) {
			t.Errorf("audit log missing %q in %s", want, logged)
		}
	}
	if strings.Contains(logged, "orchestrator-secret") {
		t.Fatal("the granted event logged the token")
	}
}

func TestConfirmationErrorCarriesStatement(t *testing.T) {
	s := newTestMCPServer()
	query := "DELETE FROM temp_ai WHERE id = 7"
	before := time.Now()
	err := s.requireConfirmationForModification("DELETE", []string{"temp_ai"}, "AIWORK", query)
	payload, ok := confirmationFrom(err)
	if !ok {
		t.Fatal(err)
	}
	if payload.Query != query || payload.Alias != "AIWORK" || payload.Operation != "DELETE" {
		t.Fatalf("payload: %+v", payload)
	}
	if payload.QueryHash != queryHash(query) {
		t.Fatal("query hash mismatch")
	}
	if len(payload.Tables) != 1 || payload.Tables[0] != "temp_ai" {
		t.Fatalf("tables: %+v", payload.Tables)
	}
	expires, parseErr := time.Parse(time.RFC3339, payload.ExpiresAt)
	if parseErr != nil {
		t.Fatal(parseErr)
	}
	if expires.Before(before.Add(89*time.Second)) || expires.After(time.Now().Add(91*time.Second)) {
		t.Fatalf("expiry %s is not about 90s from now", payload.ExpiresAt)
	}
	text := err.Error()
	for _, want := range []string{"CONFIRMATION REQUIRED", query, payload.ApprovalID, "AIWORK", payload.ExpiresAt} {
		if !strings.Contains(text, want) {
			t.Errorf("text missing %q", want)
		}
	}
	if strings.Contains(text, "You must first call") {
		t.Fatal("rejection still tells the caller to self-approve")
	}

	resp := queryToolError(1, "Query Error: "+text, err)
	result := resp.Result.(CallToolResult)
	if !result.IsError {
		t.Fatal("confirmation response must be an error")
	}
	if !strings.Contains(result.Content[0].Text, query) {
		t.Fatal("text block dropped the statement")
	}
	got, ok := result.StructuredContent.(confirmationRequiredPayload)
	if !ok || got.ApprovalID != payload.ApprovalID || got.Query != query {
		t.Fatalf("structured content: %#v", result.StructuredContent)
	}
}

func TestApprovalExpiresWithoutTouchingTheOther(t *testing.T) {
	s := newTestMCPServer()
	s.isDynamic = true
	s.activeAlias = "ALIAS_A"
	errA := s.requireConfirmationForModification("DELETE", []string{"temp_a"}, "ALIAS_A", "DELETE FROM temp_a WHERE id = 1")
	errB := s.requireConfirmationForModification("DELETE", []string{"temp_b"}, "ALIAS_B", "DELETE FROM temp_b WHERE id = 1")
	payA, _ := confirmationFrom(errA)
	payB, _ := confirmationFrom(errB)

	s.confirmMu.Lock()
	s.pendingApprovals[payA.ApprovalID].ExpiresAt = time.Now().Add(-time.Second)
	s.confirmMu.Unlock()

	resp := s.handleToolCall(1, CallToolParams{
		Name: "confirm_operation",
		Arguments: map[string]interface{}{
			"approval_id": payA.ApprovalID,
			"description": "DELETE on tables: temp_a (alias ALIAS_A)",
		},
	})
	if !resp.Result.(CallToolResult).IsError {
		t.Fatal("expired approval must be rejected")
	}
	s.confirmMu.Lock()
	defer s.confirmMu.Unlock()
	if _, ok := s.pendingApprovals[payA.ApprovalID]; ok {
		t.Fatal("expired approval must be removed")
	}
	other := s.pendingApprovals[payB.ApprovalID]
	if other == nil || other.Approved || time.Until(other.ExpiresAt) < 80*time.Second {
		t.Fatalf("the other approval must keep its lifetime: %+v", other)
	}
}

func TestDisconnectDropsOnlyClosedAlias(t *testing.T) {
	s := newTestMCPServer()
	s.isDynamic = true
	s.activeAlias = "ALIAS_A"
	if err := s.requireConfirmationForModification("DELETE", []string{"temp_a"}, "ALIAS_A", "DELETE FROM temp_a"); err == nil {
		t.Fatal("expected a confirmation")
	}
	if err := s.requireConfirmationForModification("DELETE", []string{"temp_b"}, "ALIAS_B", "DELETE FROM temp_b"); err == nil {
		t.Fatal("expected a confirmation")
	}
	resp := s.toolDynamicDisconnect(1, CallToolParams{})
	if resp.Result.(CallToolResult).IsError {
		t.Fatalf("disconnect: %+v", resp.Result)
	}
	s.confirmMu.Lock()
	defer s.confirmMu.Unlock()
	foundB := false
	for _, pending := range s.pendingApprovals {
		if strings.EqualFold(pending.Alias, "ALIAS_A") {
			t.Fatal("closed alias approval must be gone")
		}
		if strings.EqualFold(pending.Alias, "ALIAS_B") {
			foundB = true
		}
	}
	if !foundB {
		t.Fatal("the other alias approval must survive disconnect")
	}
}

func TestDescriptionPathLeavesOtherApproval(t *testing.T) {
	s := newTestMCPServer()
	s.isDynamic = true
	s.activeAlias = "ALIAS_B"
	errA := s.requireConfirmationForModification("DELETE", []string{"temp_a"}, "ALIAS_A", "DELETE FROM temp_a WHERE id = 1")
	errB := s.requireConfirmationForModification("UPDATE", []string{"temp_b"}, "ALIAS_B", "UPDATE temp_b SET n = 2")
	payA, _ := confirmationFrom(errA)
	payB, _ := confirmationFrom(errB)

	resp := s.handleToolCall(1, CallToolParams{
		Name:      "confirm_operation",
		Arguments: map[string]interface{}{"description": s.pendingConfirmation.Description},
	})
	if resp.Result.(CallToolResult).IsError {
		t.Fatalf("description path: %+v", resp.Result)
	}
	s.confirmMu.Lock()
	defer s.confirmMu.Unlock()
	if s.pendingApprovals[payA.ApprovalID] == nil || s.pendingApprovals[payA.ApprovalID].Approved {
		t.Fatal("describing the latest request must not approve the other id")
	}
	if !s.pendingApprovals[payB.ApprovalID].Approved {
		t.Fatal("the latest request should be approved by description")
	}
}

func TestApprovalIDDoesNotCrossAliases(t *testing.T) {
	s := newTestMCPServer()
	s.isDynamic = true
	s.activeAlias = "ALIAS_B"
	err := s.requireConfirmationForModification("DELETE", []string{"temp_a"}, "ALIAS_A", "DELETE FROM temp_a")
	payload, ok := confirmationFrom(err)
	if !ok {
		t.Fatal(err)
	}
	resp := s.handleToolCall(1, CallToolParams{
		Name: "confirm_operation",
		Arguments: map[string]interface{}{
			"approval_id": payload.ApprovalID,
			"description": "DELETE on tables: temp_a (alias ALIAS_A)",
		},
	})
	if !resp.Result.(CallToolResult).IsError {
		t.Fatal("an approval must not be granted on a different alias")
	}
	s.confirmMu.Lock()
	defer s.confirmMu.Unlock()
	pending := s.pendingApprovals[payload.ApprovalID]
	if pending == nil || pending.Approved {
		t.Fatal("a cross-alias confirm must not consume or approve")
	}
}

func TestHideConfirmToolOmitsCatalogButKeepsDispatch(t *testing.T) {
	s := newTestMCPServer()
	s.isDynamic = true
	s.hideConfirmTool = true
	listed := s.listTools(1).Result.(ToolsListResult)
	for _, tool := range listed.Tools {
		if tool.Name == "confirm_operation" {
			t.Fatal("hidden tool must not appear in tools/list")
		}
	}
	s.pendingConfirmation = &PendingConfirmation{
		Operation:   "DELETE",
		Tables:      []string{"temp_ai"},
		Description: "DELETE on tables: temp_ai",
		ExpiresAt:   time.Now().Add(time.Minute),
	}
	call := s.handleToolCall(2, CallToolParams{
		Name:      "confirm_operation",
		Arguments: map[string]interface{}{"description": "DELETE on tables: temp_ai"},
	})
	if call.Error != nil {
		t.Fatalf("hidden tool must still dispatch: %+v", call.Error)
	}
	if call.Result.(CallToolResult).IsError {
		t.Fatalf("dispatch should reach the handler: %+v", call.Result)
	}
}

func TestLoadApprovalConfigDoesNotLogTheToken(t *testing.T) {
	t.Setenv(approvalTokenEnv, "super-secret-value")
	t.Setenv(hideConfirmToolEnv, "true")
	var buf bytes.Buffer
	s := newTestMCPServer()
	s.secLogger = newSecurityLogger(&buf)
	s.loadApprovalConfig()
	if s.approvalToken != "super-secret-value" {
		t.Fatalf("token = %q", s.approvalToken)
	}
	if !s.hideConfirmTool {
		t.Fatal("hide flag was not loaded")
	}
	if strings.Contains(buf.String(), "super-secret-value") {
		t.Fatalf("startup log leaked the token: %s", buf.String())
	}
}

func TestApprovalLogRedactsCredentialShapedSQL(t *testing.T) {
	s := newTestMCPServer()
	s.isDynamic = true
	s.activeAlias = "AIWORK"
	var buf bytes.Buffer
	s.secLogger = newSecurityLogger(&buf)
	query := "UPDATE temp_ai SET password=secret WHERE id = 1"
	err := s.requireConfirmationForModification("UPDATE", []string{"temp_ai"}, "AIWORK", query)
	payload, ok := confirmationFrom(err)
	if !ok {
		t.Fatal(err)
	}
	resp := s.handleToolCall(1, CallToolParams{
		Name: "confirm_operation",
		Arguments: map[string]interface{}{
			"approval_id": payload.ApprovalID,
			"description": "UPDATE on tables: temp_ai (alias AIWORK)",
		},
	})
	if resp.Result.(CallToolResult).IsError {
		t.Fatalf("approve: %+v", resp.Result)
	}
	logged := buf.String()
	if strings.Contains(logged, "secret") || strings.Contains(logged, "password=") {
		t.Fatalf("credential-shaped SQL leaked: %s", logged)
	}
	if !strings.Contains(logged, "[redacted]") || !strings.Contains(logged, payload.ApprovalID) {
		t.Fatalf("audit event missing id or redaction: %s", logged)
	}
}
