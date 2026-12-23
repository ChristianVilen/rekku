// Package push sends APNs notifications when agents need attention or finish.
package push

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

const (
	keychainService = "com.christianvilen.rekku.apns"
	keychainTimeout = 5 * time.Second
)

// builtInTopic is the bundle ID of the iOS app. The build phase in
// macos/project.yml sets it with -ldflags -X.
var builtInTopic string

// ErrNotConfigured means no APNs key is stored in the macOS Keychain.
var ErrNotConfigured = errors.New("APNs key not configured in Keychain")

var acctPattern = regexp.MustCompile(`"acct"<blob>="([^"]*)"`)

// LoadFromKeychain reads the APNs .p8 signing key from the macOS Keychain and
// returns a configured Client. It returns ErrNotConfigured if the Keychain
// item does not exist.
func LoadFromKeychain(ctx context.Context) (*Client, error) {
	ctx, cancel := context.WithTimeout(ctx, keychainTimeout)
	defer cancel()

	rawKey, err := runSecurity(ctx, "find-generic-password", "-s", keychainService, "-w")
	if err != nil {
		if isKeychainNotFound(err) {
			return nil, ErrNotConfigured
		}
		return nil, fmt.Errorf("read APNs key from Keychain: %w", err)
	}
	key, err := parseP8Key(rawKey)
	if err != nil {
		return nil, fmt.Errorf("parse APNs key from Keychain: %w", err)
	}

	teamID := strings.TrimSpace(os.Getenv("REKKU_APNS_TEAM_ID"))
	keyID := strings.TrimSpace(os.Getenv("REKKU_APNS_KEY_ID"))
	if teamID == "" || keyID == "" {
		meta, err := runSecurity(ctx, "find-generic-password", "-s", keychainService)
		if err != nil {
			return nil, fmt.Errorf("read APNs metadata from Keychain: %w", err)
		}
		kTeam, kKey := parseKeychainAccount(string(meta))
		if teamID == "" {
			teamID = kTeam
		}
		if keyID == "" {
			keyID = kKey
		}
	}
	if teamID == "" || keyID == "" {
		return nil, errors.New("APNs Team ID and Key ID are required (set Keychain account to <teamID>:<keyID> or set REKKU_APNS_TEAM_ID and REKKU_APNS_KEY_ID)")
	}

	topic := strings.TrimSpace(os.Getenv("REKKU_APNS_TOPIC"))
	if topic == "" {
		topic = builtInTopic
	}
	if topic == "" {
		return nil, errors.New("APNs topic is not set (set REKKU_APNS_TOPIC to the bundle ID of the iOS app)")
	}
	return NewClient(key, keyID, teamID, topic), nil
}

func runSecurity(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "security", args...)
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	return out, nil
}

func isKeychainNotFound(err error) bool {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		// macOS security returns exit status 44 for errSecItemNotFound.
		if exitErr.ExitCode() == 44 {
			return true
		}
		if strings.Contains(string(exitErr.Stderr), "could not be found") {
			return true
		}
	}
	return false
}

func parseP8Key(raw []byte) (*ecdsa.PrivateKey, error) {
	trimmed := strings.TrimSpace(string(raw))
	block, _ := pem.Decode([]byte(trimmed))
	if block == nil {
		// macOS security -w prints hex-encoded bytes when a secret contains newlines.
		if decoded, err := hex.DecodeString(trimmed); err == nil {
			block, _ = pem.Decode(decoded)
		}
	}
	if block == nil {
		return nil, errors.New("no PEM block found")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("expected ECDSA private key, got %T", parsed)
	}
	if key.Curve != elliptic.P256() {
		return nil, fmt.Errorf("expected P-256 curve for APNs ES256, got %s", key.Curve.Params().Name)
	}
	return key, nil
}

func parseKeychainAccount(metadata string) (teamID, keyID string) {
	m := acctPattern.FindStringSubmatch(metadata)
	if len(m) < 2 {
		return "", ""
	}
	team, key, ok := strings.Cut(strings.TrimSpace(m[1]), ":")
	if !ok {
		return "", ""
	}
	return strings.TrimSpace(team), strings.TrimSpace(key)
}
