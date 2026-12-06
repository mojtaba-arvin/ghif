package tombstones

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVerifyDoesNotChangeRegisterPermissions(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "tombstones.jsonl")
	if _, err := Append(path, Event{
		EventID: strings.Repeat("1", 64), EventType: "account_deleted",
		AccountRef: strings.Repeat("a", 64),
	}, privateKey); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(path, publicKey); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if before.Mode().Perm() != after.Mode().Perm() {
		t.Fatalf("read-only verification changed register permissions from %o to %o",
			before.Mode().Perm(), after.Mode().Perm())
	}
}
