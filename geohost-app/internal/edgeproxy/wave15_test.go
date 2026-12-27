package edgeproxy

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestCanaryMirrorQueueFullAndInvalidJob(t *testing.T) {
	cc := NewCanaryController()
	tu, _ := url.Parse("http://127.0.0.1:1")
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	dropped := false
	for i := 0; i < 200; i++ {
		if !cc.MaybeMirror(1, tu, "h.geohost.site", req) {
			dropped = true
			break
		}
	}
	if !dropped {
		t.Fatal("expected shadow queue backpressure drop")
	}
	// Already-shadowed request must never re-mirror
	req2 := httptest.NewRequest(http.MethodGet, "/test", nil)
	req2.Header.Set("X-GeoHost-Shadow", "1")
	if cc.MaybeMirror(1, tu, "h.geohost.site", req2) {
		t.Fatal("shadowed request must not be mirrored")
	}
}
