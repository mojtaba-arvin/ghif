package identity

import (
	"crypto/ed25519"
	"crypto/rand"
	"strings"
	"testing"
)

func TestAccessTokenValidation(t *testing.T) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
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
	tampered := signed[:len(signed)-1] + strings.Repeat("A", 1)
	if _, err = manager.Parse(tampered); err == nil {
		t.Fatal("tampered token must be rejected")
	}
	_ = public
}
