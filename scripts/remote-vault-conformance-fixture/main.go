package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"os"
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
	activeKeyID := strings.TrimSpace(os.Getenv("GHIF_AUTH_ACCESS_TOKEN_KEY_ID"))
	activePrivateRaw := strings.TrimSpace(os.Getenv("GHIF_AUTH_ACCESS_TOKEN_PRIVATE_KEY"))
	verifyKeySetRaw := strings.TrimSpace(os.Getenv("GHIF_AUTH_ACCESS_TOKEN_VERIFY_KEYS"))
	previousKeyID := strings.TrimSpace(os.Getenv("GHIF_CONFORMANCE_PREVIOUS_ACCESS_TOKEN_KEY_ID"))
	previousPrivatePath := strings.TrimSpace(os.Getenv("GHIF_CONFORMANCE_PREVIOUS_ACCESS_TOKEN_PRIVATE_KEY_FILE"))
	if activeKeyID == "" || activePrivateRaw == "" || verifyKeySetRaw == "" {
		return nil, "", "", fmt.Errorf("active signing key and public verification key set are required")
	}
	activeBytes, err := base64.StdEncoding.DecodeString(activePrivateRaw)
	if err != nil {
		return nil, "", "", fmt.Errorf("active access token private key is not base64")
	}
	activePrivate, err := decodeEd25519PrivateKey(activeBytes)
	if err != nil {
		return nil, "", "", err
	}
	verifyPublicKeys, err := parseAccessTokenPublicKeySet(verifyKeySetRaw)
	if err != nil {
		return nil, "", "", err
	}
	activeManager, err := identity.NewTokenManagerWithKeySet(activePrivate, activeKeyID, verifyPublicKeys, issuer, audience)
	if err != nil {
		return nil, "", "", err
	}
	managers := map[string]*identity.TokenManager{activeKeyID: activeManager}
	if previousKeyID == "" && previousPrivatePath == "" {
		return managers, activeKeyID, "", nil
	}
	if previousKeyID == "" || previousPrivatePath == "" || previousKeyID == activeKeyID {
		return nil, "", "", fmt.Errorf("previous fixture key ID and private-key file must be configured separately from the active signer")
	}
	previousEncoded, err := os.ReadFile(previousPrivatePath)
	if err != nil {
		return nil, "", "", fmt.Errorf("previous fixture private key file could not be read")
	}
	previousBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(previousEncoded)))
	if err != nil {
		return nil, "", "", fmt.Errorf("previous fixture private key is not base64")
	}
	previousPrivate, err := decodeEd25519PrivateKey(previousBytes)
	if err != nil {
		return nil, "", "", err
	}
	previousManager, err := identity.NewTokenManagerWithKeySet(previousPrivate, previousKeyID, verifyPublicKeys, issuer, audience)
	if err != nil {
		return nil, "", "", err
	}
	managers[previousKeyID] = previousManager
	return managers, activeKeyID, previousKeyID, nil
}

func parseAccessTokenPublicKeySet(value string) (map[string]ed25519.PublicKey, error) {
	entries := strings.Split(value, ";")
	if len(entries) == 0 || len(entries) > 4 {
		return nil, fmt.Errorf("access token public verification key set must contain one to four keys")
	}
	keys := make(map[string]ed25519.PublicKey, len(entries))
	for _, entry := range entries {
		keyID, encoded, ok := strings.Cut(strings.TrimSpace(entry), ":")
		if !ok || keyID == "" || len(keyID) > 32 {
			return nil, fmt.Errorf("invalid access token public verification key entry")
		}
		if _, exists := keys[keyID]; exists {
			return nil, fmt.Errorf("duplicate access token public key ID")
		}
		keyBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
		if err != nil || len(keyBytes) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("access token public key must be base64-encoded 32-byte Ed25519 data")
		}
		keys[keyID] = append(ed25519.PublicKey(nil), keyBytes...)
	}
	return keys, nil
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
