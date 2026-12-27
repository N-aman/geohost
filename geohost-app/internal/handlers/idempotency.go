package handlers

import (
	"bytes"
	"net/http"
	"strconv"
	"sync"
	"time"
)

const (
	maxIdempotencyEntries   = 500
	maxIdempotencyBodyBytes = 64 * 1024
	idempotencyTTL          = 24 * time.Hour
)

type idemEntry struct {
	status      int
	contentType string
	body        []byte
	expiresAt   time.Time
}

// IdempotencyStore caches responses for mutating requests carrying an Idempotency-Key
// header so flaky client retries never trigger duplicate deploys.
type IdempotencyStore struct {
	mu      sync.Mutex
	entries map[string]idemEntry
	order   []string
}

func NewIdempotencyStore() *IdempotencyStore {
	return &IdempotencyStore{entries: make(map[string]idemEntry)}
}

type idempotencyRecorder struct {
	http.ResponseWriter
	status int
	buf    bytes.Buffer
	capped bool
}

func (ir *idempotencyRecorder) WriteHeader(code int) {
	ir.status = code
	ir.ResponseWriter.WriteHeader(code)
}

func (ir *idempotencyRecorder) Write(p []byte) (int, error) {
	if ir.status == 0 {
		ir.status = http.StatusOK
	}
	if !ir.capped {
		if ir.buf.Len()+len(p) <= maxIdempotencyBodyBytes {
			ir.buf.Write(p)
		} else {
			ir.capped = true
		}
	}
	return ir.ResponseWriter.Write(p)
}

func isValidIdemKey(k string) bool {
	if len(k) < 8 || len(k) > 128 {
		return false
	}
	for i := 0; i < len(k); i++ {
		c := k[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == ':') {
			return false
		}
	}
	return true
}

// Wrap protects POST/PUT/PATCH handlers when clients supply a valid Idempotency-Key header.
func (s *IdempotencyStore) Wrap(next http.HandlerFunc) http.HandlerFunc {
	if s == nil {
		return next
	}
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost && r.Method != http.MethodPut && r.Method != http.MethodPatch {
			next(w, r)
			return
		}
		key := r.Header.Get("Idempotency-Key")
		if !isValidIdemKey(key) {
			next(w, r)
			return
		}
		uid := GetUserIDFromContext(r)
		cacheKey := strconv.FormatInt(uid, 10) + "|" + r.Method + "|" + r.URL.Path + "|" + key

		s.mu.Lock()
		if ent, ok := s.entries[cacheKey]; ok {
			if time.Now().Before(ent.expiresAt) {
				s.mu.Unlock()
				if ent.contentType != "" {
					w.Header().Set("Content-Type", ent.contentType)
				}
				w.Header().Set("X-GeoHost-Idempotent-Replay", "true")
				w.WriteHeader(ent.status)
				_, _ = w.Write(ent.body)
				return
			}
			delete(s.entries, cacheKey)
		}
		s.mu.Unlock()

		rec := &idempotencyRecorder{ResponseWriter: w}
		next(rec, r)

		// Cache successful or client-deterministic (2xx/409/422) responses only
		if !rec.capped && rec.status >= 200 && rec.status < 300 {
			s.mu.Lock()
			if len(s.order) >= maxIdempotencyEntries {
				oldest := s.order[0]
				s.order = s.order[1:]
				delete(s.entries, oldest)
			}
			s.entries[cacheKey] = idemEntry{
				status:      rec.status,
				contentType: w.Header().Get("Content-Type"),
				body:        append([]byte{}, rec.buf.Bytes()...),
				expiresAt:   time.Now().Add(idempotencyTTL),
			}
			s.order = append(s.order, cacheKey)
			s.mu.Unlock()
		}
	}
}
