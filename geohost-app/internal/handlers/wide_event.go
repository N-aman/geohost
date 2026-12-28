package handlers

import (
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

type wideEventWriter struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (w *wideEventWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *wideEventWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(p)
	w.bytes += n
	return n, err
}

func (w *wideEventWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// WideEventMiddleware attaches X-Request-Id and W3C trace_id correlation and emits
// one canonical structured JSON log line per completed request.
func WideEventMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		reqID := strings.TrimSpace(r.Header.Get("X-Request-Id"))
		if reqID == "" {
			var b [8]byte
			_, _ = rand.Read(b[:])
			reqID = "req_" + hex.EncodeToString(b[:])
			r.Header.Set("X-Request-Id", reqID)
		}
		traceID := extractTraceID(r.Header.Get("traceparent"))
		if traceID == "" {
			var b [16]byte
			_, _ = rand.Read(b[:])
			traceID = hex.EncodeToString(b[:])
		}
		w.Header().Set("X-Request-Id", reqID)

		ww := &wideEventWriter{ResponseWriter: w}
		next.ServeHTTP(ww, r)
		if ww.status == 0 {
			ww.status = http.StatusOK
		}
		durMs := float64(time.Since(start).Microseconds()) / 1000.0
		lvl := slog.LevelInfo
		if ww.status >= 500 {
			lvl = slog.LevelError
		} else if ww.status >= 400 {
			lvl = slog.LevelWarn
		}
		slog.Log(r.Context(), lvl, "http_request",
			slog.String("request_id", reqID),
			slog.String("trace_id", traceID),
			slog.String("method", r.Method),
			slog.String("path", r.URL.Path),
			slog.Int("status", ww.status),
			slog.Int("bytes", ww.bytes),
			slog.Float64("duration_ms", durMs),
		)
	})
}

func extractTraceID(tp string) string {
	// W3C traceparent: 00-<32-hex trace_id>-<16-hex span_id>-<flags>
	parts := strings.Split(strings.TrimSpace(tp), "-")
	if len(parts) == 4 && len(parts[1]) == 32 {
		return parts[1]
	}
	return ""
}
