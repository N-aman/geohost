// Command geohost-cli is the official CLI for deploying static and dynamic
// sites, managing encrypted env vars, checking circuit breakers, and opening
// ngrok-style local reverse tunnels on GeoHost (using GEOHOST_TOKEN).
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(1)
	}
	host := strings.TrimRight(os.Getenv("GEOHOST_URL"), "/")
	if host == "" {
		host = "https://geohost.site"
	}
	token := strings.TrimSpace(os.Getenv("GEOHOST_TOKEN"))

	switch os.Args[1] {
	case "deploy":
		deployCmd(host, token, os.Args[2:])
	case "list":
		listCmd(host, token)
	case "logs":
		logsCmd(host, token, os.Args[2:])
	case "rollback":
		rollbackCmd(host, token, os.Args[2:])
	case "env":
		envCmd(host, token, os.Args[2:])
	case "breaker":
		breakerCmd(host, token, os.Args[2:])
	case "stack":
		stackCmd(host, token, os.Args[2:])
	case "tunnel":
		tunnelCmd(host, token, os.Args[2:])
	default:
		usage()
		os.Exit(1)
	}
}

func usage() {
	fmt.Println(`GeoHost CLI v4.0
Environment:
  GEOHOST_URL    API endpoint (default: https://geohost.site)
  GEOHOST_TOKEN  Scoped API token (gh_live_...)

Commands:
  deploy <dir> --subdomain <name> [--type static|dynamic] [--private]
  list
  logs <deployment_id>
  rollback <project_id> <deployment_id>
  env list <project_id> | env set <project_id> <KEY=VAL> | env rm <project_id> <KEY>
  breaker status <project_id> | breaker reset <project_id>
  stack list <project_id>
  tunnel <local_port> --subdomain <name>`)
}

