package edgeproxy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	maxCapturesPerProject = 60
	maxCaptureReqBody     = 64 * 1024
	maxCaptureRespBody    = 16 * 1024
)

var sensitiveHeaderNames = map[string]bool{
	"authorization":       true,
	"proxy-authorization": true,
	"cookie":              true,
	"set-cookie":          true,
	"x-api-key":           true,
	"x-auth-token":        true,
	"x-csrf-token":        true,
	"x-secret":            true,
	"stripe-signature":    true,
	"x-hub-signature-256": true,
}

var sensitiveFieldRE = regexp.MustCompile(`(?i)(password|passwd|secret|token|api[_-]?key|authorization|cookie|private[_-]?key|credit[_-]?card|card[_-]?number|cvv|ssn)`)

// CapturedRequest stores a secret-redacted production HTTP request & response
// strictly in bounded RAM so developers can inspect and replay real bugs.
type CapturedRequest struct {
	ID            int64             `json:"id"`
	ProjectID     int64             `json:"project_id"`
	Timestamp     time.Time         `json:"timestamp"`
	Method        string            `json:"method"`
	Path          string            `json:"path"`
	Query         string            `json:"query,omitempty"`
	Host          string            `json:"host"`
	Track         string            `json:"track"`
	ReqHeaders    map[string]string `json:"req_headers"`
	ReqBody       string            `json:"req_body,omitempty"`
	ReqTruncated  bool              `json:"req_truncated,omitempty"`
	ReqContentTyp string            `json:"req_content_type,omitempty"`
	Status        int               `json:"status"`
	LatencyMS     int64             `json:"latency_ms"`
	RespHeaders   map[string]string `json:"resp_headers"`
	RespBody      string            `json:"resp_body,omitempty"`
	RespTruncated bool              `json:"resp_truncated,omitempty"`
	RespBytes     int64             `json:"resp_bytes"`
}

