package main

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
)

// Protocol rules for the stdio server. The requirements matrix that these
// rules implement lives at the top of stdio_session.go. This file does not
// claim full MCP conformance.

// supportedProtocolVersion is the only revision the legacy initialize
// handshake advertises. 2026-07-28 is served by server/discover and
// per-request _meta; it is not echoed from initialize. Older revisions are
// not listed: 2024-11-05 required JSON-RPC batching, and 2025-06-18 has not
// been compatibility-tested against this server's results. A client that
// sends another well-formed YYYY-MM-DD version on initialize is negotiated
// to this one. The client decides whether to disconnect.
const supportedProtocolVersion = "2025-11-25"

// protocolVersionPattern matches the spec's YYYY-MM-DD version tokens.
// It does not check that the date exists. A token that matches is a version
// to negotiate; anything else is a malformed parameter.
var protocolVersionPattern = regexp.MustCompile("^[0-9]{4}-[0-9]{2}-[0-9]{2}$")

// negotiateProtocolVersion distinguishes a well-formed unknown version from
// malformed initialize params.
//
// A missing, non-string, or non-date protocolVersion is invalid params
// (-32602). A date this server does not implement is not an error: the
// response carries supportedProtocolVersion. The spec requires that
// negotiation, and it does not require the server to reject the handshake.
func negotiateProtocolVersion(params interface{}) (string, *MCPError) {
	requested, ok := protocolVersionValue(params)
	if !ok || !protocolVersionPattern.MatchString(requested) {
		return "", &MCPError{
			Code:    -32602,
			Message: "Invalid params: protocolVersion must be a YYYY-MM-DD string",
			Data: map[string]interface{}{
				"supported": []string{supportedProtocolVersion},
				"requested": requested,
			},
		}
	}
	if requested == supportedProtocolVersion {
		return requested, nil
	}
	return supportedProtocolVersion, nil
}

func protocolVersionValue(params interface{}) (string, bool) {
	if params == nil {
		return "", false
	}
	switch p := params.(type) {
	case InitializeParams:
		if p.ProtocolVersion == "" {
			return "", false
		}
		return p.ProtocolVersion, true
	case map[string]interface{}:
		ver, ok := p["protocolVersion"].(string)
		return ver, ok && ver != ""
	default:
		raw, err := json.Marshal(params)
		if err != nil {
			return "", false
		}
		var probe struct {
			ProtocolVersion json.RawMessage `json:"protocolVersion"`
		}
		if err := json.Unmarshal(raw, &probe); err != nil || len(probe.ProtocolVersion) == 0 || string(probe.ProtocolVersion) == "null" {
			return "", false
		}
		var ver string
		if err := json.Unmarshal(probe.ProtocolVersion, &ver); err != nil || ver == "" {
			return "", false
		}
		return ver, true
	}
}

// Published JSON Schema subset. We do not ship a general validator.
// Keywords we emit and check: type, properties, required.
// Dialect: JSON Schema 2020-12 by omission of $schema. Other dialects are not accepted.
// outputSchema is not published. Publishing it without checking structured
// results would be a conformance gap, so validatePublishedTools rejects the key.

var publishedSchemaTypes = map[string]struct{}{
	"string":  {},
	"integer": {},
	"number":  {},
	"boolean": {},
}

func validatePublishedTools(tools []Tool) error {
	for _, tool := range tools {
		if err := validatePublishedSchema(tool.Name, tool.InputSchema); err != nil {
			return err
		}
		encoded, err := json.Marshal(tool)
		if err != nil {
			return fmt.Errorf("%s: schema marshal: %w", tool.Name, err)
		}
		var probe map[string]json.RawMessage
		if err := json.Unmarshal(encoded, &probe); err != nil {
			return fmt.Errorf("%s: schema probe: %w", tool.Name, err)
		}
		if _, published := probe["outputSchema"]; published {
			return fmt.Errorf("%s: outputSchema is published but structured results are not validated against it", tool.Name)
		}
	}
	return nil
}

func validatePublishedSchema(toolName string, schema InputSchema) error {
	if schema.Type != "object" {
		return fmt.Errorf("%s: inputSchema.type must be object", toolName)
	}
	for name, prop := range schema.Properties {
		if _, ok := publishedSchemaTypes[prop.Type]; !ok {
			return fmt.Errorf("%s: property %s has unsupported type %q", toolName, name, prop.Type)
		}
	}
	for _, req := range schema.Required {
		if _, ok := schema.Properties[req]; !ok {
			return fmt.Errorf("%s: required %q is not a published property", toolName, req)
		}
	}
	return nil
}

// validateToolArguments checks a tools/call argument object against the
// subset published for that tool. Extra properties are allowed: the published
// schemas do not set additionalProperties to false.
// A failure is a tool execution error, not a protocol error, so the model can
// correct the call. Structurally invalid tools/call params stay -32602.
func validateToolArguments(schema InputSchema, args map[string]interface{}) error {
	if args == nil {
		args = map[string]interface{}{}
	}
	for _, key := range schema.Required {
		val, ok := args[key]
		if !ok || val == nil {
			return fmt.Errorf("missing required argument %q", key)
		}
	}
	for key, prop := range schema.Properties {
		val, ok := args[key]
		if !ok || val == nil {
			continue
		}
		if !argumentMatches(prop.Type, val) {
			return fmt.Errorf("argument %q must be %s", key, prop.Type)
		}
	}
	return nil
}

func argumentMatches(typ string, val interface{}) bool {
	switch typ {
	case "string":
		_, ok := val.(string)
		return ok
	case "boolean":
		_, ok := val.(bool)
		return ok
	case "integer":
		return isWholeNumber(val)
	case "number":
		return isJSONNumber(val)
	default:
		return false
	}
}

func isJSONNumber(val interface{}) bool {
	switch val.(type) {
	case int, int32, int64, float32, float64, json.Number:
		return true
	default:
		return false
	}
}

func isWholeNumber(val interface{}) bool {
	switch n := val.(type) {
	case int, int32, int64:
		return true
	case float32:
		return !math.IsInf(float64(n), 0) && float32(math.Trunc(float64(n))) == n
	case float64:
		return !math.IsInf(n, 0) && !math.IsNaN(n) && n == math.Trunc(n)
	case json.Number:
		if _, err := n.Int64(); err == nil {
			return true
		}
		f, err := n.Float64()
		return err == nil && !math.IsInf(f, 0) && f == math.Trunc(f)
	default:
		return false
	}
}
