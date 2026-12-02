package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/mojtaba-arvin/ghif/internal/config"
	"github.com/mojtaba-arvin/ghif/internal/httpapi"
	"github.com/mojtaba-arvin/ghif/internal/httpserver"
	"github.com/mojtaba-arvin/ghif/internal/observability"
)

func main() {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "configuration error:", err)
		os.Exit(2)
	}

	logger := observability.NewLogger(os.Stderr, cfg.LogLevel)
	listener, err := net.Listen("tcp", cfg.HTTPAddr)
	if err != nil {
		logger.Error("http listener failed", "error", err)
		os.Exit(1)
	}

	readiness := httpapi.NewReadiness()
	readiness.SetReady(true)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	logger.Info("ghif api starting", "address", listener.Addr().String())
	err = httpserver.Serve(ctx, listener, httpapi.NewHandler(readiness), cfg.ShutdownTimeout, func() {
		readiness.SetReady(false)
	}, logger)
	if err != nil && !errors.Is(err, context.Canceled) {
		logger.Error("ghif api stopped with error", "error", err)
		os.Exit(1)
	}
}
