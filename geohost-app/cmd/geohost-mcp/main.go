// Command geohost-mcp exposes a lightweight stdio Model Context Protocol (MCP)
// server wrapping GeoHost's REST API so Cursor, Claude Code, and Antigravity
// agents can inspect platform health, list projects, import configs, and run
// vibe-code graduation audits directly from their tool loop.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcResponse struct {
	JSONRPC string `json:"jsonrpc"`
	ID      any    `json:"id"`
	Result  any    `json:"result,omitempty"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func main() {
	baseURL := strings.TrimRight(os.Getenv("GEOHOST_URL"), "/")
	if baseURL == "" {
		baseURL = "https://geohost.site"
	}
	token := strings.TrimSpace(os.Getenv("GEOHOST_TOKEN"))
	client := &http.Client{Timeout: 20 * time.Second}

	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	enc := json.NewEncoder(os.Stdout)

	for scanner.Scan() {
		var req rpcRequest
		if err := json.Unmarshal(scanner.Bytes(), &req); err != nil {
			continue
		}
		if req.ID == nil {
			continue // notification
		}
		resp := handleRPC(client, baseURL, token, req)
		_ = enc.Encode(resp)
	}
}

func handleRPC(client *http.Client, baseURL, token string, req rpcRequest) rpcResponse {
	switch req.Method {
	case "initialize":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": "2024-11-05",
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "geohost-mcp", "version": "1.0.0"},
			},
		}
	case "tools/list":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"tools": []map[string]any{
					{"name": "geohost_status", "description": "Check live GeoHost platform status and uptime.", "inputSchema": map[string]any{"type": "object"}},
					{"name": "geohost_list_projects", "description": "List authenticated user's GeoHost projects (requires GEOHOST_TOKEN).", "inputSchema": map[string]any{"type": "object"}},
					{"name": "geohost_import_config", "description": "Convert vercel.json / netlify.toml / railway.toml to geohost.toml.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"filename": map[string]any{"type": "string"}, "content": map[string]any{"type": "string"}}, "required": []string{"filename", "content"}}},
					{"name": "geohost_vibe_audit", "description": "Run a vibe-code graduation security audit on source snippets/files.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"files": map[string]any{"type": "object"}}, "required": []string{"files"}}},
					{"name": "geohost_cost_receipt", "description": "Calculate monthly cost savings vs typical PaaS platforms.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"requests": map[string]any{"type": "number"}, "egress_mb": map[string]any{"type": "number"}, "active_hours": map[string]any{"type": "number"}}}},
				},
			},
		}
	case "tools/call":
		var params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return errResp(req.ID, -32602, "invalid params")
		}
		text, err := callTool(client, baseURL, token, params.Name, params.Arguments)
		if err != nil {
			return rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: map[string]any{
					"isError": true,
					"content": []map[string]string{{"type": "text", "text": err.Error()}},
				},
			}
		}
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"content": []map[string]string{{"type": "text", "text": text}},
			},
		}
	default:
		return errResp(req.ID, -32601, "method not found: "+req.Method)
	}
}

func callTool(client *http.Client, baseURL, token, name string, args map[string]any) (string, error) {
	switch name {
	case "geohost_status":
		return doHTTP(client, http.MethodGet, baseURL+"/api/v1/status", "", nil)
	case "geohost_list_projects":
		if token == "" {
			return "", fmt.Errorf("GEOHOST_TOKEN is required")
		}
		return doHTTP(client, http.MethodGet, baseURL+"/api/v1/projects", token, nil)
	case "geohost_import_config":
		return doHTTP(client, http.MethodPost, baseURL+"/api/v1/import-config", token, args)
	case "geohost_vibe_audit":
		return doHTTP(client, http.MethodPost, baseURL+"/api/v1/vibe-audit", token, args)
	case "geohost_cost_receipt":
		return doHTTP(client, http.MethodPost, baseURL+"/api/v1/cost-receipt", token, args)
	default:
		return "", fmt.Errorf("unknown tool: %s", name)
	}
}

func doHTTP(client *http.Client, method, url, token string, body any) (string, error) {
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, r)
	if err != nil {
		return "", err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

func errResp(id any, code int, msg string) rpcResponse {
	return rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error: &struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		}{Code: code, Message: msg},
	}
}
