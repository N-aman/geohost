package runtime

import (
	"context"
	"fmt"
	"net"
	"os/exec"
	"strings"
	"time"

	"geohost/internal/cmdutil"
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

	// Filter out loopback, link-local, IMDS, and private RFC1918 targets via DNSPin guard
	safeIPs := make([]string, 0, len(resolvedIPs))
	for _, s := range resolvedIPs {
		if ip := net.ParseIP(s); ip != nil {
			if blocked, _ := IsForbiddenRebindIP(ip); !blocked {
				safeIPs = append(safeIPs, s)
			}
		}
	}
	resolvedIPs = safeIPs

	// Remove previous rules matching this container comment without shell interpolation
	comment := fmt.Sprintf("geohost-egress-%s", containerID)
	if out, err := exec.CommandContext(ctx, "sudo", "-n", "iptables", "-S", "DOCKER-USER").Output(); err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			if !strings.Contains(line, comment) || !strings.HasPrefix(line, "-A ") {
				continue
			}
			delArgs := append([]string{"-n", "iptables", "-D"}, strings.Fields(strings.TrimPrefix(line, "-A "))...)
			_ = exec.CommandContext(ctx, "sudo", delArgs...).Run()
		}
	}

	if mode == "open" || mode == "" {
		return resolvedIPs, nil
	}

	// SECURITY: Insert rules at position 1 in reverse evaluation order so every rule sits
	// BEFORE Docker's trailing `-j RETURN` in DOCKER-USER (previous `-A` appended after RETURN
	// and silently failed open!).
	insertRule := func(args ...string) error {
		cmdArgs := append([]string{"-n", "iptables", "-I", "DOCKER-USER", "1"}, args...)
		_, err := cmdutil.RunCaptured(ctx, "sudo", cmdArgs...)
		return err
	}
	// Evaluated last: deterministic DROP
	if err := insertRule("-s", containerIP, "-m", "comment", "--comment", comment, "-j", "DROP"); err != nil {
		return resolvedIPs, fmt.Errorf("applying egress DROP rule failed: %w", err)
	}
	// Evaluated before DROP: allowlisted destination IPs
	if mode == "allowlist" {
		for _, targetIP := range resolvedIPs {
			if err := insertRule("-s", containerIP, "-d", targetIP, "-m", "comment", "--comment", comment, "-j", "RETURN"); err != nil {
				return resolvedIPs, fmt.Errorf("applying egress allowlist rule failed: %w", err)
			}
		}
	}
	// Evaluated before allowlist/DROP: DNS (UDP/TCP 53) & established replies
	_ = insertRule("-s", containerIP, "-p", "tcp", "--dport", "53", "-m", "comment", "--comment", comment, "-j", "RETURN")
	_ = insertRule("-s", containerIP, "-p", "udp", "--dport", "53", "-m", "comment", "--comment", comment, "-j", "RETURN")
	if err := insertRule("-s", containerIP, "-m", "conntrack", "--ctstate", "ESTABLISHED,RELATED", "-m", "comment", "--comment", comment, "-j", "RETURN"); err != nil {
		return resolvedIPs, fmt.Errorf("applying egress conntrack rule failed: %w", err)
	}
	// Best-effort mirrored IPv6 cleanup/drop so containers cannot bypass IPv4 egress blocks over IPv6
	if out6, err := exec.CommandContext(ctx, "sudo", "-n", "ip6tables", "-S", "DOCKER-USER").Output(); err == nil {
		for _, line := range strings.Split(string(out6), "\n") {
			if strings.Contains(line, comment) && strings.HasPrefix(line, "-A ") {
				delArgs := append([]string{"-n", "ip6tables", "-D"}, strings.Fields(strings.TrimPrefix(line, "-A "))...)
				_ = exec.CommandContext(ctx, "sudo", delArgs...).Run()
			}
		}
		_ = exec.CommandContext(ctx, "sudo", "-n", "ip6tables", "-I", "DOCKER-USER", "1", "-m", "comment", "--comment", comment, "-j", "DROP").Run()
	}
	return resolvedIPs, nil
}
