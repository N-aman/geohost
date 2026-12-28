package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"time"

	"github.com/creack/pty"
	"github.com/gorilla/websocket"

	"geohost/internal/cmdutil"
	"geohost/internal/db"
)

var wsUpgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	CheckOrigin: func(r *http.Request) bool {
		// SECURITY: Strictly allow ONLY exact control-plane host origin (NEVER *.geohost.site)
		// to block Cross-Site WebSocket Hijacking (CSWSH) from untrusted tenant subdomains.
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		if origin == "" {
			return false
		}
		u, err := url.Parse(origin)
		if err != nil {
			return false
		}
		if u.Scheme != "https" && u.Scheme != "http" {
			return false
		}
		host := strings.ToLower(strings.TrimSpace(u.Host))
		reqHost := strings.ToLower(strings.TrimSpace(r.Host))
		return host == reqHost
	},
}

type wsControlMsg struct {
	Type string `json:"type"`
	Cols uint16 `json:"cols"`
	Rows uint16 `json:"rows"`
}

// handleWorkspacePTY upgrades GET /api/v1/projects/{id}/workspace/ws into a real
// bidirectional interactive PTY attached to an ephemeral, isolated gVisor (runsc)
// container mounting the project's workspace read-only.
func handleWorkspacePTY(deps APIv1Deps, w http.ResponseWriter, r *http.Request, uid int64, p *db.ProjectDetail, wsDir string) {
	if !deps.Runtime.Capabilities().DockerAvailable {
		WriteJSONError(w, http.StatusServiceUnavailable, "gVisor sandbox runtime unavailable")
		return
	}
	conn, err := wsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		slog.Warn("ws_term upgrade failed", "project_id", p.ID, "err", err)
		return
	}
	defer conn.Close()

	rtName := deps.Runtime.Capabilities().ActiveRuntime
	cname := fmt.Sprintf("gh-pty-%d-%d", p.ID, time.Now().UnixNano()%1000000)

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Minute)
	defer cancel()

	cmd := exec.CommandContext(ctx, "docker",
		"run", "--rm", "-it",
		"--name", cname,
		"--runtime="+rtName,
		"--network=none",
		"--read-only",
		"--tmpfs", "/tmp:size=64m,noexec,nosuid",
		"--cap-drop=ALL",
		"--security-opt", "no-new-privileges:true",
		"--memory=192m",
		"--cpus=0.5",
		"--pids-limit=64",
		"-e", "TERM=xterm-256color",
		"-e", "PS1=geohost:\\w\\$ ",
		"-v", wsDir+":/workspace:ro",
		"-w", "/workspace",
		"node:20-alpine",
		"sh",
	)

	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 24, Cols: 90})
	if err != nil {
		_ = conn.WriteMessage(websocket.TextMessage, []byte("\r\n\x1b[31mFailed starting gVisor PTY: "+err.Error()+"\x1b[0m\r\n"))
		return
	}
	defer func() {
		_ = ptmx.Close()
		cancel()
		go func(name string) {
			kctx, kcancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer kcancel()
			_, _ = cmdutil.RunCaptured(kctx, "docker", "rm", "-f", name)
		}(cname)
	}()

	deps.DB.RecordAuditLog(&p.ID, "workspace.pty_opened", &uid, "runtime="+rtName)
	_ = conn.WriteMessage(websocket.TextMessage, []byte(fmt.Sprintf("\x1b[33m● Connected to isolated gVisor (%s) PTY · --network=none · --read-only /workspace · 15m TTL\x1b[0m\r\n", rtName)))

	// PTY -> WebSocket
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 4096)
		for {
			n, rErr := ptmx.Read(buf)
			if n > 0 {
				if wErr := conn.WriteMessage(websocket.BinaryMessage, buf[:n]); wErr != nil {
					return
				}
			}
			if rErr != nil {
				return
			}
		}
	}()

	// WebSocket -> PTY (raw bytes or JSON resize control frames)
	conn.SetReadLimit(64 * 1024)
	for {
		msgType, data, rErr := conn.ReadMessage()
		if rErr != nil {
			break
		}
		if msgType == websocket.TextMessage && len(data) > 0 && data[0] == '{' {
			var ctl wsControlMsg
			if json.Unmarshal(data, &ctl) == nil && ctl.Type == "resize" && ctl.Cols > 0 && ctl.Rows > 0 {
				_ = pty.Setsize(ptmx, &pty.Winsize{Rows: ctl.Rows, Cols: ctl.Cols})
				continue
			}
		}
		if _, wErr := ptmx.Write(data); wErr != nil {
			break
		}
	}

	cancel()
	<-done
}
