package mcp

import "encoding/json"

type RPCMessage struct {
	JSONRPC string         `json:"jsonrpc" example:"2.0"`
	ID      int64          `json:"id,omitempty" example:"1"`
	Method  string         `json:"method" example:"tools/call"`
	Params  map[string]any `json:"params,omitempty"`
}

type RPCResponse struct {
	JSONRPC string         `json:"jsonrpc" example:"2.0"`
	ID      int64          `json:"id" example:"1"`
	Result  map[string]any `json:"result,omitempty"`
	Error   *RPCError      `json:"error,omitempty"`
}

type implementation struct {
	Name    string `json:"name"`
	Title   string `json:"title,omitempty"`
	Version string `json:"version"`
}

type initializeParams struct {
	ProtocolVersion string          `json:"protocolVersion"`
	Capabilities    json.RawMessage `json:"capabilities"`
	ClientInfo      implementation  `json:"clientInfo"`
}

type toolsCapability struct {
	ListChanged bool `json:"listChanged"`
}

type serverCapabilities struct {
	Tools toolsCapability `json:"tools"`
}

type initializeResult struct {
	ProtocolVersion string             `json:"protocolVersion"`
	Capabilities    serverCapabilities `json:"capabilities"`
	ServerInfo      implementation     `json:"serverInfo"`
	Instructions    string             `json:"instructions,omitempty"`
}

type toolAnnotations struct {
	Title           string `json:"title,omitempty"`
	ReadOnlyHint    bool   `json:"readOnlyHint"`
	DestructiveHint bool   `json:"destructiveHint"`
	IdempotentHint  bool   `json:"idempotentHint"`
	OpenWorldHint   bool   `json:"openWorldHint"`
}

type toolDescriptor struct {
	Name        string          `json:"name"`
	Title       string          `json:"title,omitempty"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
	Annotations toolAnnotations `json:"annotations"`
}

type listToolsResult struct {
	Tools []toolDescriptor `json:"tools"`
}

type callToolParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type textContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type callToolResult struct {
	Content           []textContent   `json:"content"`
	StructuredContent json.RawMessage `json:"structuredContent,omitempty"`
	IsError           bool            `json:"isError"`
}

type TemplateSummary struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Group       string `json:"group,omitempty"`
	Kind        string `json:"kind,omitempty"`
	Description string `json:"description,omitempty"`
}

type TemplateList struct {
	Items  []TemplateSummary `json:"items"`
	Count  int               `json:"count"`
	Total  int               `json:"total"`
	Limit  int               `json:"limit"`
	Offset int               `json:"offset"`
}

type TemplateView struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Group       string `json:"group,omitempty"`
	Kind        string `json:"kind,omitempty"`
	Description string `json:"description,omitempty"`
	Body        string `json:"body"`
}

type TemplateItem struct {
	Item TemplateView `json:"item"`
}

type RenderedEvent struct {
	Rendered string `json:"rendered"`
}

type PlaceholderView struct {
	ID          int64           `json:"id,omitempty"`
	Name        string          `json:"name"`
	Token       string          `json:"token"`
	Category    string          `json:"category,omitempty"`
	Description string          `json:"description,omitempty"`
	Example     string          `json:"example,omitempty"`
	Local       bool            `json:"local,omitempty"`
	Rule        json.RawMessage `json:"rule,omitempty"`
}

type PlaceholderList struct {
	Items []PlaceholderView `json:"items"`
	Count int               `json:"count"`
}

type PlaceholderItem struct {
	Item PlaceholderView `json:"item"`
}

type PlaceholderExample struct {
	Example string `json:"example"`
}
