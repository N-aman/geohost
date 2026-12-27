package runtime

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

// TunnelRequest is a serialized HTTP request sent to a connected local CLI agent.
type TunnelRequest struct {
	ID      string              `json:"id"`
	Method  string              `json:"method"`
	Path    string              `json:"path"`
	Headers map[string][]string `json:"headers"`
	BodyB64 string              `json:"body_b64,omitempty"`
}

// TunnelResponse is returned by the local CLI agent for a TunnelRequest.
type TunnelResponse struct {
	ID      string              `json:"id"`
	Status  int                 `json:"status"`
	Headers map[string][]string `json:"headers"`
	BodyB64 string              `json:"body_b64,omitempty"`
}

type tunnelSession struct {
	subdomain string
	ownerID   int64
	reqCh     chan TunnelRequest
	pendingMu sync.Mutex
	pending   map[string]chan TunnelResponse
	lastSeen  time.Time
}

// TunnelHub coordinates ngrok-style reverse tunnels using pure stdlib HTTP
// long-polling (no external WebSocket deps, works reliably through Cloudflare).
type TunnelHub struct {
	mu       sync.RWMutex
	sessions map[string]*tunnelSession
	seq      int64
}

func NewTunnelHub() *TunnelHub {
	return &TunnelHub{
		sessions: make(map[string]*tunnelSession),
	}
}

func (h *TunnelHub) Register(subdomain string, ownerID int64) (*tunnelSession, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if existing, ok := h.sessions[subdomain]; ok && existing.ownerID != ownerID && time.Since(existing.lastSeen) < 60*time.Second {
		return nil, false
	}
	s := &tunnelSession{
		subdomain: subdomain,
		ownerID:   ownerID,
		reqCh:     make(chan TunnelRequest, 32),
		pending:   make(map[string]chan TunnelResponse),
		lastSeen:  time.Now(),
	}
	h.sessions[subdomain] = s
	return s, true
}

func (h *TunnelHub) Get(subdomain string) (*tunnelSession, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	s, ok := h.sessions[subdomain]
	if !ok || time.Since(s.lastSeen) > 90*time.Second {
		return nil, false
	}
	return s, true
}

func (h *TunnelHub) ListByOwner(ownerID int64) []string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	var out []string
	for sub, s := range h.sessions {
		if s.ownerID == ownerID && time.Since(s.lastSeen) <= 90*time.Second {
			out = append(out, sub)
		}
	}
	return out
}

func (h *TunnelHub) Close(subdomain string, ownerID int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s, ok := h.sessions[subdomain]; ok && s.ownerID == ownerID {
		delete(h.sessions, subdomain)
	}
}

// Forward dispatches an incoming HTTP request through the active tunnel and waits up to timeout.
func (h *TunnelHub) Forward(subdomain string, w http.ResponseWriter, r *http.Request, timeout time.Duration) bool {
	s, ok := h.Get(subdomain)
	if !ok {
		return false
	}

	h.mu.Lock()
	h.seq++
	reqID := fmt.Sprintf("treq-%d", h.seq)
	h.mu.Unlock()

	body, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	hdrs := make(map[string][]string)
	for k, v := range r.Header {
		if k == "Host" || k == "Connection" {
			continue
		}
		hdrs[k] = v
	}

	respCh := make(chan TunnelResponse, 1)
	s.pendingMu.Lock()
	s.pending[reqID] = respCh
	s.pendingMu.Unlock()
	defer func() {
		s.pendingMu.Lock()
		delete(s.pending, reqID)
		s.pendingMu.Unlock()
	}()

	treq := TunnelRequest{
		ID:      reqID,
		Method:  r.Method,
		Path:    r.URL.RequestURI(),
		Headers: hdrs,
		BodyB64: base64.StdEncoding.EncodeToString(body),
	}

	select {
	case s.reqCh <- treq:
	case <-time.After(5 * time.Second):
		http.Error(w, "tunnel agent queue full", http.StatusGatewayTimeout)
		return true
	}

	select {
	case resp := <-respCh:
		for k, vals := range resp.Headers {
			if k == "Content-Length" || k == "Transfer-Encoding" {
				continue
			}
			for _, v := range vals {
				w.Header().Add(k, v)
			}
		}
		w.Header().Set("X-GeoHost-Tunnel", subdomain)
		if resp.Status <= 0 {
			resp.Status = 200
		}
		w.WriteHeader(resp.Status)
		if resp.BodyB64 != "" {
			if decoded, err := base64.StdEncoding.DecodeString(resp.BodyB64); err == nil {
				_, _ = io.Copy(w, bytes.NewReader(decoded))
			}
		}
		return true
	case <-time.After(timeout):
		http.Error(w, "tunnel agent timed out", http.StatusGatewayTimeout)
		return true
	case <-r.Context().Done():
		return true
	}
}

// PollNext blocks up to 25s waiting for the next tunneled HTTP request for the CLI agent.
func (h *TunnelHub) PollNext(subdomain string, ownerID int64) (*TunnelRequest, bool) {
	h.mu.RLock()
	s, ok := h.sessions[subdomain]
	h.mu.RUnlock()
	if !ok || s.ownerID != ownerID {
		var created bool
		s, created = h.Register(subdomain, ownerID)
		if !created {
			return nil, false
		}
	}
	h.mu.Lock()
	s.lastSeen = time.Now()
	h.mu.Unlock()
	select {
	case req := <-s.reqCh:
		h.mu.Lock()
		s.lastSeen = time.Now()
		h.mu.Unlock()
		return &req, true
	case <-time.After(25 * time.Second):
		h.mu.Lock()
		s.lastSeen = time.Now()
		h.mu.Unlock()
		return nil, true
	}
}

// SubmitResponse delivers the local agent's HTTP response back to the waiting visitor.
func (h *TunnelHub) SubmitResponse(subdomain string, ownerID int64, body io.Reader) error {
	h.mu.Lock()
	s, ok := h.sessions[subdomain]
	if !ok || s.ownerID != ownerID {
		h.mu.Unlock()
		return fmt.Errorf("tunnel not found")
	}
	s.lastSeen = time.Now()
	h.mu.Unlock()
	var resp TunnelResponse
	if err := json.NewDecoder(io.LimitReader(body, 10<<20)).Decode(&resp); err != nil {
		return err
	}
	s.pendingMu.Lock()
	ch, exists := s.pending[resp.ID]
	s.pendingMu.Unlock()
	if exists {
		select {
		case ch <- resp:
		default:
		}
	}
	return nil
}
