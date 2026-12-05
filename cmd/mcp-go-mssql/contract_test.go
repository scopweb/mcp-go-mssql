package main

// Tests for the common contract: the envelope of 13 fields that every tool
// response publishes in structuredContent.

import (
	"encoding/json"
	"strings"
	"testing"
)

// contractFields are the 13 fields of the common envelope. The names are part
// of the contract: the orchestrator reads them by name.
var contractFields = []string{
	"success", "summary", "command", "path", "exitCode", "durationMs",
	"timedOut", "truncated", "stdout", "stderr", "data", "errors", "requestId",
}

// envelopeOf returns the envelope published in structuredContent.
func envelopeOf(t *testing.T, response *MCPResponse) Envelope {
	t.Helper()
	result, ok := response.Result.(CallToolResult)
	if !ok {
		t.Fatalf("unexpected result type: %T", response.Result)
	}
	env, ok := result.StructuredContent.(Envelope)
	if !ok {
		t.Fatalf("structuredContent deberia ser el sobre, obtuve %T", result.StructuredContent)
	}
	return env
}

// TestEveryToolResponseCarriesTheEnvelope checks the dispatcher: no tool can
// forget the contract.
func TestEveryToolResponseCarriesTheEnvelope(t *testing.T) {
	setupTestEnv()
	server := newTestMCPServer()

	response := server.handleToolCall("test-id", CallToolParams{
		Name:      "explore",
		Arguments: map[string]interface{}{"type": "tables"},
	})
	if response == nil {
		t.Fatal("expected a response")
	}

	env := envelopeOf(t, response)
	if env.Summary == "" {
		t.Error("el summary no puede ir vacio")
	}
	if env.RequestID == "" {
		t.Error("el requestId no puede ir vacio")
	}
	if env.Command != "explore" {
		t.Errorf("command inesperado: %q", env.Command)
	}
	if env.Success {
		t.Error("sin base de datos la tool falla: success debe ser false")
	}
	if len(env.Errors) == 0 {
		t.Error("un fallo sin errores no es explicable")
	}
	if env.Errors[0].Code != errDBNotConnected {
		t.Errorf("codigo inesperado: %q", env.Errors[0].Code)
	}
	if env.Errors[0].Message == "" {
		t.Errorf("el error necesita un mensaje: %+v", env.Errors[0])
	}
}

// TestTheEnvelopeCarriesTheThirteenFields checks the shape of the envelope.
func TestTheEnvelopeCarriesTheThirteenFields(t *testing.T) {
	response := withEnvelope(&MCPResponse{
		JSONRPC: "2.0",
		ID:      1,
		Result: CallToolResult{
			Content: []ContentItem{{Type: "text", Text: "3 filas"}},
		},
	}, "query_database")

	result := response.Result.(CallToolResult)
	encoded, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	for _, field := range contractFields {
		if _, ok := fields[field]; !ok {
			t.Errorf("falta el campo %q en el sobre", field)
		}
	}
}

// TestTheNativePayloadTravelsInsideData checks that nothing that is read
// today stops being read.
func TestTheNativePayloadTravelsInsideData(t *testing.T) {
	catalog := CatalogResult{
		ResultEnvelope: ResultEnvelope{RowCount: 7, Truncated: true},
		Rows:           []map[string]interface{}{{"id": 1}},
	}
	response := withEnvelope(&MCPResponse{
		JSONRPC: "2.0",
		ID:      1,
		Result: CallToolResult{
			Content:           []ContentItem{{Type: "text", Text: "Tables found"}},
			StructuredContent: catalog,
		},
	}, "explore")

	env := envelopeOf(t, response)
	payload, ok := env.Data.(CatalogResult)
	if !ok {
		t.Fatalf("data deberia traer el CatalogResult nativo, obtuve %T", env.Data)
	}
	if payload.RowCount != 7 {
		t.Errorf("el payload nativo esta incompleto: %+v", payload)
	}
	if !env.Truncated {
		t.Error("el truncado del payload nativo debe llegar al sobre")
	}
	if env.Summary != "7 filas" {
		t.Errorf("summary inesperado: %q", env.Summary)
	}
}

