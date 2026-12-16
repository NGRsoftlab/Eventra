package mcp

import (
	"bytes"
	"encoding/json"
)

const jsonrpcVersion = "2.0"

const (
	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternalError  = -32603
)

var nullID = json.RawMessage("null")

type message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   json.RawMessage `json:"error,omitempty"`
}

func (m message) notification() bool {
	return m.ID == nil
}

func (m message) reply() bool {
	return m.Method == "" && (m.Result != nil || m.Error != nil)
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func failure(id json.RawMessage, code int, message string) *response {
	if id == nil {
		id = nullID
	}
	return &response{JSONRPC: jsonrpcVersion, ID: id, Error: &RPCError{Code: code, Message: message}}
}

func success(id json.RawMessage, result any) *response {
	raw, err := json.Marshal(result)
	if err != nil {
		return failure(id, codeInternalError, err.Error())
	}
	return &response{JSONRPC: jsonrpcVersion, ID: id, Result: raw}
}

func validID(id json.RawMessage) bool {
	trimmed := bytes.TrimSpace(id)
	if len(trimmed) == 0 {
		return false
	}
	switch trimmed[0] {
	case '"':
		var value string
		return json.Unmarshal(trimmed, &value) == nil
	case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		var value json.Number
		return json.Unmarshal(trimmed, &value) == nil
	default:
		return false
	}
}
