package recordings

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestMetadataCursorRejectsImplausibleFutureIssuedAt(t *testing.T) {
	metadataService, _, first, _, ctx, _ := newMetadataIntegration(t)
	duration := int64(100)
	if _, _, err := metadataService.Create(ctx, first.userID, first.deviceID, "cursor-future-issued-at",
		MetadataCreateRequest{DurationMS: &duration}); err != nil {
		t.Fatal(err)
	}
	page, err := metadataService.List(ctx, first.userID, "", 1)
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("create cursor source page: page=%+v err=%v", page, err)
	}

	now := time.Now().UTC()
	cursor := metadataCursor{
		UserID: first.userID, CreatedAt: page.Items[0].CreatedAt, RecordingID: page.Items[0].ID,
		Limit: 1, FilterHash: metadataCursorFilterHash(1),
		IssuedAt: now.Add(time.Minute), ExpiresAt: now.Add(2 * time.Minute),
	}
	plaintext, err := json.Marshal(cursor)
	if err != nil {
		t.Fatal(err)
	}
	key := metadataService.cursorKeys[metadataService.cursorActiveKeyID]
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	aad := []byte("ghif.remote-vault.cursor.v1:" + metadataService.cursorActiveKeyID)
	sealed := aead.Seal(nonce, nonce, plaintext, aad)
	value := "v1." + metadataService.cursorActiveKeyID + "." + base64.RawURLEncoding.EncodeToString(sealed)

	if _, err = metadataService.decodeMetadataCursor(first.userID, value, 1); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("cursor issued one minute in the future returned %v, want ErrInvalidInput", err)
	}
}