func deployCmd(host, token string, args []string) {
	requireToken(token)
	fs := flag.NewFlagSet("deploy", flag.ExitOnError)
	subdomain := fs.String("subdomain", "", "target subdomain (required)")
	projType := fs.String("type", "static", "project type: static or dynamic")
	private := fs.Bool("private", false, "hide site from public Explore gallery")
	// Go's flag.FlagSet stops parsing at the first positional arg, so move flags
	// ahead of positional args to honor the documented `deploy <dir> --subdomain <name>` syntax.
	var flagArgs, posArgs []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			flagArgs = append(flagArgs, a)
			if (a == "--subdomain" || a == "-subdomain" || a == "--type" || a == "-type") && i+1 < len(args) {
				i++
				flagArgs = append(flagArgs, args[i])
			}
		} else {
			posArgs = append(posArgs, a)
		}
	}
	_ = fs.Parse(flagArgs)

	dir := "."
	if len(posArgs) > 0 {
		dir = posArgs[0]
	}
	if *subdomain == "" {
		fatal("--subdomain is required")
	}

	fmt.Printf("Packing %s...\n", dir)
	archiveBytes, err := packTarGz(dir)
	if err != nil {
		fatal("pack failed: %v", err)
	}

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("subdomain", *subdomain)
	_ = mw.WriteField("project_type", *projType)
	if *private {
		_ = mw.WriteField("is_public", "0")
	} else {
		_ = mw.WriteField("is_public", "1")
	}
	fw, err := mw.CreateFormFile("file", "bundle.tar.gz")
	if err != nil {
		fatal("multipart error: %v", err)
	}
	_, _ = fw.Write(archiveBytes)
	_ = mw.Close()

	req, _ := http.NewRequest(http.MethodPost, host+"/api/v1/deploy/archive", &body)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", mw.FormDataContentType())

	resp, err := (&http.Client{Timeout: 2 * time.Minute}).Do(req)
	if err != nil {
		fatal("upload failed: %v", err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	fmt.Printf("HTTP %d\n%s\n", resp.StatusCode, string(out))
	if resp.StatusCode >= 400 {
		os.Exit(1)
	}
}

func listCmd(host, token string) {
	requireToken(token)
	data := doJSON(http.MethodGet, host+"/api/v1/projects", token, "")
	var items []map[string]any
	_ = json.Unmarshal(data, &items)
	for _, p := range items {
		fmt.Printf("#%-4v %-22v %-8v %-10v source=%v\n", p["id"], p["subdomain"], p["project_type"], p["status"], p["source_type"])
	}
}

func logsCmd(host, token string, args []string) {
	requireToken(token)
	if len(args) < 1 {
		fatal("usage: logs <deployment_id>")
	}
	data := doJSON(http.MethodGet, host+"/api/v1/deployments/"+args[0]+"/logs", token, "")
	var payload struct {
		Status string `json:"status"`
		Logs   string `json:"logs"`
		Error  string `json:"error_message"`
	}
	_ = json.Unmarshal(data, &payload)
	fmt.Printf("Status: %s\n", payload.Status)
	if payload.Error != "" {
		fmt.Printf("Error: %s\n", payload.Error)
	}
	fmt.Print(payload.Logs)
}

func rollbackCmd(host, token string, args []string) {
	requireToken(token)
	if len(args) < 2 {
		fatal("usage: rollback <project_id> <deployment_id>")
	}
	out := doJSON(http.MethodPost, host+"/api/v1/projects/"+args[0]+"/rollback", token, fmt.Sprintf(`{"deployment_id":%s}`, args[1]))
	fmt.Println(string(out))
}

func envCmd(host, token string, args []string) {
	requireToken(token)
	if len(args) < 2 {
		fatal("usage: env list|set|rm <project_id> [KEY=VAL|KEY]")
	}
	switch args[0] {
	case "list":
		fmt.Println(string(doJSON(http.MethodGet, host+"/api/v1/projects/"+args[1]+"/env", token, "")))
	case "set":
		if len(args) < 3 || !strings.Contains(args[2], "=") {
			fatal("usage: env set <project_id> KEY=VALUE")
		}
		kv := strings.SplitN(args[2], "=", 2)
		body, _ := json.Marshal(map[string]any{"key": kv[0], "value": kv[1], "is_secret": true})
		fmt.Println(string(doJSON(http.MethodPost, host+"/api/v1/projects/"+args[1]+"/env", token, string(body))))
	case "rm":
		if len(args) < 3 {
			fatal("usage: env rm <project_id> KEY")
		}
		fmt.Println(string(doJSON(http.MethodDelete, host+"/api/v1/projects/"+args[1]+"/env/"+args[2], token, "")))
	default:
		fatal("unknown env subcommand: %s", args[0])
	}
}

func breakerCmd(host, token string, args []string) {
	requireToken(token)
	if len(args) < 2 {
		fatal("usage: breaker status|reset <project_id>")
	}
	switch args[0] {
	case "status":
		fmt.Println(string(doJSON(http.MethodGet, host+"/api/v1/projects/"+args[1]+"/systems", token, "")))
	case "reset":
		fmt.Println(string(doJSON(http.MethodPost, host+"/api/v1/projects/"+args[1]+"/breaker/reset", token, "{}")))
	default:
		fatal("unknown breaker subcommand: %s", args[0])
	}
}

func stackCmd(host, token string, args []string) {
	requireToken(token)
	if len(args) < 2 || args[0] != "list" {
		fatal("usage: stack list <project_id>")
	}
	fmt.Println(string(doJSON(http.MethodGet, host+"/api/v1/projects/"+args[1]+"/services", token, "")))
}

func tunnelCmd(host, token string, args []string) {
	requireToken(token)
	fs := flag.NewFlagSet("tunnel", flag.ExitOnError)
	subdomain := fs.String("subdomain", "", "tunnel subdomain (required)")
	_ = fs.Parse(args)
	if fs.NArg() < 1 || *subdomain == "" {
		fatal("usage: geohost tunnel <local_port> --subdomain <name>")
	}
	localPort := fs.Arg(0)
	localBase := "http://127.0.0.1:" + localPort
	fmt.Printf("Opening reverse tunnel: https://%s.geohost.site -> %s (Ctrl+C to close)\n", *subdomain, localBase)

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-stop
		req, _ := http.NewRequest(http.MethodDelete, host+"/api/v1/tunnel/close?subdomain="+*subdomain, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		_, _ = (&http.Client{Timeout: 5 * time.Second}).Do(req)
		fmt.Println("\nTunnel closed.")
		os.Exit(0)
	}()

	pollClient := &http.Client{Timeout: 35 * time.Second}
	localClient := &http.Client{Timeout: 25 * time.Second}

	for {
		req, _ := http.NewRequest(http.MethodGet, host+"/api/v1/tunnel/poll?subdomain="+*subdomain, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := pollClient.Do(req)
		if err != nil {
			time.Sleep(1 * time.Second)
			continue
		}
		if resp.StatusCode == http.StatusNoContent {
			_ = resp.Body.Close()
			continue
		}
		if resp.StatusCode >= 400 {
			b, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			fatal("tunnel error (%d): %s", resp.StatusCode, strings.TrimSpace(string(b)))
		}
		var treq struct {
			ID      string              `json:"id"`
			Method  string              `json:"method"`
			Path    string              `json:"path"`
			Headers map[string][]string `json:"headers"`
			BodyB64 string              `json:"body_b64"`
		}
		err = json.NewDecoder(resp.Body).Decode(&treq)
		_ = resp.Body.Close()
		if err != nil {
			continue
		}

		go func() {
			var bodyBytes []byte
			if treq.BodyB64 != "" {
				bodyBytes, _ = base64.StdEncoding.DecodeString(treq.BodyB64)
			}
			lreq, err := http.NewRequest(treq.Method, localBase+treq.Path, bytes.NewReader(bodyBytes))
			if err != nil {
				return
			}
			for k, vals := range treq.Headers {
				for _, v := range vals {
					lreq.Header.Add(k, v)
				}
			}
			lresp, err := localClient.Do(lreq)
			status := 502
			outHdrs := map[string][]string{}
			var outBody []byte
			if err == nil {
				status = lresp.StatusCode
				outHdrs = lresp.Header
				outBody, _ = io.ReadAll(io.LimitReader(lresp.Body, 4<<20))
				_ = lresp.Body.Close()
			} else {
				outBody = []byte("local upstream error: " + err.Error())
			}
			fmt.Printf("  %s %s -> %d\n", treq.Method, treq.Path, status)
			payload, _ := json.Marshal(map[string]any{
				"id":       treq.ID,
				"status":   status,
				"headers":  outHdrs,
				"body_b64": base64.StdEncoding.EncodeToString(outBody),
			})
			preq, _ := http.NewRequest(http.MethodPost, host+"/api/v1/tunnel/respond?subdomain="+*subdomain, bytes.NewReader(payload))
			preq.Header.Set("Authorization", "Bearer "+token)
			preq.Header.Set("Content-Type", "application/json")
			pr, err := localClient.Do(preq)
			if err == nil {
				_ = pr.Body.Close()
			}
		}()
	}
}

func doJSON(method, urlStr, token, body string) []byte {
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req, _ := http.NewRequest(method, urlStr, rdr)
	req.Header.Set("Authorization", "Bearer "+token)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		fatal("request failed: %v", err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		fatal("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(out)))
	}
	return out
}

func requireToken(token string) {
	if token == "" {
		fatal("GEOHOST_TOKEN must be set (create one at /settings)")
	}
}

func packTarGz(root string) ([]byte, error) {
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		base := info.Name()
		if info.IsDir() && (base == ".git" || base == "node_modules" || base == ".venv" || base == "__pycache__") {
			return filepath.SkipDir
		}
		if info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		if strings.HasPrefix(strings.ToLower(base), ".env") && base != ".env.example" {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		hdr := &tar.Header{Name: filepath.ToSlash(rel), Mode: 0o644, Size: info.Size()}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(tw, f)
		closeErr := f.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	})
	if err != nil {
		return nil, err
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "error: "+format+"\n", args...)
	os.Exit(1)
}
