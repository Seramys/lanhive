// Package minisign verifies Ed25519 signatures in the minisign format.
//
// Why this exists: the updater downloads an installer from GitHub and runs it.
// A SHA-256 checked against the same release feed only proves the download was
// not corrupted in transit — an attacker who can alter the release can alter
// the checksum too. A signature with a key that never leaves the developer's
// machine is the only thing that proves the bytes came from us.
//
// The format is minisign's, so the same key and .minisig files work with the
// upstream `minisign` tool and with this verifier:
//
//	untrusted comment: signature from minisign secret key
//	RWQf...base64(signature || key id)...
//	trusted comment: timestamp:1700000000
//	...base64(global signature)...
//
// A public key file looks like:
//
//	untrusted comment: minisign public key 1234567890ABCDEF
//	RWQf...base64(algorithm || key id || public key)...
package minisign

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/crypto/blake2b"
)

// PublicKey is a parsed minisign public key.
type PublicKey struct {
	KeyID [8]byte
	Key   ed25519.PublicKey
	// Comment is the untrusted comment line, kept for diagnostics.
	Comment string
}

// Signature is a parsed .minisig file.
type Signature struct {
	// alg is "Ed" (raw) or "ED" (BLAKE2b pre-hashed), as stored in the file.
	alg       string
	KeyID     [8]byte
	Sig       []byte // 64-byte Ed25519 signature over the file
	Trusted   string // trusted comment, signed by GlobalSig
	GlobalSig []byte // 64-byte Ed25519 signature over sig||trusted
}

var (
	// ErrBadFormat means the text is not a minisign key or signature.
	ErrBadFormat = errors.New("不是有效的 minisign 格式")
	// ErrKeyMismatch means the signature was made by a different key.
	ErrKeyMismatch = errors.New("签名使用了不同的密钥（key id 不匹配）")
	// ErrInvalid means the signature does not match the data.
	ErrInvalid = errors.New("签名校验失败：文件已被篡改或不是由该密钥签发")
)

// algorithms in the first two bytes of the base64 payload.
var (
	algEd25519      = []byte("Ed")
	algEd25519Hash  = []byte("ED") // pre-hashed with BLAKE2b-512
	algPublicPrefix = []byte("Ed")
)

// ParsePublicKey reads a minisign public key (the contents of .pub).
func ParsePublicKey(text string) (PublicKey, error) {
	var pk PublicKey
	lines := nonEmptyLines(text)
	if len(lines) == 0 {
		return pk, ErrBadFormat
	}
	// The first line is an untrusted comment; the second is the key.
	idx := 0
	if strings.HasPrefix(lines[0], "untrusted comment:") {
		pk.Comment = strings.TrimSpace(strings.TrimPrefix(lines[0], "untrusted comment:"))
		idx = 1
	}
	if idx >= len(lines) {
		return pk, ErrBadFormat
	}
	raw, err := base64.StdEncoding.DecodeString(lines[idx])
	if err != nil {
		return pk, fmt.Errorf("%w: base64 解码失败", ErrBadFormat)
	}
	// 2 bytes algorithm + 8 bytes key id + 32 bytes key
	if len(raw) != 42 {
		return pk, fmt.Errorf("%w: 公钥长度 %d，应为 42", ErrBadFormat, len(raw))
	}
	if string(raw[:2]) != string(algPublicPrefix) {
		return pk, fmt.Errorf("%w: 未知公钥算法 %q", ErrBadFormat, raw[:2])
	}
	copy(pk.KeyID[:], raw[2:10])
	pk.Key = ed25519.PublicKey(append([]byte(nil), raw[10:]...))
	return pk, nil
}

// ParseSignature reads a .minisig file.
func ParseSignature(text string) (Signature, error) {
	var sig Signature
	lines := nonEmptyLines(text)
	if len(lines) < 2 {
		return sig, ErrBadFormat
	}
	idx := 0
	if strings.HasPrefix(lines[0], "untrusted comment:") {
		idx = 1
	}
	if idx >= len(lines) {
		return sig, ErrBadFormat
	}
	raw, err := base64.StdEncoding.DecodeString(lines[idx])
	if err != nil {
		return sig, fmt.Errorf("%w: base64 解码失败", ErrBadFormat)
	}
	// 2 bytes algorithm + 8 bytes key id + 64 bytes signature
	if len(raw) != 74 {
		return sig, fmt.Errorf("%w: 签名长度 %d，应为 74", ErrBadFormat, len(raw))
	}
	sig.alg = string(raw[:2])
	copy(sig.KeyID[:], raw[2:10])
	sig.Sig = append([]byte(nil), raw[10:]...)
	idx++

	// The trusted comment and its signature are optional in older files.
	if idx < len(lines) && strings.HasPrefix(lines[idx], "trusted comment:") {
		sig.Trusted = strings.TrimSpace(strings.TrimPrefix(lines[idx], "trusted comment:"))
		idx++
		if idx < len(lines) {
			if g, err := base64.StdEncoding.DecodeString(lines[idx]); err == nil && len(g) == 64 {
				sig.GlobalSig = g
			}
		}
	}
	return sig, nil
}

// Verify checks data against the signature. When the signature is the
// pre-hashed variant ("ED"), data is hashed with BLAKE2b-512 first, which is
// what minisign does for large files by default.
func (pk PublicKey) Verify(data []byte, sig Signature) error {
	if sig.KeyID != pk.KeyID {
		return ErrKeyMismatch
	}
	message := data
	switch sig.alg {
	case string(algEd25519Hash):
		h := blake2b.Sum512(data)
		message = h[:]
	case string(algEd25519):
		// raw signature over the file itself
	default:
		return fmt.Errorf("%w: 未知签名算法 %q", ErrBadFormat, sig.alg)
	}
	if !ed25519.Verify(pk.Key, message, sig.Sig) {
		return ErrInvalid
	}
	// The global signature covers the file signature and the trusted comment,
	// so a tampered timestamp is caught too.
	if len(sig.GlobalSig) > 0 {
		signed := append(append([]byte(nil), sig.Sig...), []byte(sig.Trusted)...)
		if !ed25519.Verify(pk.Key, signed, sig.GlobalSig) {
			return fmt.Errorf("%w: trusted comment 签名无效", ErrInvalid)
		}
	}
	return nil
}

// VerifyFile checks a file on disk against a .minisig file and a public key.
func (pk PublicKey) VerifyFile(path, sigPath string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	st, err := os.ReadFile(sigPath)
	if err != nil {
		return err
	}
	sig, err := ParseSignature(string(st))
	if err != nil {
		return err
	}
	return pk.Verify(data, sig)
}

// nonEmptyLines splits text into trimmed, non-empty lines.
func nonEmptyLines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(strings.TrimSuffix(l, "\r"))
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}
