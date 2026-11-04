package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
)

// Frame limits and JSON-RPC classification for stdio.
//
// A frame larger than maxFrameBytes is discarded through the next newline and
// rejected. It is not truncated into a parse, and it does not close the session.
// An incomplete frame at EOF closes the session after an explicit log; there is
// no silent drop and no response for a message that never finished.
const maxFrameBytes = 4 * 1024 * 1024

const (
	frameSkip = iota
	frameRequest
	frameNotification
	frameError
)

type classifiedFrame struct {
	kind  int
	req   MCPRequest
	idRaw json.RawMessage
	idKey string
	code  int
	msg   string
}

type wireMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *MCPError       `json:"error,omitempty"`
}

// readFrame reads one newline-delimited frame.
// tooBig is true when the payload exceeded max and the remainder of the line
// was discarded so the next frame stays aligned.
func readFrame(r *bufio.Reader, max int) (line []byte, tooBig bool, err error) {
	if max <= 0 {
		max = maxFrameBytes
	}
	var acc []byte
	for {
		b, readErr := r.ReadByte()
		if readErr != nil {
			if readErr == io.EOF && len(acc) == 0 {
				return nil, false, io.EOF
			}
			if readErr == io.EOF {
				return nil, false, io.ErrUnexpectedEOF
			}
			return nil, false, readErr
		}
		if b == '\n' {
			if len(acc) > 0 && acc[len(acc)-1] == '\r' {
				acc = acc[:len(acc)-1]
			}
			return acc, false, nil
		}
		if len(acc) >= max {
			if derr := discardUntilNewline(r); derr != nil && derr != io.EOF {
				return nil, true, derr
			}
			return nil, true, nil
		}
		acc = append(acc, b)
	}
}

func discardUntilNewline(r *bufio.Reader) error {
	for {
		b, err := r.ReadByte()
		if err != nil {
			return err
		}
		if b == '\n' {
			return nil
		}
	}
}

func classifyFrame(line []byte) classifiedFrame {
	trim := bytes.TrimSpace(line)
	if len(trim) == 0 {
		return classifiedFrame{kind: frameSkip}
	}
	// Check JSON syntax before classifying its shape: a broken array or
	// scalar is a parse error, not an invalid JSON-RPC request.
	if !json.Valid(trim) {
		return frameErr(-32700, "Parse error", nil)
	}
	if trim[0] == '[' {
		return frameErr(-32600, "Invalid Request: JSON-RPC batching is not supported", nil)
	}
	if trim[0] != '{' {
		return frameErr(-32600, "Invalid Request", nil)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(trim, &obj); err != nil {
		return frameErr(-32700, "Parse error", nil)
	}
	var version string
	if raw, ok := obj["jsonrpc"]; !ok || json.Unmarshal(raw, &version) != nil || version != "2.0" {
		return frameErr(-32600, "Invalid Request: jsonrpc must be \"2.0\"", readableID(obj["id"]))
	}
	_, hasID := obj["id"]
	var idVal interface{}
	var idKey string
	if hasID {
		var ok bool
		idVal, idKey, ok = parseRequestID(obj["id"])
		if !ok {
			msg := "Invalid Request: id must be a string or integer"
			if string(bytes.TrimSpace(obj["id"])) == "null" {
				msg = "Invalid Request: id must not be null"
			}
			return frameErr(-32600, msg, nil)
		}
	}
	var method string
	if raw, ok := obj["method"]; ok {
		if err := json.Unmarshal(raw, &method); err != nil || method == "" {
			return frameErr(-32600, "Invalid Request: method must be a string", idRawIf(hasID, obj["id"]))
		}
	}
	if method == "" {
		return frameErr(-32600, "Invalid Request: method is required", idRawIf(hasID, obj["id"]))
	}
	var params interface{}
	if raw, ok := obj["params"]; ok && string(bytes.TrimSpace(raw)) != "null" {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if err := dec.Decode(&params); err != nil {
			return frameErr(-32602, "Invalid params", idRawIf(hasID, obj["id"]))
		}
	}
	req := MCPRequest{JSONRPC: "2.0", ID: idVal, Method: method, Params: params}
	if !hasID {
		return classifiedFrame{kind: frameNotification, req: req}
	}
	return classifiedFrame{
		kind:  frameRequest,
		req:   req,
		idRaw: append(json.RawMessage(nil), obj["id"]...),
		idKey: idKey,
	}
}

func idRawIf(hasID bool, raw json.RawMessage) json.RawMessage {
	if !hasID {
		return nil
	}
	return raw
}

func readableID(raw json.RawMessage) json.RawMessage {
	if _, _, ok := parseRequestID(raw); !ok {
		return nil
	}
	return raw
}

func frameErr(code int, msg string, idRaw json.RawMessage) classifiedFrame {
	if len(bytes.TrimSpace(idRaw)) == 0 {
		idRaw = json.RawMessage("null")
	}
	return classifiedFrame{kind: frameError, code: code, msg: msg, idRaw: append(json.RawMessage(nil), idRaw...)}
}

// parseRequestID accepts a JSON string or integer and rejects null, floats,
// and any other type. The key is the exact JSON token so 1 and "1" differ.
func parseRequestID(raw json.RawMessage) (id interface{}, key string, ok bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil, "", false
	}
	if raw[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, "", false
		}
		return s, string(raw), true
	}
	if !isJSONInteger(raw) {
		return nil, "", false
	}
	return json.Number(string(raw)), string(raw), true
}

func isJSONInteger(raw []byte) bool {
	if len(raw) == 0 {
		return false
	}
	i := 0
	if raw[0] == '-' {
		if len(raw) == 1 {
			return false
		}
		i++
	}
	if raw[i] == '0' && i+1 < len(raw) {
		return false
	}
	for ; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return false
		}
	}
	return true
}