// ReplayOverride allows editing a captured request before replaying it.
type ReplayOverride struct {
	Target  string            `json:"target"` // "stable" | "canary" | "tunnel"
	Method  string            `json:"method,omitempty"`
	Path    string            `json:"path,omitempty"`
	Query   string            `json:"query,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    *string           `json:"body,omitempty"`
}

// ReplayResult contains the live replay outcome alongside a diff vs original.
type ReplayResult struct {
	Target            string            `json:"target"`
	TargetDetail      string            `json:"target_detail"`
	OriginalStatus    int               `json:"original_status"`
	ReplayStatus      int               `json:"replay_status"`
	StatusChanged     bool              `json:"status_changed"`
	OriginalLatencyMS int64             `json:"original_latency_ms"`
	ReplayLatencyMS   int64             `json:"replay_latency_ms"`
	LatencyDeltaMS    int64             `json:"latency_delta_ms"`
	BodyIdentical     bool              `json:"body_identical"`
	OriginalBody      string            `json:"original_body"`
	ReplayBody        string            `json:"replay_body"`
	ReplayHeaders     map[string]string `json:"replay_headers"`
	ReplayedAt        time.Time         `json:"replayed_at"`
}

// CaptureStore manages per-project opt-in HTTP capture rings with zero disk writes.
type CaptureStore struct {
	mu      sync.RWMutex
	enabled map[int64]bool
	rings   map[int64][]CapturedRequest
	nextID  atomic.Int64
}

func NewCaptureStore() *CaptureStore {
	return &CaptureStore{
		enabled: make(map[int64]bool),
		rings:   make(map[int64][]CapturedRequest),
	}
}

func (cs *CaptureStore) SetEnabled(projectID int64, on bool) {
	if cs == nil || projectID <= 0 {
		return
	}
	cs.mu.Lock()
	cs.enabled[projectID] = on
	cs.mu.Unlock()
}

func (cs *CaptureStore) IsEnabled(projectID int64) bool {
	if cs == nil || projectID <= 0 {
		return false
	}
	cs.mu.RLock()
	on := cs.enabled[projectID]
	cs.mu.RUnlock()
	return on
}

func (cs *CaptureStore) Record(rec CapturedRequest) CapturedRequest {
	if cs == nil || rec.ProjectID <= 0 {
		return rec
	}
	rec.ID = cs.nextID.Add(1)
	if rec.Timestamp.IsZero() {
		rec.Timestamp = time.Now().UTC()
	}
	rec.Query = redactQuery(rec.Query)
	rec.ReqHeaders = redactHeadersMap(rec.ReqHeaders)
	rec.RespHeaders = redactHeadersMap(rec.RespHeaders)
	if len(rec.ReqBody) > maxCaptureReqBody {
		rec.ReqBody = rec.ReqBody[:maxCaptureReqBody]
		rec.ReqTruncated = true
	}
	if len(rec.RespBody) > maxCaptureRespBody {
		rec.RespBody = rec.RespBody[:maxCaptureRespBody]
		rec.RespTruncated = true
	}
	rec.ReqBody = redactBodyIfJSON(rec.ReqBody, rec.ReqContentTyp)
	rec.RespBody = redactBodyIfJSON(rec.RespBody, rec.RespHeaders["content-type"])

	cs.mu.Lock()
	list := append(cs.rings[rec.ProjectID], rec)
	if len(list) > maxCapturesPerProject {
		list = append([]CapturedRequest(nil), list[len(list)-maxCapturesPerProject:]...)
	}
	cs.rings[rec.ProjectID] = list
	cs.mu.Unlock()
	return rec
}

func (cs *CaptureStore) List(projectID int64) []CapturedRequest {
	if cs == nil {
		return []CapturedRequest{}
	}
	cs.mu.RLock()
	src := cs.rings[projectID]
	out := make([]CapturedRequest, 0, len(src))
	for i := len(src) - 1; i >= 0; i-- {
		out = append(out, src[i])
	}
	cs.mu.RUnlock()
	return out
}

func (cs *CaptureStore) Get(projectID, captureID int64) (CapturedRequest, bool) {
	if cs == nil {
		return CapturedRequest{}, false
	}
	cs.mu.RLock()
	defer cs.mu.RUnlock()
	for _, r := range cs.rings[projectID] {
		if r.ID == captureID {
			return r, true
		}
	}
	return CapturedRequest{}, false
}

func (cs *CaptureStore) Clear(projectID int64) {
	if cs == nil {
		return
	}
	cs.mu.Lock()
	delete(cs.rings, projectID)
	cs.mu.Unlock()
}

// CaptureHTTPHeaders flattens and redacts an http.Header map.
func CaptureHTTPHeaders(h http.Header) map[string]string {
	out := make(map[string]string, len(h))
	for k, vals := range h {
		lk := strings.ToLower(k)
		if sensitiveHeaderNames[lk] {
			out[lk] = "[REDACTED]"
		} else {
			out[lk] = strings.Join(vals, ", ")
		}
	}
	return out
}

func redactHeadersMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return map[string]string{}
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		lk := strings.ToLower(k)
		if sensitiveHeaderNames[lk] {
			out[lk] = "[REDACTED]"
		} else {
			out[lk] = v
		}
	}
	return out
}

func redactQuery(raw string) string {
	if raw == "" {
		return ""
	}
	vals, err := url.ParseQuery(raw)
	if err != nil {
		return raw
	}
	for k := range vals {
		if sensitiveFieldRE.MatchString(k) {
			vals.Set(k, "[REDACTED]")
		}
	}
	return vals.Encode()
}

func redactBodyIfJSON(body, contentType string) string {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return ""
	}
	lc := strings.ToLower(contentType)
	// Redact sensitive fields in application/x-www-form-urlencoded bodies (e.g., login forms)
	if strings.Contains(lc, "x-www-form-urlencoded") {
		return redactQuery(trimmed)
	}
	if !strings.Contains(lc, "json") &&
		!strings.HasPrefix(trimmed, "{") && !strings.HasPrefix(trimmed, "[") {
		return body
	}
	var obj any
	if err := json.Unmarshal([]byte(trimmed), &obj); err != nil {
		// Truncated/invalid JSON may still contain secrets — fail safe by redacting key=value/key:value pairs
		return redactSensitiveInline(body)
	}
	redactJSONWalk(obj)
	b, err := json.Marshal(obj)
	if err != nil {
		return body
	}
	return string(b)
}

func redactSensitiveInline(s string) string {
	if !sensitiveFieldRE.MatchString(s) {
		return s
	}
	return "[REDACTED_SENSITIVE_BODY]"
}

func redactJSONWalk(v any) {
	switch cur := v.(type) {
	case map[string]any:
		for k, val := range cur {
			if sensitiveFieldRE.MatchString(k) {
				cur[k] = "[REDACTED]"
			} else {
				redactJSONWalk(val)
			}
		}
	case []any:
		for _, item := range cur {
			redactJSONWalk(item)
		}
	}
}

type bufferedRespWriter struct {
	hdr    http.Header
	body   bytes.Buffer
	status int
}

func newBufferedRespWriter() *bufferedRespWriter {
	return &bufferedRespWriter{hdr: make(http.Header)}
}

func (b *bufferedRespWriter) Header() http.Header { return b.hdr }
func (b *bufferedRespWriter) WriteHeader(code int) {
	b.status = code
}
func (b *bufferedRespWriter) Write(p []byte) (int, error) {
	if b.status == 0 {
		b.status = http.StatusOK
	}
	if b.body.Len() < maxCaptureRespBody {
		rem := maxCaptureRespBody - b.body.Len()
		if len(p) > rem {
			b.body.Write(p[:rem])
		} else {
			b.body.Write(p)
		}
	}
	return len(p), nil
}

// ReplayCapture re-executes a captured request against the chosen live target
// ("stable", "canary", or active CLI "tunnel") and returns a live side-by-side diff.
func ReplayCapture(
	ctx context.Context,
	orig CapturedRequest,
	ov ReplayOverride,
	stablePort int,
	canaryPort int,
	tunnelForward func(w http.ResponseWriter, r *http.Request) bool,
) (ReplayResult, error) {
	target := strings.ToLower(strings.TrimSpace(ov.Target))
	if target == "" {
		target = "stable"
	}
	method := strings.ToUpper(strings.TrimSpace(ov.Method))
	if method == "" {
		method = orig.Method
	}
	path := strings.TrimSpace(ov.Path)
	if path == "" {
		path = orig.Path
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	query := ov.Query
	if query == "" {
		query = orig.Query
	}
	bodyStr := orig.ReqBody
	if ov.Body != nil {
		bodyStr = *ov.Body
	}

	reqHeaders := make(http.Header)
	for k, v := range orig.ReqHeaders {
		if strings.EqualFold(k, "host") || strings.EqualFold(k, "content-length") || v == "[REDACTED]" {
			continue
		}
		reqHeaders.Set(k, v)
	}
	for k, v := range ov.Headers {
		if strings.TrimSpace(k) != "" {
			reqHeaders.Set(k, v)
		}
	}
	reqHeaders.Set("X-GeoHost-Replay", "1")

	res := ReplayResult{
		Target:            target,
		OriginalStatus:    orig.Status,
		OriginalLatencyMS: orig.LatencyMS,
		OriginalBody:      orig.RespBody,
		ReplayedAt:        time.Now().UTC(),
	}

	start := time.Now()
	if target == "tunnel" {
		if tunnelForward == nil {
			return res, fmt.Errorf("no active GeoHost CLI tunnel for this project")
		}
		targetURL := path
		if query != "" {
			targetURL += "?" + query
		}
		req, err := http.NewRequestWithContext(ctx, method, "http://"+orig.Host+targetURL, strings.NewReader(bodyStr))
		if err != nil {
			return res, err
		}
		req.Header = reqHeaders
		bw := newBufferedRespWriter()
		if !tunnelForward(bw, req) {
			return res, fmt.Errorf("CLI tunnel disconnected or timed out")
		}
		res.TargetDetail = "CLI local tunnel (" + orig.Host + ")"
		res.ReplayStatus = bw.status
		if res.ReplayStatus == 0 {
			res.ReplayStatus = http.StatusOK
		}
		res.ReplayBody = bw.body.String()
		res.ReplayHeaders = CaptureHTTPHeaders(bw.hdr)
	} else {
		port := stablePort
		if target == "canary" {
			if canaryPort <= 0 {
				return res, fmt.Errorf("no active canary container running")
			}
			port = canaryPort
		}
		if port <= 0 {
			return res, fmt.Errorf("target %s container is not running", target)
		}
		u := fmt.Sprintf("http://127.0.0.1:%d%s", port, path)
		if query != "" {
			u += "?" + query
		}
		req, err := http.NewRequestWithContext(ctx, method, u, strings.NewReader(bodyStr))
		if err != nil {
			return res, err
		}
		req.Host = orig.Host
		req.Header = reqHeaders
		client := &http.Client{Timeout: 15 * time.Second}
		resp, err := client.Do(req)
		if err != nil {
			return res, fmt.Errorf("upstream %s replay failed: %w", target, err)
		}
		defer resp.Body.Close()
		rb, _ := io.ReadAll(io.LimitReader(resp.Body, maxCaptureRespBody))
		res.TargetDetail = fmt.Sprintf("127.0.0.1:%d (%s)", port, target)
		res.ReplayStatus = resp.StatusCode
		res.ReplayBody = redactBodyIfJSON(string(rb), resp.Header.Get("Content-Type"))
		res.ReplayHeaders = CaptureHTTPHeaders(resp.Header)
	}

	res.ReplayLatencyMS = time.Since(start).Milliseconds()
	res.StatusChanged = res.ReplayStatus != res.OriginalStatus
	res.LatencyDeltaMS = res.ReplayLatencyMS - res.OriginalLatencyMS
	res.BodyIdentical = res.ReplayBody == res.OriginalBody
	return res, nil
}
