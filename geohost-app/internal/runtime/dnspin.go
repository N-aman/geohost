package runtime

import (
	"context"
	"net"
	"strings"
	"sync"
	"time"
)

// EgressAuditEvent records a denied or rebinding-blocked outbound attempt.
type EgressAuditEvent struct {
	Timestamp time.Time `json:"timestamp"`
	Domain    string    `json:"domain"`
	Action    string    `json:"action"` // "allow" or "deny"
	Reason    string    `json:"reason"`
	PinnedIPs []string  `json:"pinned_ips,omitempty"`
}

// PinnedEntry stores TTL-bounded resolved IPs for an allowlisted domain.
type PinnedEntry struct {
	Domain    string    `json:"domain"`
	IPs       []string  `json:"ips"`
	ExpiresAt time.Time `json:"expires_at"`
}

// DNSPinReport summarizes a project's live pinned DNS allowlist and recent denials.
type DNSPinReport struct {
	Mode          string             `json:"mode"`
	Allowlist     []string           `json:"allowlist"`
	PinnedEntries []PinnedEntry      `json:"pinned_entries"`
	RecentEvents  []EgressAuditEvent `json:"recent_events"`
}

const (
	maxEgressEventsPerProject = 100
	defaultPinTTL             = 60 * time.Second
)

// DNSPinGuard enforces zero-trust outbound domain allowlisting with DNS-rebinding
// protection (blocking RFC1918, loopback, link-local/IMDS, multicast, and raw IPs).
type DNSPinGuard struct {
	mu       sync.RWMutex
	pins     map[int64]map[string]PinnedEntry
	events   map[int64][]EgressAuditEvent
	resolver func(ctx context.Context, host string) ([]net.IP, error)
}

func NewDNSPinGuard() *DNSPinGuard {
	return &DNSPinGuard{
		pins:   make(map[int64]map[string]PinnedEntry),
		events: make(map[int64][]EgressAuditEvent),
		resolver: func(ctx context.Context, host string) ([]net.IP, error) {
			return net.DefaultResolver.LookupIP(ctx, "ip4", host)
		},
	}
}

// IsForbiddenRebindIP rejects any non-public IP to stop DNS-rebinding and IMDS theft.
func IsForbiddenRebindIP(ip net.IP) (bool, string) {
	if ip == nil {
		return true, "nil IP"
	}
	if ip.IsLoopback() {
		return true, "loopback address blocked"
	}
	if ip.IsPrivate() {
		return true, "RFC1918 private network blocked"
	}
	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return true, "link-local/IMDS address blocked"
	}
	if ip.IsUnspecified() {
		return true, "unspecified address blocked"
	}
	if ip.IsMulticast() {
		return true, "multicast address blocked"
	}
	if ip4 := ip.To4(); ip4 != nil {
		// Explicit OCI/AWS/GCP metadata guard (169.254.169.254)
		if ip4[0] == 169 && ip4[1] == 254 {
			return true, "cloud metadata IMDS address blocked"
		}
		// Carrier-grade NAT 100.64.0.0/10
		if ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
			return true, "CGNAT internal range blocked"
		}
	}
	return false, ""
}

// DomainMatchesAllowlist supports exact hosts ("api.stripe.com") and single-level/suffix wildcards ("*.googleapis.com").
func DomainMatchesAllowlist(host string, allowlist []string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if h == "" {
		return false
	}
	for _, raw := range allowlist {
		pat := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "."))
		if pat == "" {
			continue
		}
		if pat == "*" || pat == h {
			return true
		}
		if strings.HasPrefix(pat, "*.") {
			suffix := pat[1:] // ".googleapis.com"
			if strings.HasSuffix(h, suffix) && len(h) > len(suffix) {
				return true
			}
		}
	}
	return false
}

