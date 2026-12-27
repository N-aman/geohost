package edgeproxy

import (
	"bytes"
	"fmt"
	"strings"
	"sync"
)

// BeaconTag builds the exact lightweight, cookieless first-party script tag.
func BeaconTag(subdomain string) string {
	return fmt.Sprintf(`<script defer src="https://geohost.site/beacon.js" data-project="%s"></script>`, subdomain)
}

// InjectBeaconHTML idempotently injects GeoHost's cookieless behavioral beacon
// before </head> (or </body>) inside HTML responses. Leaves non-HTML untouched.
func InjectBeaconHTML(body []byte, subdomain string) ([]byte, bool) {
	if len(body) == 0 || subdomain == "" {
		return body, false
	}
	// Already injected (manually or automatically)
	if bytes.Contains(body, []byte("geohost.site/beacon.js")) {
		return body, false
	}
	tag := []byte(BeaconTag(subdomain))
	low := strings.ToLower(string(body))
	if idx := strings.Index(low, "</head>"); idx >= 0 {
		var out bytes.Buffer
		out.Grow(len(body) + len(tag) + 1)
		out.Write(body[:idx])
		out.Write(tag)
		out.Write(body[idx:])
		return out.Bytes(), true
	}
	if idx := strings.Index(low, "</body>"); idx >= 0 {
		var out bytes.Buffer
		out.Grow(len(body) + len(tag) + 1)
		out.Write(body[:idx])
		out.Write(tag)
		out.Write(body[idx:])
		return out.Bytes(), true
	}
	return body, false
}

// RemoveBeaconHTML cleanly strips an auto-injected GeoHost beacon tag from static HTML.
func RemoveBeaconHTML(body []byte, subdomain string) ([]byte, bool) {
	tag := []byte(BeaconTag(subdomain))
	if !bytes.Contains(body, tag) {
		return body, false
	}
	return bytes.ReplaceAll(body, tag, nil), true
}

// AutoBeaconStore keeps the fast O(1) in-RAM toggle map for zero-overhead proxy checks.
type AutoBeaconStore struct {
	mu      sync.RWMutex
	enabled map[int64]bool
}

func NewAutoBeaconStore() *AutoBeaconStore {
	return &AutoBeaconStore{enabled: make(map[int64]bool)}
}

func (s *AutoBeaconStore) SetEnabled(projectID int64, on bool) {
	if s == nil || projectID <= 0 {
		return
	}
	s.mu.Lock()
	s.enabled[projectID] = on
	s.mu.Unlock()
}

func (s *AutoBeaconStore) IsEnabled(projectID int64) bool {
	if s == nil || projectID <= 0 {
		return false
	}
	s.mu.RLock()
	on := s.enabled[projectID]
	s.mu.RUnlock()
	return on
}
