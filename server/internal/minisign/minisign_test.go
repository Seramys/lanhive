package minisign

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"

	"golang.org/x/crypto/blake2b"
)

// makeKey builds a public key and a signer in the minisign encoding, so the
// tests exercise the real parse path rather than an internal shortcut.
func makeKey(t *testing.T) (PublicKey, ed25519.PrivateKey, [8]byte) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var id [8]byte
	if _, err := rand.Read(id[:]); err != nil {
		t.Fatal(err)
	}
	raw := append(append([]byte("Ed"), id[:]...), pub...)
	text := "untrusted comment: minisign public key TEST\n" + base64.StdEncoding.EncodeToString(raw) + "\n"
	pk, err := ParsePublicKey(text)
	if err != nil {
		t.Fatalf("parse key: %v", err)
	}
	return pk, priv, id
}

// sign produces a .minisig text in the pre-hashed ("ED") format minisign uses
// for files.
func sign(t *testing.T, priv ed25519.PrivateKey, id [8]byte, data []byte) string {
	t.Helper()
	h := blake2b.Sum512(data)
	sig := ed25519.Sign(priv, h[:])
	trusted := "timestamp:1700000000"
	global := ed25519.Sign(priv, append(append([]byte(nil), sig...), []byte(trusted)...))

	raw := append(append([]byte("ED"), id[:]...), sig...)
	return strings.Join([]string{
		"untrusted comment: signature from minisign secret key",
		base64.StdEncoding.EncodeToString(raw),
		"trusted comment: " + trusted,
		base64.StdEncoding.EncodeToString(global),
		"",
	}, "\n")
}

func TestVerifyAcceptsGenuineSignature(t *testing.T) {
	pk, priv, id := makeKey(t)
	data := []byte("installer bytes")
	sig, err := ParseSignature(sign(t, priv, id, data))
	if err != nil {
		t.Fatalf("parse signature: %v", err)
	}
	if err := pk.Verify(data, sig); err != nil {
		t.Fatalf("a genuine signature must verify: %v", err)
	}
}

func TestVerifyRejectsTamperedData(t *testing.T) {
	pk, priv, id := makeKey(t)
	original := []byte("installer bytes")
	sig, _ := ParseSignature(sign(t, priv, id, original))

	tampered := []byte("installer bytes with a backdoor")
	if err := pk.Verify(tampered, sig); err == nil {
		t.Fatal("tampered data must not verify")
	}
}

func TestVerifyRejectsOtherKey(t *testing.T) {
	_, priv, id := makeKey(t)
	otherPK, _, _ := makeKey(t)
	sig, _ := ParseSignature(sign(t, priv, id, []byte("x")))
	if err := otherPK.Verify([]byte("x"), sig); err != ErrKeyMismatch {
		t.Fatalf("a signature from another key must be rejected, got %v", err)
	}
}

func TestVerifyRejectsTamperedTrustedComment(t *testing.T) {
	pk, priv, id := makeKey(t)
	data := []byte("x")
	text := sign(t, priv, id, data)
	// Swap the trusted comment but keep the signature: the global signature
	// covers the comment, so this must fail.
	text = strings.Replace(text, "timestamp:1700000000", "timestamp:9999999999", 1)
	sig, err := ParseSignature(text)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := pk.Verify(data, sig); err == nil {
		t.Fatal("a tampered trusted comment must be rejected")
	}
}

func TestParseRejectsGarbage(t *testing.T) {
	if _, err := ParsePublicKey("not a key"); err == nil {
		t.Fatal("garbage public key should fail")
	}
	if _, err := ParseSignature("untrusted comment: x\n!!!"); err == nil {
		t.Fatal("garbage signature should fail")
	}
}

func TestRawSignatureAlgorithm(t *testing.T) {
	pk, priv, id := makeKey(t)
	data := []byte("raw signed")
	sigBytes := ed25519.Sign(priv, data)
	raw := append(append([]byte("Ed"), id[:]...), sigBytes...)
	text := "untrusted comment: sig\n" + base64.StdEncoding.EncodeToString(raw) + "\n"
	sig, err := ParseSignature(text)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := pk.Verify(data, sig); err != nil {
		t.Fatalf("raw Ed25519 signature should verify: %v", err)
	}
}
