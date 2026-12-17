package api

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// With no key configured the updater falls back to the checksum only, so an
// unsigned build still updates. That is the documented default.
func TestVerifyUpdateSignatureNoKey(t *testing.T) {
	old := MinisignPublicKey
	MinisignPublicKey = ""
	defer func() { MinisignPublicKey = old }()

	dir := t.TempDir()
	file := filepath.Join(dir, "x.exe")
	_ = os.WriteFile(file, []byte("x"), 0o644)
	if err := verifyUpdateSignature(context.Background(), githubRelease{}, file, "x.exe"); err != nil {
		t.Fatalf("no key configured should skip verification, got %v", err)
	}
}

// Once a key is configured, a release without a signature is refused: the
// attacker's move is precisely to ship an unsigned installer.
func TestVerifyUpdateSignatureRequiresSignature(t *testing.T) {
	old := MinisignPublicKey
	MinisignPublicKey = "untrusted comment: k\nRWSgbZb9+WZbMWlgtG/21G+z9MLVBbwqSgcd6ygnkJhdTraoTz8zAsRR\n"
	defer func() { MinisignPublicKey = old }()

	dir := t.TempDir()
	file := filepath.Join(dir, "x.exe")
	_ = os.WriteFile(file, []byte("x"), 0o644)
	err := verifyUpdateSignature(context.Background(), githubRelease{}, file, "x.exe")
	if err == nil {
		t.Fatal("an unsigned release must be refused when a key is configured")
	}
	if !containsAll(err.Error(), "minisig") {
		t.Fatalf("the error should name the missing signature, got %v", err)
	}
}

func containsAll(s string, parts ...string) bool {
	for _, p := range parts {
		if !containsFold(s, p) {
			return false
		}
	}
	return true
}

func containsFold(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexFold(s, sub) >= 0)
}

func indexFold(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if equalFold(s[i:i+len(sub)], sub) {
			return i
		}
	}
	return -1
}

func equalFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		ca, cb := a[i], b[i]
		if 'A' <= ca && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if 'A' <= cb && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}
