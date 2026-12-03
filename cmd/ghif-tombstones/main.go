package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"

	"github.com/mojtaba-arvin/ghif/internal/tombstones"
)

type environment func(string) string

type verificationSummary struct {
	Verified bool           `json:"verified"`
	Sequence uint64         `json:"latest_sequence"`
	Events   int            `json:"verified_events"`
	ByType   map[string]int `json:"events_by_type"`
}

func main() {
	if err := run(os.Args[1:], os.Getenv, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "tombstone verification failed:", err)
		os.Exit(1)
	}
}

func run(args []string, getenv environment, output io.Writer) error {
	if len(args) != 1 || args[0] != "verify" {
		return errors.New("usage: ghif-tombstones verify")
	}
	path := getenv("GHIF_TOMBSTONE_REGISTER_PATH")
	if path == "" {
		return errors.New("GHIF_TOMBSTONE_REGISTER_PATH is required")
	}
	encodedKey := getenv("GHIF_TOMBSTONE_PUBLIC_KEY")
	key, err := base64.StdEncoding.DecodeString(encodedKey)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return errors.New("GHIF_TOMBSTONE_PUBLIC_KEY must be base64-encoded Ed25519 public key bytes")
	}
	events, err := tombstones.Verify(path, ed25519.PublicKey(key))
	if err != nil {
		return fmt.Errorf("verify external register: %w", err)
	}
	counts := make(map[string]int)
	for _, event := range events {
		counts[event.EventType]++
	}
	summary := verificationSummary{Verified:true, Events:len(events), ByType:counts}
	if len(events)>0 { summary.Sequence=events[len(events)-1].Sequence }
	encoder:=json.NewEncoder(output)
	encoder.SetIndent("","  ")
	if err=encoder.Encode(summary); err!=nil { return fmt.Errorf("write verification summary: %w",err) }
	return nil
}

func sortedEventTypes(counts map[string]int) []string {
	keys:=make([]string,0,len(counts))
	for key:=range counts { keys=append(keys,key) }
	sort.Strings(keys)
	return keys
}
