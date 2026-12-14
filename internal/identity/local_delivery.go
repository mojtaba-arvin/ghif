package identity

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
)

type LocalFileOTPDelivery struct {
	path string
}

type localOTPEnvelope struct {
	Code string `json:"code"`
}

// NewLocalFileOTPDelivery creates a local-only, single-challenge OTP sink.
// The configured path is restricted by config.Load to /run/ghif-dev/otp.json.
func NewLocalFileOTPDelivery(path string) (*LocalFileOTPDelivery, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Dir(path) == string(filepath.Separator) {
		return nil, errors.New("invalid local OTP sink path")
	}
	return &LocalFileOTPDelivery{path: path}, nil
}

func (d *LocalFileOTPDelivery) Send(ctx context.Context, destination, code string) error {
	if d == nil || d.path == "" || ctx == nil || ctx.Err() != nil ||
		!regexp.MustCompile("^[0-9]{6}$").MatchString(code) {
		return ErrDeliveryUnavailable
	}
	_ = destination // Never persist or log the destination.
	dir := filepath.Dir(d.path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return ErrDeliveryUnavailable
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0077 != 0 {
		return ErrDeliveryUnavailable
	}
	temporary, err := os.CreateTemp(dir, ".otp-*")
	if err != nil {
		return ErrDeliveryUnavailable
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err = temporary.Chmod(0600); err == nil {
		err = json.NewEncoder(temporary).Encode(localOTPEnvelope{Code: code})
	}
	if err == nil {
		err = temporary.Sync()
	}
	closeErr := temporary.Close()
	if err != nil || closeErr != nil {
		return ErrDeliveryUnavailable
	}
	if err = ctx.Err(); err != nil {
		return ErrDeliveryUnavailable
	}
	if err = os.Rename(temporaryPath, d.path); err != nil {
		return ErrDeliveryUnavailable
	}
	if err = os.Chmod(d.path, 0600); err != nil {
		_ = os.Remove(d.path)
		return ErrDeliveryUnavailable
	}
	return nil
}
