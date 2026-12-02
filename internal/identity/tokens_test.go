package identity

import (
	"crypto/ed25519"
	"crypto/rand"
	"bytes"
	"strings"
	"testing"
)

func TestAccessTokenValidation(t *testing.T) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(public, private.Public().(ed25519.PublicKey)) {
		t.Fatal("generated public key does not match private key")
	}
	manager, err := NewTokenManager(private, "key-1", "ghif-test", "ghif-api")
	if err != nil {
		t.Fatal(err)
	}
	signed, _, err := manager.Issue("user-1", "session-1")
	if err != nil {
		t.Fatal(err)
	}
	claims, err := manager.Parse(signed)
	if err != nil {
		t.Fatal(err)
	}
	if claims.Subject != "user-1" || claims.SessionID != "session-1" {
		t.Fatalf("unexpected claims: %+v", claims)
	}
	wrongAudience, err := NewTokenManager(private, "key-1", "ghif-test", "other-api")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = wrongAudience.Parse(signed); err == nil {
		t.Fatal("wrong audience must be rejected")
	}
	signatureStart := strings.LastIndex(signed, ".") + 1
	signature := []byte(signed[signatureStart:])
	if signature[0] == 'A' {
		signature[0] = 'B'
	} else {
		signature[0] = 'A'
	}
	tampered := signed[:signatureStart] + string(signature)
	if _, err = manager.Parse(tampered); err == nil {
		t.Fatal("tampered token must be rejected")
	}
}


func TestTokenManagerRejectsInconsistentPrivateKey(t *testing.T) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	private[len(private)-1] ^= 0xff
	if _, err = NewTokenManager(private, "key-1", "ghif-test", "ghif-api"); err == nil {
		t.Fatal("inconsistent ed25519 private key must be rejected")
	}
}