// TestTheUsageLogStillCountsRows is the regression that matters: the log
// reads the native payload, which now travels inside the envelope. Reading
// structuredContent directly would stop counting rows, silently.
func TestTheUsageLogStillCountsRows(t *testing.T) {
	catalog := CatalogResult{
		ResultEnvelope: ResultEnvelope{RowCount: 5, Truncated: true},
		Rows:           []map[string]interface{}{{"id": 1}},
	}
	response := withEnvelope(&MCPResponse{
		JSONRPC: "2.0",
		ID:      1,
		Result: CallToolResult{
			Content:           []ContentItem{{Type: "text", Text: "Tables found"}},
			StructuredContent: catalog,
		},
	}, "explore")

	rows, truncated, _, _, _, _, isToolError := usageFromResponse(response)
	if rows == nil || *rows != 5 {
		t.Fatalf("el log de uso dejo de contar filas: %v", rows)
	}
	if truncated == nil || !*truncated {
		t.Errorf("el log de uso dejo de ver el truncado: %v", truncated)
	}
	if isToolError {
		t.Error("una respuesta correcta no es un error de tool")
	}
}

// TestTheTextDoesNotChange checks the compatibility: the text the client has
// always read is still there.
func TestTheTextDoesNotChange(t *testing.T) {
	response := withEnvelope(&MCPResponse{
		JSONRPC: "2.0",
		ID:      1,
		Result: CallToolResult{
			Content: []ContentItem{{Type: "text", Text: "Tables found:\n[]"}},
		},
	}, "explore")

	result := response.Result.(CallToolResult)
	if len(result.Content) == 0 || result.Content[0].Text != "Tables found:\n[]" {
		t.Errorf("el texto debe quedarse igual: %+v", result.Content)
	}
}

// TestTheApprovalPayloadKeepsItsCode checks that the approval flow is not
// broken by the envelope.
func TestTheApprovalPayloadKeepsItsCode(t *testing.T) {
	payload := confirmationRequiredPayload{
		Error:      "approval_required",
		ApprovalID: "apr-1",
		Operation:  "update",
	}
	response := withEnvelope(&MCPResponse{
		JSONRPC: "2.0",
		ID:      1,
		Result: CallToolResult{
			Content:           []ContentItem{{Type: "text", Text: "Error: approval required"}},
			StructuredContent: payload,
			IsError:           true,
		},
	}, "query_database")

	env := envelopeOf(t, response)
	if len(env.Errors) != 1 || env.Errors[0].Code != "approval_required" {
		t.Fatalf("el codigo de aprobacion debe sobrevivir: %+v", env.Errors)
	}
	approval, ok := env.Data.(confirmationRequiredPayload)
	if !ok {
		t.Fatalf("data deberia traer el payload de aprobacion, obtuve %T", env.Data)
	}
	if approval.ApprovalID != "apr-1" {
		t.Errorf("el approval_id debe viajar en data: %+v", approval)
	}
}

// TestTheFailureCodeIsStable checks the classification of the failures.
func TestTheFailureCodeIsStable(t *testing.T) {
	cases := []struct {
		text string
		want string
	}{
		{"Error: Database not connected. Call the get_database_info tool", errDBNotConnected},
		{"Error in explore: context deadline exceeded", errQueryTimeout},
		{"Error: Invalid object name 'x'", errSQL},
		{"Error: table_name is required", errInvalidArgument},
		{"Error: algo raro", errToolError},
	}
	for _, tc := range cases {
		if got := failureCode(tc.text, nil); got != tc.want {
			t.Errorf("failureCode(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}
}

// TestSealResolvesSuccessWithErrors checks the invariants.
func TestSealResolvesSuccessWithErrors(t *testing.T) {
	env := Envelope{
		Success: true,
		Summary: "ok",
		Errors:  []EnvelopeErr{{Code: "x", Message: "y"}},
	}.seal()
	if env.Success {
		t.Error("success=true con errors es un estado imposible")
	}
}

// TestTheSummaryIsOneLine checks that the agent reads one line first.
func TestTheSummaryIsOneLine(t *testing.T) {
	summary := failureSummary("Error: Database not connected.\nCall the get_database_info tool")
	if strings.Contains(summary, "\n") {
		t.Errorf("el summary debe ser una linea: %q", summary)
	}
	if summary != "Database not connected." {
		t.Errorf("summary inesperado: %q", summary)
	}
}
