package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/mojtaba-arvin/ghif/internal/config"
	"github.com/mojtaba-arvin/ghif/internal/database"
	"github.com/mojtaba-arvin/ghif/internal/httpapi"
	"github.com/mojtaba-arvin/ghif/internal/httpserver"
	"github.com/mojtaba-arvin/ghif/internal/objectstore"
	"github.com/mojtaba-arvin/ghif/internal/observability"
)

func main() {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "configuration error:", err)
		os.Exit(2)
	}
	logger := observability.NewLogger(os.Stderr, cfg.LogLevel)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	readiness := httpapi.NewReadiness()

	if cfg.DatabaseConfigured() {
		pool, openErr := database.Open(ctx, cfg.DatabaseURL)
		if openErr != nil {
			logger.Error("database initialization failed", "error", openErr)
			os.Exit(1)
		}
		defer pool.Close()
		if err = database.MigrateUp(ctx, pool); err != nil {
			logger.Error("database migration failed", "error", err)
			os.Exit(1)
		}
		readiness.AddCheck(pool.Ping)
		logger.Info("postgres dependency configured")
	}
	if cfg.StorageConfigured() {
		store, storeErr := objectstore.NewMinIO(ctx, objectstore.MinIOConfig{
			Endpoint: cfg.S3Endpoint, AccessKey: cfg.S3AccessKey, SecretKey: cfg.S3SecretKey,
			Bucket: cfg.S3Bucket, Region: cfg.S3Region, UseSSL: cfg.S3UseSSL,
		})
		if storeErr != nil {
			logger.Error("object storage initialization failed", "error", storeErr)
			os.Exit(1)
		}
		readiness.AddCheck(store.Check)
		logger.Info("object storage dependency configured", "bucket", cfg.S3Bucket)
	}
	readiness.SetReady(true)
	listener, err := net.Listen("tcp", cfg.HTTPAddr)
	if err != nil {
		logger.Error("http listener failed", "error", err)
		os.Exit(1)
	}
	signalCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	logger.Info("ghif api starting", "address", listener.Addr().String())
	err = httpserver.Serve(signalCtx, listener, httpapi.NewHandler(readiness), cfg.ShutdownTimeout, func() {
		readiness.SetReady(false)
	}, logger)
	if err != nil && !errors.Is(err, context.Canceled) {
		logger.Error("ghif api stopped with error", "error", err)
		os.Exit(1)
	}
}