// CheckAndPin evaluates a destination domain/IP against a project's egress policy,
// resolves public IPs with rebinding protection, pins them with TTL, and records telemetry.
func (g *DNSPinGuard) CheckAndPin(ctx context.Context, projectID int64, mode string, allowlist []string, target string) EgressAuditEvent {
	now := time.Now().UTC()
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(target), "."))
	if mode == "" {
		mode = "open"
	}
	ev := EgressAuditEvent{Timestamp: now, Domain: host}

	if host == "" {
		ev.Action = "deny"
		ev.Reason = "empty destination"
		g.record(projectID, ev)
		return ev
	}

	// Always block raw literal IP exfiltration in allowlist/deny_all modes AND always block forbidden/IMDS IPs in all modes
	if ip := net.ParseIP(host); ip != nil {
		if bad, why := IsForbiddenRebindIP(ip); bad {
			ev.Action = "deny"
			ev.Reason = "raw IP rejected: " + why
			g.record(projectID, ev)
			return ev
		}
		if mode != "open" {
			ev.Action = "deny"
			ev.Reason = "raw IP egress blocked under zero-trust DNS-pinning mode"
			g.record(projectID, ev)
			return ev
		}
		ev.Action = "allow"
		ev.Reason = "public raw IP permitted in open mode"
		ev.PinnedIPs = []string{ip.String()}
		g.record(projectID, ev)
		return ev
	}

	if mode == "deny_all" {
		ev.Action = "deny"
		ev.Reason = "project egress policy is deny_all"
		g.record(projectID, ev)
		return ev
	}

	if mode == "allowlist" && !DomainMatchesAllowlist(host, allowlist) {
		ev.Action = "deny"
		ev.Reason = "domain not in project egress allowlist"
		g.record(projectID, ev)
		return ev
	}

	rctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	ips, err := g.resolver(rctx, host)
	if err != nil || len(ips) == 0 {
		ev.Action = "deny"
		ev.Reason = "DNS resolution failed"
		if err != nil {
			ev.Reason += ": " + err.Error()
		}
		g.record(projectID, ev)
		return ev
	}

	safeIPs := make([]string, 0, len(ips))
	for _, ip := range ips {
		if bad, why := IsForbiddenRebindIP(ip); bad {
			ev.Action = "deny"
			ev.Reason = "DNS rebinding blocked (" + ip.String() + "): " + why
			g.record(projectID, ev)
			return ev
		}
		safeIPs = append(safeIPs, ip.String())
	}

	ev.Action = "allow"
	ev.Reason = "pinned verified public IP(s)"
	ev.PinnedIPs = safeIPs

	g.mu.Lock()
	if g.pins[projectID] == nil {
		g.pins[projectID] = make(map[string]PinnedEntry)
	}
	g.pins[projectID][host] = PinnedEntry{
		Domain:    host,
		IPs:       safeIPs,
		ExpiresAt: now.Add(defaultPinTTL),
	}
	g.mu.Unlock()
	g.record(projectID, ev)
	return ev
}

func (g *DNSPinGuard) record(projectID int64, ev EgressAuditEvent) {
	if projectID <= 0 {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	list := append(g.events[projectID], ev)
	if len(list) > maxEgressEventsPerProject {
		list = list[len(list)-maxEgressEventsPerProject:]
	}
	g.events[projectID] = list
}

func (g *DNSPinGuard) Report(projectID int64, mode string, allowlist []string) DNSPinReport {
	now := time.Now().UTC()
	rep := DNSPinReport{
		Mode:          mode,
		Allowlist:     allowlist,
		PinnedEntries: []PinnedEntry{},
		RecentEvents:  []EgressAuditEvent{},
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	for _, entry := range g.pins[projectID] {
		if entry.ExpiresAt.After(now) {
			rep.PinnedEntries = append(rep.PinnedEntries, entry)
		}
	}
	evs := g.events[projectID]
	for i := len(evs) - 1; i >= 0 && len(rep.RecentEvents) < 25; i-- {
		rep.RecentEvents = append(rep.RecentEvents, evs[i])
	}
	return rep
}
