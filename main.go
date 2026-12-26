// Command cf-best-ip serves the testing dashboard and subscription endpoints.
package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // embed zoneinfo so TZ=Asia/Shanghai works even without system tzdata

	"cf-best-ip/internal/jobs"
	"cf-best-ip/internal/server"
	"cf-best-ip/internal/store"
)

//go:embed web
var webAssets embed.FS

func main() {
	addr := flag.String("addr", envOr("CFBEST_ADDR", ":"+envOr("WEB_PORT", "17878")), "HTTP listen address")
	dataDir := flag.String("data", envOr("CFBEST_DATA", "/data"), "data directory")
	flag.Parse()

	st, err := store.Open(*dataDir)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	jm := jobs.New(st)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	jm.Start(ctx)

	srv := &http.Server{
		Addr:              *addr,
		Handler:           server.New(st, jm, server.WebFS{Root: webAssets, Prefix: "web"}).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	log.Printf("cf-best-ip listening on %s (data: %s)", *addr, *dataDir)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("serve: %v", err)
	}
	jm.Stop()
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
