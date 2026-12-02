package main

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ghif/internal/config"
	"github.com/mojtaba-arvin/ghif/internal/database"
	"github.com/mojtaba-arvin/ghif/internal/httpapi"
	"github.com/mojtaba-arvin/ghif/internal/httpserver"
	"github.com/mojtaba-arvin/ghif/internal/identity"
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

	var dbPool *pgxpool.Pool
	if cfg.DatabaseConfigured() {
		dbPool, err = database.Open(ctx, cfg.DatabaseURL)
		if err != nil {
			logger.Error("database initialization failed", "error", err)
			os.Exit(1)
		}
		defer dbPool.Close()
		if err = database.MigrateUp(ctx, dbPool); err != nil {
			logger.Error("database migration failed", "error", err)
			os.Exit(1)
		}
		readiness.AddCheck(dbPool.Ping)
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

	var identityRoutes http.Handler
	if cfg.AuthEnabled {
		tokenManager, tokenErr := identity.NewTokenManager(ed25519.PrivateKey(cfg.AccessTokenPrivateKey), cfg.AccessTokenKeyID, cfg.AuthIssuer, cfg.AuthAudience)
		if tokenErr != nil {
			logger.Error("identity token configuration failed", "error", tokenErr)
			os.Exit(2)
		}
		delivery, deliveryErr := identity.NewKavenegarDelivery(cfg.KavenegarAPIKey, cfg.KavenegarTemplate)
		if deliveryErr != nil {
			logger.Error("identity delivery configuration failed", "error", deliveryErr)
			os.Exit(2)
		}
		identityService, serviceErr := identity.NewService(
			identity.NewRepository(dbPool), delivery, tokenManager, cfg.OTPPepper, cfg.RefreshTokenPepper,
		)
		if serviceErr != nil {
			logger.Error("identity service initialization failed", "error", serviceErr)
			os.Exit(2)
		}
		identityRoutes = identity.NewHTTPHandler(identityService)
		logger.Info("identity api enabled")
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
	err = httpserver.Serve(signalCtx, listener, httpapi.NewHandler(readiness, identityRoutes), cfg.ShutdownTimeout, func() {
		readiness.SetReady(false)
	}, logger)
	if err != nil && !errors.Is(err, context.Canceled) {
		logger.Error("ghif api stopped with error", "error", err)
		os.Exit(1)
	}
}
