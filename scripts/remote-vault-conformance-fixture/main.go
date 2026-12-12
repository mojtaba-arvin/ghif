package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ghif/internal/identity"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "remote-vault conformance fixture failed:", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	databaseURL := os.Getenv("GHIF_DATABASE_URL")
	issuer := os.Getenv("GHIF_AUTH_ISSUER")
	audience := os.Getenv("GHIF_AUTH_AUDIENCE")
	envPath := os.Getenv("GITHUB_ENV")
	if databaseURL == "" || issuer == "" || audience == "" || envPath == "" {
		return fmt.Errorf("required database, issuer, audience, or GitHub Actions environment is missing")
	}
	managers, activeKeyID, previousKeyID, err := loadTokenManagers(issuer, audience)
	if err != nil {
		return fmt.Errorf("access-token key set could not be initialized: %w", err)
	}
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return fmt.Errorf("database pool could not be initialized")
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		return fmt.Errorf("database is not ready")
	}

	fixtures := []struct {
		name     string
		platform string
		envKey   string
	}{
		{name: "kotlin-a", platform: "android", envKey: "REMOTE_VAULT_TOKEN_A_KOTLIN"},
		{name: "kotlin-b", platform: "android", envKey: "REMOTE_VAULT_TOKEN_B_KOTLIN"},
		{name: "swift-a", platform: "ios", envKey: "REMOTE_VAULT_TOKEN_A_SWIFT"},
		{name: "swift-b", platform: "ios", envKey: "REMOTE_VAULT_TOKEN_B_SWIFT"},
	}
	envFile, err := os.OpenFile(envPath, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("GitHub Actions environment file could not be opened")
	}
	defer envFile.Close()

	for index, fixture := range fixtures {
		keyID := activeKeyID
		if previousKeyID != "" && index%2 == 0 {
			keyID = previousKeyID
		}
		manager := managers[keyID]
		userID, err := randomUUID()
		if err != nil {
			return err
		}
		deviceID, err := randomUUID()
		if err != nil {
			return err
		}
		sessionID, err := randomUUID()
		if err != nil {
			return err
		}
		familyID, err := randomUUID()
		if err != nil {
			return err
		}
		refreshHash := make([]byte, 32)
		if _, err := rand.Read(refreshHash); err != nil {
			return fmt.Errorf("session fixture entropy unavailable")
		}
		phone := fmt.Sprintf("+1555123%06d", index+1)
		clientDeviceID := "live-conformance-" + fixture.name

		tx, err := pool.Begin(ctx)
		if err != nil {
			return fmt.Errorf("fixture transaction could not start")
		}
		rollback := func() { _ = tx.Rollback(ctx) }
		if _, err = tx.Exec(ctx, "INSERT INTO users (id,phone_e164) VALUES ($1,$2)", userID, phone); err != nil {
			rollback()
			return fmt.Errorf("fixture user could not be created")
		}
		if _, err = tx.Exec(ctx, "INSERT INTO devices (id,user_id,client_device_id,display_name,platform) VALUES ($1,$2,$3,$4,$5)",
			deviceID, userID, clientDeviceID, "Disposable contract fixture", fixture.platform); err != nil {
			rollback()
			return fmt.Errorf("fixture device could not be created")
		}
		expiresAt := time.Now().UTC().Add(20 * time.Minute)
		if _, err = tx.Exec(ctx, "INSERT INTO sessions (id,user_id,device_id,family_id,refresh_token_hash,expires_at) VALUES ($1,$2,$3,$4,$5,$6)",
			sessionID, userID, deviceID, familyID, refreshHash, expiresAt); err != nil {
			rollback()
			return fmt.Errorf("fixture session could not be created")
		}
		token, _, err := manager.Issue(userID, sessionID)
		if err != nil {
			rollback()
			return fmt.Errorf("fixture access token could not be issued")
		}
		if err = tx.Commit(ctx); err != nil {
			return fmt.Errorf("fixture transaction could not be committed")
		}
		if fixture.name == "kotlin-b" || fixture.name == "swift-b" {
			if err := seedProviderPendingReference(ctx, pool, userID, deviceID); err != nil {
				return err
			}
		}
		fmt.Fprintf(os.Stdout, "::add-mask::%s\n", token)
		if _, err = fmt.Fprintf(envFile, "%s=%s\n", fixture.envKey, token); err != nil {
			return fmt.Errorf("fixture token could not be exported")
		}
	}
	fmt.Fprintln(os.Stdout, "created four disposable, isolated live-conformance identities")
	return nil
}

