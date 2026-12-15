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
	"sync"
	"syscall"
	"time"

	"github.com/mojtaba-arvin/ghif/internal/config"
	"github.com/mojtaba-arvin/ghif/internal/database"
	"github.com/mojtaba-arvin/ghif/internal/objectstore"
	"github.com/mojtaba-arvin/ghif/internal/observability"
	"github.com/mojtaba-arvin/ghif/internal/processing"
	"github.com/mojtaba-arvin/ghif/internal/tombstones"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "ghif worker stopped:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}

	if cfg.RestoreReconciliationRequired {
		if _, verifyErr := tombstones.VerifyRestoreReceipt(
			cfg.RestoreTombstoneRegisterPath, cfg.TombstoneReceiptPath,
			ed25519.PublicKey(cfg.TombstonePublicKey), cfg.RestoreIdentifierHMACKey, cfg.RestoreBackupID,
		); verifyErr != nil {
			return fmt.Errorf("restore reconciliation verification failed; processing worker remains stopped: %w", verifyErr)
		}
	}
	if !cfg.ProcessingEnabled {
		return errors.New("processing worker is disabled; set GHIF_PROCESSING_ENABLED=true with owner-managed VoxPipe credentials")
	}
	logger := observability.NewLogger(os.Stderr, cfg.LogLevel)
	startupCtx, startupCancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer startupCancel()

	pool, err := database.Open(startupCtx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("open processing database: %w", err)
	}
	defer pool.Close()
	if err = database.MigrateUp(startupCtx, pool); err != nil {
		return fmt.Errorf("apply database migrations: %w", err)
	}

	store, err := objectstore.NewMinIO(startupCtx, objectstore.MinIOConfig{
		Endpoint: cfg.S3Endpoint, AccessKey: cfg.S3AccessKey, SecretKey: cfg.S3SecretKey,
		Bucket: cfg.S3Bucket, Region: cfg.S3Region, UseSSL: cfg.S3UseSSL,
	})
	if err != nil {
		return fmt.Errorf("initialize object storage: %w", err)
	}
	repository, err := processing.NewRepository(pool)
	if err != nil {
		return fmt.Errorf("initialize processing repository: %w", err)
	}
	source, err := processing.NewVerifiedMediaSource(pool, store, cfg.RecordingMaxBytes)
	if err != nil {
		return fmt.Errorf("initialize verified media source: %w", err)
	}
	var tokenSource processing.BearerTokenSource
	bearerToken := ""
	if cfg.VoxPipeLocalMode {
		bearerToken = cfg.VoxPipeBearerToken
	} else {
		tokenSource, err = processing.NewOIDCTokenSource(processing.OIDCTokenConfig{
			TokenURL: cfg.VoxPipeTokenURL, ClientID: cfg.VoxPipeClientID, ClientSecret: cfg.VoxPipeClientSecret,
			Issuer: cfg.VoxPipeIssuer, Audience: cfg.VoxPipeAudience, TenantID: cfg.VoxPipeTenantID,
			Scope: cfg.VoxPipeScope, RequestTimeout: cfg.VoxPipeTokenTimeout,
		})
		if err != nil {
			return fmt.Errorf("initialize VoxPipe service authentication: %w", err)
		}
	}
	provider, err := processing.NewVoxPipeClient(processing.VoxPipeConfig{
		BaseURL: cfg.VoxPipeBaseURL, TokenSource: tokenSource, BearerToken: bearerToken,
		AllowInsecureHTTP: cfg.VoxPipeLocalMode,
		RequestTimeout:    cfg.VoxPipeRequestTimeout, MaxResponseBytes: cfg.VoxPipeMaxResponseBytes,
	})
	if err != nil {
		return fmt.Errorf("initialize VoxPipe client: %w", err)
	}
	worker, err := processing.NewWorker(repository, provider, source, processing.WorkerConfig{
		LeaseDuration: cfg.ProcessingLeaseDuration,
		PollInterval:  cfg.ProcessingPollInterval,
		Retry: processing.RetryPolicy{
			BaseDelay: cfg.ProcessingRetryBaseDelay,
			MaxDelay:  cfg.ProcessingRetryMaxDelay,
		},
	})
	if err != nil {
		return fmt.Errorf("initialize processing worker: %w", err)
	}
	erasureWorker, err := processing.NewErasureWorker(repository, provider, processing.ErasureWorkerConfig{
		LeaseDuration: cfg.ProcessingLeaseDuration,
		PollInterval:  cfg.ProcessingPollInterval,
		Retry: processing.RetryPolicy{
			BaseDelay: cfg.ProcessingRetryBaseDelay,
			MaxDelay:  cfg.ProcessingRetryMaxDelay,
		},
	})
	if err != nil {
		return fmt.Errorf("initialize provider erasure worker: %w", err)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		checkCtx, checkCancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer checkCancel()
		if err := pool.Ping(checkCtx); err != nil {
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
		if err := store.Check(checkCtx); err != nil {
			http.Error(w, "object storage unavailable", http.StatusServiceUnavailable)
			return
		}
		if err := provider.Check(checkCtx); err != nil {
			http.Error(w, "processing provider unavailable", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ready\n"))
	})
	server := &http.Server{
		Addr: cfg.WorkerHTTPAddr, Handler: mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	listener, err := net.Listen("tcp", cfg.WorkerHTTPAddr)
	if err != nil {
		return fmt.Errorf("listen for worker health checks: %w", err)
	}
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- server.Serve(listener)
	}()

	var workers sync.WaitGroup
	for i := 0; i < cfg.ProcessingConcurrency; i++ {
		workers.Add(1)
		go func(workerID int) {
			defer workers.Done()
			runWorkerLoop(ctx, worker, provider, cfg.ProcessingPollInterval, workerID, logger)
		}(i + 1)
	}
	workers.Add(1)
	go func() {
		defer workers.Done()
		runErasureWorkerLoop(ctx, erasureWorker, provider, cfg.ProcessingPollInterval, logger)
	}()
	logger.Info("ghif processing worker started",
		"health_address", listener.Addr().String(),
		"concurrency", cfg.ProcessingConcurrency,
		"poll_interval", cfg.ProcessingPollInterval.String(),
		"lease_duration", cfg.ProcessingLeaseDuration.String(),
	)

	select {
	case <-ctx.Done():
	case serveErrValue := <-serveErr:
		if serveErrValue != nil && !errors.Is(serveErrValue, http.ErrServerClosed) {
			logger.Error("worker health server stopped", "error", serveErrValue)
		}
		cancel()
	}
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer shutdownCancel()
	if err = server.Shutdown(shutdownCtx); err != nil {
		_ = server.Close()
		logger.Error("worker health server shutdown failed", "error", err)
	}
	workers.Wait()
	logger.Info("ghif processing worker stopped")
	return nil
}

type providerHealthChecker interface {
	Check(context.Context) error
}

type processingWorker interface {
	RunOnce(context.Context) error
}

func runWorkerLoop(ctx context.Context, worker processingWorker, provider providerHealthChecker, pollInterval time.Duration, workerID int, logger interface {
	Info(string, ...any)
	Error(string, ...any)
}) {
	for {
		if err := provider.Check(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			logger.Error("processing provider is not ready", "worker", workerID, "error", err)
			timer := time.NewTimer(pollInterval)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			continue
		}
		err := worker.RunOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			continue
		}
		if !errors.Is(err, processing.ErrNoJob) {
			logger.Error("processing operation failed", "worker", workerID, "error", err)
		}
		timer := time.NewTimer(pollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func runErasureWorkerLoop(ctx context.Context, worker *processing.ErasureWorker, provider providerHealthChecker, pollInterval time.Duration, logger interface {
	Info(string, ...any)
	Error(string, ...any)
}) {
	for {
		if err := provider.Check(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			logger.Error("provider erasure service is not ready", "error", err)
		} else {
			err := worker.RunOnce(ctx)
			if ctx.Err() != nil {
				return
			}
			if err == nil {
				continue
			}
			if !errors.Is(err, processing.ErrNoErasureJob) {
				logger.Error("provider erasure operation failed", "error", err)
			}
		}
		timer := time.NewTimer(pollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
