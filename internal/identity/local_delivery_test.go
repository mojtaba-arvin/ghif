package identity

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalFileOTPDeliveryWritesOnlySingleUseCodeWithPrivatePermissions(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "otp.json")
	delivery, err := NewLocalFileOTPDelivery(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = delivery.Send(context.Background(), "+15555550100", "123456"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("OTP file permissions = %04o, want 0600", info.Mode().Perm())
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "{\"code\":\"123456\"}\n" || strings.Contains(string(content), "+15555550100") {
		t.Fatalf("local OTP file contains unexpected content: %q", content)
	}
	if err = delivery.Send(context.Background(), "+15555550100", "654321"); err != nil {
		t.Fatal(err)
	}
	content, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "{\"code\":\"654321\"}\n" {
		t.Fatalf("OTP replacement was not atomic/single-entry: %q", content)
	}
}

func TestLocalFileOTPDeliveryRejectsInsecureDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	delivery, err := NewLocalFileOTPDelivery(filepath.Join(dir, "otp.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err = delivery.Send(context.Background(), "+15555550100", "123456"); err == nil {
		t.Fatal("local OTP delivery must reject a group/world-accessible directory")
	}
}

func TestLocalFileOTPDeliveryRejectsInvalidCodeAndCancelledContext(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	delivery, err := NewLocalFileOTPDelivery(filepath.Join(dir, "otp.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err = delivery.Send(context.Background(), "+15555550100", "12345x"); err == nil {
		t.Fatal("invalid OTP format must be rejected")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err = delivery.Send(ctx, "+15555550100", "123456"); err == nil {
		t.Fatal("cancelled OTP delivery must be rejected")
	}
	if _, err = os.Stat(filepath.Join(dir, "otp.json")); !os.IsNotExist(err) {
		t.Fatal("invalid or cancelled delivery must not create an OTP file")
	}
}