func seedProviderPendingReference(ctx context.Context, pool *pgxpool.Pool, userID, deviceID string) error {
	recordingID, err := randomUUID()
	if err != nil {
		return err
	}
	jobID, err := randomUUID()
	if err != nil {
		return err
	}
	providerSessionID, err := randomUUID()
	if err != nil {
		return err
	}
	if _, err = pool.Exec(ctx, `INSERT INTO recordings(id,user_id,device_id,status,deleted_at)
		VALUES($1,$2,$3,'deleted',now())`, recordingID, userID, deviceID); err != nil {
		return fmt.Errorf("provider-pending recording fixture could not be created")
	}
	if _, err = pool.Exec(ctx, `INSERT INTO processing_jobs(
		id,recording_id,workflow_version,provider,state,attempts,max_attempts,next_attempt_at,idempotency_key,provider_session_id
	) VALUES($1,$2,'conformance-v1','voxpipe','cancelled',1,3,now(),$3,$4)`,
		jobID, recordingID, "remote-vault-conformance-provider-"+jobID, providerSessionID); err != nil {
		return fmt.Errorf("provider-pending processing fixture could not be created")
	}
	return nil
}


func loadTokenManagers(issuer, audience string) (map[string]*identity.TokenManager, string, string, error) {
	keySetRaw := strings.TrimSpace(os.Getenv("GHIF_AUTH_ACCESS_TOKEN_KEYS"))
	activeKeyID := strings.TrimSpace(os.Getenv("GHIF_AUTH_ACCESS_TOKEN_ACTIVE_KEY_ID"))
	legacyKeyRaw := strings.TrimSpace(os.Getenv("GHIF_AUTH_ACCESS_TOKEN_PRIVATE_KEY"))
	legacyKeyID := strings.TrimSpace(os.Getenv("GHIF_AUTH_ACCESS_TOKEN_KEY_ID"))
	if keySetRaw == "" {
		if activeKeyID != "" || legacyKeyRaw == "" || legacyKeyID == "" {
			return nil, "", "", fmt.Errorf("complete access token key-set or legacy single-key settings are required")
		}
		keyBytes, err := base64.StdEncoding.DecodeString(legacyKeyRaw)
		if err != nil {
			return nil, "", "", fmt.Errorf("legacy access token key is not base64")
		}
		privateKey, err := decodeEd25519PrivateKey(keyBytes)
		if err != nil {
			return nil, "", "", err
		}
		manager, err := identity.NewTokenManager(privateKey, legacyKeyID, issuer, audience)
		if err != nil {
			return nil, "", "", err
		}
		return map[string]*identity.TokenManager{legacyKeyID: manager}, legacyKeyID, "", nil
	}
	if activeKeyID == "" || legacyKeyRaw != "" || legacyKeyID != "" {
		return nil, "", "", fmt.Errorf("key-set and active key ID must be configured without legacy settings")
	}
	entries := strings.Split(keySetRaw, ";")
	if len(entries) == 0 || len(entries) > 4 {
		return nil, "", "", fmt.Errorf("access token key set must contain one to four keys")
	}
	privateKeys := make(map[string]ed25519.PrivateKey, len(entries))
	for _, entry := range entries {
		keyID, encoded, ok := strings.Cut(strings.TrimSpace(entry), ":")
		if !ok || keyID == "" {
			return nil, "", "", fmt.Errorf("invalid access token key-set entry")
		}
		if _, exists := privateKeys[keyID]; exists {
			return nil, "", "", fmt.Errorf("duplicate access token key ID")
		}
		keyBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
		if err != nil {
			return nil, "", "", fmt.Errorf("access token key is not base64")
		}
		privateKey, err := decodeEd25519PrivateKey(keyBytes)
		if err != nil {
			return nil, "", "", err
		}
		privateKeys[keyID] = privateKey
	}
	if _, ok := privateKeys[activeKeyID]; !ok {
		return nil, "", "", fmt.Errorf("active key ID is not in the configured key set")
	}
	keyIDs := make([]string, 0, len(privateKeys))
	for keyID := range privateKeys {
		keyIDs = append(keyIDs, keyID)
	}
	sort.Strings(keyIDs)
	managers := make(map[string]*identity.TokenManager, len(privateKeys))
	previousKeyID := ""
	for _, keyID := range keyIDs {
		manager, err := identity.NewTokenManagerWithKeySet(privateKeys, keyID, issuer, audience)
		if err != nil {
			return nil, "", "", err
		}
		managers[keyID] = manager
		if keyID != activeKeyID && previousKeyID == "" {
			previousKeyID = keyID
		}
	}
	return managers, activeKeyID, previousKeyID, nil
}

func decodeEd25519PrivateKey(value []byte) (ed25519.PrivateKey, error) {
	switch len(value) {
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(value), nil
	case ed25519.PrivateKeySize:
		return ed25519.PrivateKey(value), nil
	default:
		return nil, fmt.Errorf("access token key must be a 32-byte seed or 64-byte Ed25519 private key")
	}
}

func randomUUID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", fmt.Errorf("fixture identifier entropy unavailable")
	}
	value[6] = (value[6] & 0x0f) | 0x40
	value[8] = (value[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		value[0:4], value[4:6], value[6:8], value[8:10], value[10:16]), nil
}
