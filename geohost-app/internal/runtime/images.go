package runtime

import (
	"context"
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"

	"geohost/internal/cmdutil"
)

// SelectImagesToPrune chooses older geohost/app-<id>:<deployID> tags to remove
// while always keeping protected tags (active, canary) and the newest keepCount tags.
func SelectImagesToPrune(tags []string, keepCount int, protected map[string]bool) []string {
	if keepCount < 1 {
		keepCount = 3
	}
	type tagged struct {
		tag string
		num int64
	}
	parsed := make([]tagged, 0, len(tags))
	for _, t := range tags {
		t = strings.TrimSpace(t)
		if t == "" || protected[t] {
			continue
		}
		var num int64
		if idx := strings.LastIndex(t, ":"); idx > 0 {
			num, _ = strconv.ParseInt(t[idx+1:], 10, 64)
		}
		parsed = append(parsed, tagged{tag: t, num: num})
	}
	sort.Slice(parsed, func(i, j int) bool {
		if parsed[i].num != parsed[j].num {
			return parsed[i].num > parsed[j].num // newest first
		}
		return parsed[i].tag > parsed[j].tag
	})
	if len(parsed) <= keepCount {
		return nil
	}
	prune := make([]string, 0, len(parsed)-keepCount)
	for _, item := range parsed[keepCount:] {
		prune = append(prune, item.tag)
	}
	return prune
}

// PruneProjectImages removes superseded release images for a project, keeping
// the newest keepCount plus any explicitly protected image tags (active/canary).
func (m *Manager) PruneProjectImages(ctx context.Context, projectID int64, keepCount int, protectedTags ...string) ([]string, error) {
	if !m.caps.DockerAvailable {
		return nil, nil
	}
	repo := fmt.Sprintf("geohost/app-%d", projectID)
	out, err := exec.CommandContext(ctx, "docker", "images", repo, "--format", "{{.Repository}}:{{.Tag}}").Output()
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	protected := make(map[string]bool, len(protectedTags))
	for _, pt := range protectedTags {
		if pt = strings.TrimSpace(pt); pt != "" {
			protected[pt] = true
		}
	}
	toRemove := SelectImagesToPrune(lines, keepCount, protected)
	var removed []string
	for _, tag := range toRemove {
		if _, err := cmdutil.RunCaptured(ctx, "docker", "rmi", tag); err == nil {
			removed = append(removed, tag)
		}
	}
	return removed, nil
}

// ImageDigest returns the immutable content-addressed SHA-256 digest ID for a local Docker image tag.
func (m *Manager) ImageDigest(ctx context.Context, imageTag string) string {
	if !m.caps.DockerAvailable || strings.TrimSpace(imageTag) == "" {
		return ""
	}
	out, err := exec.CommandContext(ctx, "docker", "image", "inspect", "--format", "{{.Id}}", imageTag).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
