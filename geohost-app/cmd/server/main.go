package main

import (
	"context"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"geohost/internal/config"
)

func main() {
	logLevel := new(slog.LevelVar)
	logLevel.Set(slog.LevelInfo)
	if strings.EqualFold(os.Getenv("GEOHOST_LOG_LEVEL"), "debug") {
		logLevel.Set(slog.LevelDebug)
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: logLevel})))

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config error: %v", err)
	}

	app, err := NewApp(cfg, logLevel)
	if err != nil {
		log.Fatalf("%v", err)
	}
	defer app.Close()

	reaperCtx, cancelReaper := context.WithCancel(context.Background())
	defer cancelReaper()
	app.StartBackground(reaperCtx)

	rc := app.Runtime.Capabilities()
	slog.Info("geohost listening",
		"addr", cfg.ListenAddr,
		"upload_mb", cfg.MaxUploadBytes/(1024*1024),
		"extracted_mb", cfg.MaxExtractedBytes/(1024*1024),
		"docker", rc.DockerAvailable,
		"runtime", rc.ActiveRuntime,
		"github_oauth", app.GitHub.Configured(),
	)

	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           app.Handler,
		ReadHeaderTimeout: 10 * time.Second,
	}
	edgeSrv := &http.Server{
		Addr:              "127.0.0.1:8081",
		Handler:           app.EdgeProxy,
		ReadHeaderTimeout: 15 * time.Second,
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		slog.Info("dynamic edge proxy listening", "addr", "127.0.0.1:8081")
		if err := edgeSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("edge proxy error: %v", err)
		}
	}()

	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("server error: %v", err)
		}
	}()

	<-stop
	slog.Info("geohost shutting down gracefully", "timeout_s", 20)
	cancelReaper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_ = edgeSrv.Shutdown(ctx)
	_ = srv.Shutdown(ctx)
	slog.Info("geohost shutdown complete")
}

func readDiskFreePct(dir string) float64 {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil || st.Blocks == 0 {
		return -1
	}
	return float64(st.Bavail) * 100.0 / float64(st.Blocks)
}
