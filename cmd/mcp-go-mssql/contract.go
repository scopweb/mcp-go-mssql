package main

// The common contract: the envelope of 13 fields that every tool returns.
//
// The native payload of the server travels inside data, so nothing that is
// read today stops being read: the envelope is added, not substituted. The
// text of the response does not change either.
//
// Invariants:
//
//  1. success=true  => errors is empty.
//  2. success=false => errors has at least one {code, message}.
//  3. summary is never empty: it is the first line the agent reads.
//  4. stdout/stderr carry the literal output of the tool.
//
// The error codes are stable: the agent decides with the code, not with the
// message.

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Envelope is the common contract object.
type Envelope struct {
	Success    bool          `json:"success"`
	Summary    string        `json:"summary"`
	Command    string        `json:"command"`
	Path       string        `json:"path"`
	ExitCode   int           `json:"exitCode"`
	DurationMs int64         `json:"durationMs"`
	TimedOut   bool          `json:"timedOut"`
	Truncated  bool          `json:"truncated"`
	Stdout     string        `json:"stdout"`
	Stderr     string        `json:"stderr"`
	Data       any           `json:"data"`
	Errors     []EnvelopeErr `json:"errors"`
	RequestID  string        `json:"requestId"`
}

// EnvelopeErr is one coded failure.
type EnvelopeErr struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Error codes of the contract.
const (
	errDBNotConnected  = "db_not_connected"
	errApprovalNeeded  = "approval_required"
	errQueryTimeout    = "query_timeout"
	errSQL             = "sql_error"
	errInvalidArgument = "invalid_arguments"
	errToolError       = "tool_error"
)

// seal enforces the invariants of the contract.
//
// A failure without an explanation is not a failure the agent can act on, so
// the error is synthesized when it is missing. And an answer that claims
// success while listing errors is a failure.
func (e Envelope) seal() Envelope {
	if e.Summary == "" {
		if e.Success {
			e.Summary = "ok"
		} else {
			e.Summary = "fallo"
		}
	}
	if e.Errors == nil {
		e.Errors = []EnvelopeErr{}
	}
	if !e.Success && len(e.Errors) == 0 {
		message := firstLine(e.Stderr)
		if message == "" {
			message = firstLine(e.Stdout)
		}
		if message == "" {
			message = e.Summary
		}
		e.Errors = []EnvelopeErr{{Code: errToolError, Message: message}}
	}
	if e.Success && len(e.Errors) > 0 {
		e.Success = false
	}
	for i := range e.Errors {
		if e.Errors[i].Code == "" {
			e.Errors[i].Code = errToolError
		}
		if e.Errors[i].Message == "" {
			e.Errors[i].Message = "fallo sin detalle"
		}
	}
	return e
}

// withEnvelope makes sure that a tool response carries the common envelope.
//
// It is applied once, at the dispatcher, so no tool can forget it. The native
// payload (when the tool publishes one) travels inside data; the text stays
// exactly as it was.
func withEnvelope(resp *MCPResponse, tool string) *MCPResponse {
	if resp == nil {
		return resp
	}
	result, ok := resp.Result.(CallToolResult)
	if !ok {
		return resp
	}
	if _, already := result.StructuredContent.(Envelope); already {
		return resp
	}

	text := resultText(result)
	rows, truncated := payloadFacts(result.StructuredContent)

	env := Envelope{
		Success:   !result.IsError,
		Command:   tool,
		Truncated: truncated,
		Data:      result.StructuredContent,
		Errors:    []EnvelopeErr{},
		RequestID: newRequestID(),
	}

	if result.IsError {
		env.Stdout = ""
		env.Stderr = text
		env.Summary = failureSummary(text)
		env.Errors = []EnvelopeErr{{
			Code:    failureCode(text, result.StructuredContent),
			Message: strings.TrimSpace(text),
		}}
	} else {
		env.Stdout = text
		env.Summary = "ok"
		if rows > 0 {
			env.Summary = fmt.Sprintf("%d filas", rows)
		}
	}

	result.StructuredContent = env.seal()
	resp.Result = result
	return resp
}

// resultText returns the text of a tool result.
func resultText(result CallToolResult) string {
	var sb strings.Builder
	for _, item := range result.Content {
		if item.Text != "" {
			sb.WriteString(item.Text)
		}
	}
	return sb.String()
}

// payloadFacts reads the row count and the truncation flags of a native
// payload, whatever its concrete type.
//
// It goes through JSON on purpose: the payloads are several types with
// embedded envelopes, and reading them by name keeps this independent of the
// shape of each one.
func payloadFacts(payload any) (rows int, truncated bool) {
	if payload == nil {
		return 0, false
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return 0, false
	}
	var obj map[string]any
	if err := json.Unmarshal(encoded, &obj); err != nil {
		return 0, false
	}
	if count, ok := obj["row_count"].(float64); ok {
		rows = int(count)
	}
	if count, ok := obj["returned"].(float64); ok && count > float64(rows) {
		rows = int(count)
	}
	for _, key := range []string{"truncated", "rows_truncated", "cells_truncated", "response_truncated"} {
		if flag, ok := obj[key].(bool); ok && flag {
			truncated = true
		}
	}
	return rows, truncated
}

// failureSummary writes the one line summary of a failure.
func failureSummary(text string) string {
	line := firstLine(text)
	line = strings.TrimSpace(strings.TrimPrefix(line, "Error:"))
	if line == "" {
		return "fallo"
	}
	return line
}

// failureCode classifies a failure by its message.
//
// The codes are stable, so the agent can decide on the code and not on the
// wording of the message.
func failureCode(text string, payload any) string {
	if approval, ok := payload.(confirmationRequiredPayload); ok && approval.Error != "" {
		return approval.Error
	}
	lower := strings.ToLower(text)
	switch {
	case strings.Contains(lower, "not connected"):
		return errDBNotConnected
	case strings.Contains(lower, "approval"), strings.Contains(lower, "confirmation required"):
		return errApprovalNeeded
	case strings.Contains(lower, "timeout"), strings.Contains(lower, "deadline exceeded"):
		return errQueryTimeout
	case strings.Contains(lower, "syntax error"), strings.Contains(lower, "invalid object name"):
		return errSQL
	case strings.Contains(lower, "invalid"), strings.Contains(lower, "required"):
		return errInvalidArgument
	}
	return errToolError
}

// structuredPayload returns the native payload of a structured result.
//
// The envelope carries it inside data: the usage log has to read it there or
// it would silently stop counting rows and truncations.
func structuredPayload(content any) any {
	if env, ok := content.(Envelope); ok {
		return env.Data
	}
	return content
}

// newRequestID generates the correlation identifier of a call.
func newRequestID() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("req-%d", time.Now().UnixNano())
	}
	return "req-" + hex.EncodeToString(b[:])
}

// firstLine returns the first non-empty line of a text.
func firstLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}
