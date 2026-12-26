package runtime

import (
	"context"
	"fmt"
	"net"
	"os/exec"
	"strings"
	"time"
)

// ApplyEgressPolicy enforces per-container outbound network restrictions via
// Linux iptables DOCKER-USER chain rules keyed by the container's IPv4 address.
// Modes:
//   - "open"      : default (IMDS 169.254.169.254 remains blocked globally)
//   - "deny_all"  : blocks all outbound internet traffic from this container
//   - "allowlist" : allows DNS (:53), established replies, and only IPs resolved from allowedDomains
func (m *Manager) ApplyEgressPolicy(ctx context.Context, containerID, mode string, allowedDomains []string) ([]string, error) {
	if !m.caps.DockerAvailable || containerID == "" {
		return nil, fmt.Errorf("container runtime unavailable")
	}
	// First retrieve container IPv4 inside its Docker network(s)
	out, err := exec.CommandContext(ctx, "docker", "inspect", "--format", "{{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}}", containerID).Output()
	if err != nil {
		return nil, fmt.Errorf("inspecting container IP: %w", err)
	}
	ips := strings.Fields(strings.TrimSpace(string(out)))
	if len(ips) == 0 {
		return nil, fmt.Errorf("container has no assigned IPv4 address")
	}
	containerIP := ips[0]

	// Resolve allowlisted domains to IPv4 targets
	var resolvedIPs []string
	seen := map[string]bool{}
	for _, entry := range allowedDomains {
		clean := strings.TrimSpace(strings.ToLower(entry))
		if clean == "" {
			continue
		}
		if ip := net.ParseIP(clean); ip != nil && ip.To4() != nil {
			s := ip.String()
			if !seen[s] {
				seen[s] = true
				resolvedIPs = append(resolvedIPs, s)
			}
			continue
		}
		rctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		addrs, err := net.DefaultResolver.LookupIPAddr(rctx, clean)
		cancel()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if a.IP.To4() != nil {
				s := a.IP.String()
				if !seen[s] {
					seen[s] = true
					resolvedIPs = append(resolvedIPs, s)
				}
			}
		}
	}

	// Best-effort iptables chain update (requires CAP_NET_ADMIN / sudo -n on host)
	comment := fmt.Sprintf("geohost-egress-%s", containerID)
	cleanupCmd := fmt.Sprintf(
		"sudo -n sh -c 'iptables -S DOCKER-USER | grep %q | sed \"s/^-A /-D /\" | while read r; do iptables $r 2>/dev/null || true; done'",
		comment,
	)
	_ = exec.CommandContext(ctx, "sh", "-c", cleanupCmd).Run()

	if mode == "open" || mode == "" {
		return resolvedIPs, nil
	}

	var rules []string
	// Always permit established/related replies and DNS lookups
	rules = append(rules, fmt.Sprintf("iptables -I DOCKER-USER -s %s -m conntrack --ctstate ESTABLISHED,RELATED -m comment --comment %s -j RETURN", containerIP, comment))
	rules = append(rules, fmt.Sprintf("iptables -A DOCKER-USER -s %s -p udp --dport 53 -m comment --comment %s -j RETURN", containerIP, comment))
	rules = append(rules, fmt.Sprintf("iptables -A DOCKER-USER -s %s -p tcp --dport 53 -m comment --comment %s -j RETURN", containerIP, comment))

	if mode == "allowlist" {
		for _, targetIP := range resolvedIPs {
			rules = append(rules, fmt.Sprintf("iptables -A DOCKER-USER -s %s -d %s -m comment --comment %s -j RETURN", containerIP, targetIP, comment))
		}
	}
	// Final deterministic drop rule
	rules = append(rules, fmt.Sprintf("iptables -A DOCKER-USER -s %s -m comment --comment %s -j DROP", containerIP, comment))

	script := strings.Join(rules, " && ")
	if err := exec.CommandContext(ctx, "sudo", "-n", "sh", "-c", script).Run(); err != nil {
		return resolvedIPs, fmt.Errorf("applying egress iptables rules failed (ensure passwordless sudo iptables for ubuntu): %w", err)
	}
	return resolvedIPs, nil
}
