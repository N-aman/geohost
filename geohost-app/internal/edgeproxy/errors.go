package edgeproxy

import (
	"net/url"
	"strings"
	"sync"
	"time"
)

const maxErrorsPerProject = 50

// ErrorEvent stores anonymized metadata for a 4xx/5xx proxied request.
// Query secrets, cookies, and Authorization headers are never retained.
type ErrorEvent struct {
	Timestamp time.Time `json:"timestamp"`
	Method    string    `json:"method"`
	Path      string    `json:"path"`
	Status    int       `json:"status"`
	LatencyMS int64     `json:"latency_ms"`
	Bytes     int64     `json:"bytes"`
	Track     string    `json:"track"`
	UserAgent string    `json:"user_agent,omitempty"`
}

// ErrorRing stores recent error events per project in bounded memory.
type ErrorRing struct {
	mu      sync.RWMutex
	buckets map[int64][]ErrorEvent
}

func NewErrorRing() *ErrorRing {
	return &ErrorRing{buckets: make(map[int64][]ErrorEvent)}
}

var sensitiveQueryParams = map[string]bool{
	"token": true, "access_token": true, "api_key": true, "apikey": true,
	"key": true, "secret": true, "password": true, "code": true, "sig": true,
	"signature": true, "auth": true, "authorization": true,
}

func sanitizeRequestPath(rawURL *url.URL) string {
	if rawURL == nil {
		return "/"
	}
	path := rawURL.Path
	if path == "" {
		path = "/"
	}
	if rawURL.RawQuery == "" {
		return path
	}
	q := rawURL.Query()
	for k := range q {
		low := strings.ToLower(k)
		if sensitiveQueryParams[low] || strings.Contains(low, "token") || strings.Contains(low, "secret") || strings.Contains(low, "key") {
			q.Set(k, "REDACTED")
		}
	}
	encoded := q.Encode()
	if len(encoded) > 180 {
		encoded = encoded[:180] + "..."
	}
	return path + "?" + encoded
}

func (er *ErrorRing) Record(projectID int64, ev ErrorEvent) {
	if er == nil || projectID <= 0 || ev.Status < 400 {
		return
	}
	if len(ev.UserAgent) > 120 {
		ev.UserAgent = ev.UserAgent[:120]
	}
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}

	er.mu.Lock()
	defer er.mu.Unlock()
	list := er.buckets[projectID]
	list = append(list, ev)
	if len(list) > maxErrorsPerProject {
		list = list[len(list)-maxErrorsPerProject:]
	}
	er.buckets[projectID] = list
}

// List returns newest-first error events for a project.
func (er *ErrorRing) List(projectID int64) []ErrorEvent {
	if er == nil {
		return []ErrorEvent{}
	}
	er.mu.RLock()
	defer er.mu.RUnlock()
	src := er.buckets[projectID]
	if len(src) == 0 {
		return []ErrorEvent{}
	}
	out := make([]ErrorEvent, len(src))
	for i := range src {
		out[i] = src[len(src)-1-i]
	}
	return out
}

func (er *ErrorRing) Clear(projectID int64) {
	if er == nil {
		return
	}
	er.mu.Lock()
	delete(er.buckets, projectID)
	er.mu.Unlock()
}
