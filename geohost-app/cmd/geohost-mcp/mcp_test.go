package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMCPHandleRPC(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/status":
			_, _ = w.Write([]byte(`{"status":"operational"}`))
		case "/api/v1/projects":
			if r.Header.Get("Authorization") != "Bearer tok123" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`[{"id":1}]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := &http.Client{Timeout: 5 * time.Second}
	initResp := handleRPC(client, srv.URL, "tok123", rpcRequest{JSONRPC: "2.0", ID: 1, Method: "initialize"})
	if initResp.Error != nil || initResp.Result == nil {
		t.Fatalf("initialize failed: %+v", initResp)
	}
	listResp := handleRPC(client, srv.URL, "tok123", rpcRequest{JSONRPC: "2.0", ID: 2, Method: "tools/list"})
	if listResp.Error != nil {
		t.Fatalf("tools/list failed: %+v", listResp)
	}
	callResp := handleRPC(client, srv.URL, "tok123", rpcRequest{
		JSONRPC: "2.0",
		ID:      3,
		Method:  "tools/call",
		Params:  []byte(`{"name":"geohost_status","arguments":{}}`),
	})
	if callResp.Error != nil {
		t.Fatalf("tools/call status failed: %+v", callResp)
	}
	callProj := handleRPC(client, srv.URL, "tok123", rpcRequest{
		JSONRPC: "2.0",
		ID:      4,
		Method:  "tools/call",
		Params:  []byte(`{"name":"geohost_list_projects","arguments":{}}`),
	})
	if callProj.Error != nil {
		t.Fatalf("tools/call projects failed: %+v", callProj)
	}
	bad := handleRPC(client, srv.URL, "", rpcRequest{JSONRPC: "2.0", ID: 5, Method: "unknown/method"})
	if bad.Error == nil || !strings.Contains(bad.Error.Message, "method not found") {
		t.Fatalf("expected method not found error, got %+v", bad)
	}
}
