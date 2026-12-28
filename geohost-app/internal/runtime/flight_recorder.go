package runtime

import (
	"bufio"
	"context"
	"encoding/json"
	"log/slog"
	"os/exec"
	"strings"
	"time"
)

// DockerEvent captures a subset of `docker events --format json` for crash forensics.
type DockerEvent struct {
	Action string `json:"Action"`
	Actor  struct {
		ID         string            `json:"ID"`
		Attributes map[string]string `json:"Attributes"`
	} `json:"Actor"`
	Time int64 `json:"time"`
}

// StartFlightRecorder watches Docker lifecycle events for GeoHost-managed containers
// (oom, die, kill, destroy) and emits structured JSON forensic logs immediately.
func StartFlightRecorder(ctx context.Context, onEvent func(ev DockerEvent)) {
	go func() {
		for {
			if ctx.Err() != nil {
				return
			}
			cmd := exec.CommandContext(ctx, "docker", "events",
				"--filter", "label=geohost.project_id",
				"--filter", "event=oom",
				"--filter", "event=die",
				"--filter", "event=kill",
				"--filter", "event=destroy",
				"--format", "{{json .}}",
			)
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				select {
				case <-ctx.Done():
					return
				case <-time.After(10 * time.Second):
					continue
				}
			}
			if err := cmd.Start(); err != nil {
				select {
				case <-ctx.Done():
					return
				case <-time.After(10 * time.Second):
					continue
				}
			}
			sc := bufio.NewScanner(stdout)
			sc.Buffer(make([]byte, 0, 16*1024), 64*1024)
			for sc.Scan() {
				var ev DockerEvent
				if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
					continue
				}
				cid := ev.Actor.ID
				if len(cid) > 12 {
					cid = cid[:12]
				}
				slog.Warn("container_lifecycle_event",
					slog.String("action", ev.Action),
					slog.String("container_id", cid),
					slog.String("project_id", ev.Actor.Attributes["geohost.project_id"]),
					slog.String("exit_code", ev.Actor.Attributes["exitCode"]),
					slog.String("image", strings.TrimSpace(ev.Actor.Attributes["image"])),
				)
				if onEvent != nil {
					onEvent(ev)
				}
			}
			_ = cmd.Wait()
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}
		}
	}()
}
