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
	"github.com/mojtaba-arvin/ghif/internal/mediadelivery"
	"github.com/mojtaba-arvin/ghif/internal/objectstore"
	"github.com/mojtaba-arvin/ghif/internal/observability"
	"github.com/mojtaba-arvin/ghif/internal/processing"
	"github.com/mojtaba-arvin/ghif/internal/pushtokens"
	"github.com/mojtaba-arvin/ghif/internal/recordings"
	"github.com/mojtaba-arvin/ghif/internal/telemetry"
	"github.com/mojtaba-arvin/ghif/internal/tombstones"
)

func main() {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "configuration error:", err)
		os.Exit(2)
	}

	if len(os.Args) == 2 && os.Args[1] == "local-otp-read" {
		if cfg.RuntimeMode != "local" || cfg.OTPProvider != "local" || cfg.LocalOTPFile != "/run/ghif-dev/otp.json" {
			fmt.Fprintln(os.Stderr, "local OTP reader is available only in the explicitly local runtime")
			os.Exit(2)
		}
		code, readErr := identity.ReadLocalOTPCode(cfg.LocalOTPFile)
		if readErr != nil {
			fmt.Fprintln(os.Stderr, "local OTP challenge is unavailable or invalid")
			os.Exit(1)
		}
		fmt.Fprintln(os.Stdout, code)
		return
	}

	if cfg.RestoreReconciliationRequired {
		if _, verifyErr := tombstones.VerifyRestoreReceipt(
			cfg.RestoreTombstoneRegisterPath, cfg.TombstoneReceiptPath,
			ed25519.PublicKey(cfg.TombstonePublicKey), cfg.RestoreIdentifierHMACKey, cfg.RestoreBackupID,
		); verifyErr != nil {
			fmt.Fprintln(os.Stderr, "restore reconciliation verification failed; API and workers remain stopped:", verifyErr)
			os.Exit(2)
		}
	}
	logger := observability.NewLogger(os.Stderr, cfg.LogLevel)
	var deletionTombstoneWriter *tombstones.Writer
	if cfg.TombstoneRegisterPath != "" {
		deletionTombstoneWriter, err = tombstones.NewWriter(
			cfg.TombstoneRegisterPath, cfg.TombstoneSigningPrivateKey, cfg.TombstoneIdentifierHMACKey,
		)
		if err != nil {
			logger.Error("deletion tombstone writer initialization failed", "error", err)
			os.Exit(2)
		}
		logger.Info("independent deletion tombstone register configured")
	}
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

	var storage objectstore.Store
	var storageCheck func(context.Context) error
	if cfg.StorageConfigured() {
		store, storeErr := objectstore.NewMinIO(ctx, objectstore.MinIOConfig{
			Endpoint: cfg.S3Endpoint, AccessKey: cfg.S3AccessKey, SecretKey: cfg.S3SecretKey,
			Bucket: cfg.S3Bucket, Region: cfg.S3Region, UseSSL: cfg.S3UseSSL,
		})
		if storeErr != nil {
			logger.Error("object storage initialization failed", "error", storeErr)
			os.Exit(1)
		}
		storage = store
		storageCheck = store.Check
		readiness.AddCheck(storageCheck)
		logger.Info("object storage dependency configured", "bucket", cfg.S3Bucket)
	}

	var applicationRoutes http.Handler
	var recordingService *recordings.Service
	var telemetryRepository *telemetry.Repository
	var identityService *identity.Service
	var jwksResolver *identity.JWKSResolver
	if cfg.AuthEnabled {
		var tokenManager *identity.TokenManager
		var tokenErr error
		if cfg.AuthJWKSURL != "" {
			var resolverErr error
			jwksResolver, resolverErr = identity.NewJWKSResolver(identity.JWKSConfig{
				Issuer: cfg.AuthIssuer, URL: cfg.AuthJWKSURL,
				CacheTTL: cfg.AuthJWKSCacheTTL, MaxStale: cfg.AuthJWKSMaxStale,
				FetchTimeout: cfg.AuthJWKSFetchTimeout, RefreshCooldown: cfg.AuthJWKSRefreshCooldown,
				MaxResponseBytes: cfg.AuthJWKSMaxResponseBytes,
			})
			if resolverErr != nil {
				logger.Error("trusted JWKS configuration failed", "error", resolverErr)
				os.Exit(2)
			}
			tokenManager, tokenErr = identity.NewTokenManagerWithJWKSResolver(
				cfg.AccessTokenPrivateKey, cfg.AccessTokenKeyID, cfg.AccessTokenVerifyPublicKeys,
				cfg.AuthIssuer, cfg.AuthAudience, jwksResolver,
			)
		} else {
			tokenManager, tokenErr = identity.NewTokenManagerWithKeySet(
				cfg.AccessTokenPrivateKey, cfg.AccessTokenKeyID, cfg.AccessTokenVerifyPublicKeys,
				cfg.AuthIssuer, cfg.AuthAudience,
			)
		}
		if tokenErr != nil {
			logger.Error("identity token configuration failed", "error", tokenErr)
			os.Exit(2)
		}
		if jwksResolver != nil {
			readiness.AddCheck(tokenManager.CheckTrustedKeySet)
		}
		var delivery identity.OTPDelivery
		var deliveryErr error
		switch cfg.OTPProvider {
		case "kavenegar":
			delivery, deliveryErr = identity.NewKavenegarDelivery(cfg.KavenegarAPIKey, cfg.KavenegarTemplate)
		case "local":
			delivery, deliveryErr = identity.NewLocalFileOTPDelivery(cfg.LocalOTPFile)
		default:
			deliveryErr = identity.ErrDeliveryUnavailable
		}
		if deliveryErr != nil {
			logger.Error("identity delivery configuration failed", "error", deliveryErr)
			os.Exit(2)
		}
		identityRepository := identity.NewRepository(dbPool)
		identityRepository.SetLogger(logger)
		if deletionTombstoneWriter != nil {
			identityRepository.SetAccountDeletionTombstoneWriter(deletionTombstoneWriter)
		}
		var serviceErr error
		if cfg.RemoteVaultAPIEnabled {
			identityService, serviceErr = identity.NewServiceWithRemoteVaultReceiptKeySet(
				identityRepository, delivery, tokenManager, cfg.OTPPepper, cfg.RefreshTokenPepper,
				cfg.RemoteVaultReceiptActiveKeyID, cfg.RemoteVaultReceiptKeys,
			)
		} else {
			identityService, serviceErr = identity.NewService(
				identityRepository, delivery, tokenManager, cfg.OTPPepper, cfg.RefreshTokenPepper,
			)
		}
		if serviceErr != nil {
			logger.Error("identity service initialization failed", "error", serviceErr)
			os.Exit(2)
		}
		identityService.SetLogger(logger)
		if storage != nil {
			recordingService, serviceErr = recordings.NewService(dbPool, storage, recordings.Limits{
				MaxBytes: cfg.RecordingMaxBytes, MaxStagedBytesPerUser: cfg.RecordingMaxStagedBytesPerUser,
				PartBytes: cfg.RecordingPartBytes, MaxParts: cfg.RecordingMaxParts,
				SessionTTL: cfg.RecordingSessionTTL, Retention: cfg.RecordingRetention, MaxDuration: cfg.RecordingMaxDuration,
			})
			if serviceErr != nil {
				logger.Error("recording service initialization failed", "error", serviceErr)
				os.Exit(2)
			}
		}
		v1Routes := http.NewServeMux()
		identityRoutes := identity.NewHTTPHandler(identityService)
		v1Routes.Handle("/.well-known/jwks.json", identityRoutes)
		v1Routes.Handle("/v1/auth/", identityRoutes)
		v1Routes.Handle("/v1/devices", identityRoutes)
		v1Routes.Handle("/v1/devices/", identityRoutes)
		v1Routes.Handle("/v1/account", identityRoutes)
		v1Routes.Handle("/v1/account/", identityRoutes)
		if cfg.PushTokenAPIEnabled {
			pushRepository := pushtokens.NewRepository(dbPool)
			pushService, pushErr := pushtokens.NewService(pushRepository, cfg.PushTokenEncryptionKey)
			if pushErr != nil {
				logger.Error("push token service initialization failed", "error", pushErr)
				os.Exit(2)
			}
			v1Routes.Handle("/v1/push-tokens", pushtokens.NewHTTPHandler(pushService, identityService.RequireAuth))
			v1Routes.Handle("/v1/push-tokens/", pushtokens.NewHTTPHandler(pushService, identityService.RequireAuth))
			logger.Info("optional mobile push-token lifecycle API enabled")
		}
		if cfg.MobileTelemetryEnabled {
			initializedTelemetryRepository, telemetryErr := telemetry.NewRepository(dbPool)
			if telemetryErr != nil {
				logger.Error("mobile telemetry repository initialization failed", "error", telemetryErr)
				os.Exit(2)
			}
			telemetryRepository = initializedTelemetryRepository
			v1Routes.Handle("GET /v1/telemetry/kpis", telemetry.NewKPIHTTPHandler(telemetryRepository, cfg.TelemetryOperatorKey))
			v1Routes.Handle("/v1/telemetry/", telemetry.NewHTTPHandler(telemetryRepository, identityService))
			logger.Info("optional mobile telemetry ingestion and operator KPI reporting enabled")
		}
		if cfg.RemoteVaultAPIEnabled {
			sessionProjection := identity.NewRemoteVaultVersionHandler(identity.NewRemoteVaultProjectionHandler(identityService))
			v1Routes.Handle("/remote-vault/", http.StripPrefix("/remote-vault", sessionProjection))
			metadataService, metadataErr := recordings.NewMetadataServiceWithCursorKeys(dbPool, cfg.RecordingMaxDuration, cfg.RemoteVaultCursorActiveKeyID, cfg.RemoteVaultCursorKeys)
			if metadataErr != nil {
				logger.Error("recording metadata service initialization failed", "error", metadataErr)
				os.Exit(2)
			}
			metadataProjection := recordings.NewRemoteVaultRecordingHandlerWithUploads(metadataService, recordingService, identityService)
			v1Routes.Handle("/remote-vault/v1/recordings", http.StripPrefix("/remote-vault", metadataProjection))
			v1Routes.Handle("/remote-vault/v1/recordings/", http.StripPrefix("/remote-vault", metadataProjection))
			v1Routes.Handle("/remote-vault/v1/uploads", http.StripPrefix("/remote-vault", metadataProjection))
			v1Routes.Handle("/remote-vault/v1/uploads/", http.StripPrefix("/remote-vault", metadataProjection))
			v1Routes.Handle("/remote-vault/v1/recording-deletions/", http.StripPrefix("/remote-vault", metadataProjection))
			logger.Info("Remote Vault draft projections enabled", "base_path", "/remote-vault")
		}

		if storage != nil {
			if deletionTombstoneWriter != nil {
				recordingService.SetRecordingDeletionTombstoneWriter(deletionTombstoneWriter)
			}
			recordingRoutes := recordings.NewHTTPHandler(recordingService, identityService)
			v1Routes.Handle("/v1/recordings", recordingRoutes)
			v1Routes.Handle("/v1/recordings/", recordingRoutes)
			processingRepository, repositoryErr := processing.NewRepository(dbPool)
			if repositoryErr != nil {
				logger.Error("processing status repository initialization failed", "error", repositoryErr)
				os.Exit(2)
			}
			processingRoutes := processing.NewHTTPHandler(processingRepository, identityService)
			v1Routes.Handle("GET /v1/recordings/{recordingID}/processing", processingRoutes)
			v1Routes.Handle("GET /v1/recordings/{recordingID}/processing/result", processingRoutes)
			mediaDelivery, deliveryErr := mediadelivery.NewHTTPHandler(dbPool, storage, identityService, cfg.RecordingMaxBytes)
			if deliveryErr != nil {
				logger.Error("media delivery initialization failed", "error", deliveryErr)
				os.Exit(2)
			}
			v1Routes.Handle("GET /v1/recording-media/{recordingID}", mediaDelivery)
			v1Routes.Handle("GET /v1/recording-downloads/{recordingID}", mediaDelivery)
			logger.Info("recording ingestion and media delivery APIs enabled")
		}
		applicationRoutes = v1Routes
		logger.Info("identity api enabled")
	}

	if jwksResolver != nil {
		invalidationSignals := make(chan os.Signal, 1)
		stopInvalidation := make(chan struct{})
		signal.Notify(invalidationSignals, syscall.SIGHUP)
		go func() {
			for {
				select {
				case <-stopInvalidation:
					return
				case <-invalidationSignals:
					jwksResolver.Invalidate()
					logger.Warn("trusted JWKS cache invalidated by SIGHUP; readiness requires a fresh trusted key set")
				}
			}
		}()
		defer func() {
			signal.Stop(invalidationSignals)
			close(stopInvalidation)
		}()
	}

	readiness.SetReady(true)
	listener, err := net.Listen("tcp", cfg.HTTPAddr)
	if err != nil {
		logger.Error("http listener failed", "error", err)
		os.Exit(1)
	}
	signalCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var workerDone chan struct{}
	var telemetryDone chan struct{}
	var securityRetentionDone chan struct{}
	var securityAlertsDone chan struct{}
	if cfg.RemoteVaultAPIEnabled && identityService != nil {
		securityRetentionDone = make(chan struct{})
		go func() {
			defer close(securityRetentionDone)
			if retentionErr := identityService.RunRemoteVaultSecurityRetention(signalCtx, time.Hour, logger); retentionErr != nil && !errors.Is(retentionErr, context.Canceled) {
				logger.Error("remote vault security retention worker stopped", "error", retentionErr)
			}
		}()
	}
	if cfg.RemoteVaultAPIEnabled && identityService != nil && cfg.RemoteVaultAlertWebhookURL != "" {
		alertWebhook, webhookErr := identity.NewRemoteVaultSecurityAlertWebhook(
			cfg.RemoteVaultAlertWebhookURL, cfg.RemoteVaultAlertWebhookSecret,
		)
		if webhookErr != nil {
			logger.Error("remote vault security alert webhook initialization failed", "error", webhookErr)
			os.Exit(2)
		}
		securityAlertsDone = make(chan struct{})
		go func() {
			defer close(securityAlertsDone)
			if alertErr := identityService.RunRemoteVaultSecurityAlertDelivery(signalCtx, alertWebhook, 10*time.Second, logger); alertErr != nil && !errors.Is(alertErr, context.Canceled) {
				logger.Error("remote vault security alert delivery worker stopped", "error", alertErr)
			}
		}()
		logger.Info("remote vault security alert delivery enabled")
	}
	if telemetryRepository != nil {
		telemetryDone = make(chan struct{})
		go func() {
			defer close(telemetryDone)
			if retentionErr := telemetryRepository.RunRetention(signalCtx, time.Hour); retentionErr != nil && !errors.Is(retentionErr, context.Canceled) {
				logger.Error("mobile telemetry retention worker stopped", "error", retentionErr)
			}
		}()
	}
	if recordingService != nil {
		workerDone = make(chan struct{})
		go func() {
			defer close(workerDone)
			recordingService.RunWorkers(signalCtx, logger)
		}()
	}
	logger.Info("ghif api starting", "address", listener.Addr().String())
	err = httpserver.Serve(signalCtx, listener, httpapi.NewHandler(readiness, applicationRoutes), cfg.ShutdownTimeout, func() {
		readiness.SetReady(false)
	}, logger)
	stop()
	if workerDone != nil {
		<-workerDone
	}
	if telemetryDone != nil {
		<-telemetryDone
	}
	if securityRetentionDone != nil {
		<-securityRetentionDone
	}
	if securityAlertsDone != nil {
		<-securityAlertsDone
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		logger.Error("ghif api stopped with error", "error", err)
		os.Exit(1)
	}
}
