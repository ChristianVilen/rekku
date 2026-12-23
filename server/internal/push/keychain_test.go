package push

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadFromKeychainTopic(t *testing.T) {
	tests := []struct {
		name    string
		env     string
		builtIn string
		want    string // empty if the load must fail
	}{
		{name: "environment wins", env: "org.example.env", builtIn: "org.example.builtin", want: "org.example.env"},
		{name: "built-in value", builtIn: "org.example.builtin", want: "org.example.builtin"},
		{name: "neither"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeSecurityWithKey(t)
			t.Setenv("REKKU_APNS_TOPIC", tt.env)
			setBuiltInTopic(t, tt.builtIn)

			client, err := LoadFromKeychain(t.Context())
			if tt.want == "" {
				if err == nil {
					t.Fatalf("LoadFromKeychain() used topic %q, want an error", client.topic)
				}
				if errors.Is(err, ErrNotConfigured) || !strings.Contains(err.Error(), "REKKU_APNS_TOPIC") {
					t.Fatalf("LoadFromKeychain() error = %v, want one that names REKKU_APNS_TOPIC", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if client.topic != tt.want {
				t.Errorf("topic = %q, want %q", client.topic, tt.want)
			}
		})
	}
}

func TestLoadFromKeychainWithoutKey(t *testing.T) {
	fakeSecurity(t, "exit 44\n")
	t.Setenv("REKKU_APNS_TOPIC", "")
	setBuiltInTopic(t, "")

	if _, err := LoadFromKeychain(t.Context()); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("LoadFromKeychain() error = %v, want ErrNotConfigured", err)
	}
}

func setBuiltInTopic(t *testing.T, topic string) {
	t.Helper()
	old := builtInTopic
	builtInTopic = topic
	t.Cleanup(func() { builtInTopic = old })
}

func fakeSecurityWithKey(t *testing.T) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	p8 := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	fakeSecurity(t, "/bin/cat <<'EOF'\n"+string(p8)+"EOF\n")
	t.Setenv("REKKU_APNS_TEAM_ID", "TEAM")
	t.Setenv("REKKU_APNS_KEY_ID", "KEY")
}

// fakeSecurity makes a `security` program with the given shell script the only
// program on PATH, so a test never reads the real Keychain.
func fakeSecurity(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "security"), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
}
