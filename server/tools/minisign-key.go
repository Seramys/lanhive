//go:build ignore

// minisign-key generates a minisign key pair and signs release files.
//
//	go run tools/minisign-key.go gen -out lanhive
//	go run tools/minisign-key.go sign -key lanhive.key -file server/bin/Lanhive-Setup.exe
//
// "gen" writes lanhive.key (secret, keep offline) and lanhive.pub (public, commit
// or embed in the build). "sign" writes <file>.minisig next to the file, which
// is the asset the updater looks for.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/blake2b"

	"github.com/seramys/lanhive/server/internal/minisign"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	switch os.Args[1] {
	case "gen":
		gen(os.Args[2:])
	case "sign":
		sign(os.Args[2:])
	case "verify":
		verify(os.Args[2:])
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `用法:
  minisign-key gen  -out lanhive
  minisign-key sign   -key lanhive.key -file <安装包路径>
  minisign-key verify -key lanhive.pub -file <安装包路径>`)
	os.Exit(2)
}

// gen writes a key pair. The secret key file holds base64(seed||public) on one
// line, the same shape minisign uses, so the public half can be pasted into a
// build flag as-is.
func gen(args []string) {
	fs := flag.NewFlagSet("gen", flag.ExitOnError)
	out := fs.String("out", "lanhive", "output prefix")
	_ = fs.Parse(args)

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		fatal(err)
	}
	var id [8]byte
	if _, err := rand.Read(id[:]); err != nil {
		fatal(err)
	}

	pubLine := base64.StdEncoding.EncodeToString(append(append([]byte("Ed"), id[:]...), pub...))
	keyLine := base64.StdEncoding.EncodeToString(priv.Seed())

	pubFile := *out + ".pub"
	keyFile := *out + ".key"
	if err := os.WriteFile(pubFile,
		[]byte(fmt.Sprintf("untrusted comment: minisign public key %X\n%s\n", id, pubLine)), 0o644); err != nil {
		fatal(err)
	}
	if err := os.WriteFile(keyFile,
		[]byte(fmt.Sprintf("untrusted comment: minisign secret key\n%s\n", keyLine)), 0o600); err != nil {
		fatal(err)
	}

	fmt.Printf("已生成：\n  %s   （公钥，可公开；构建时嵌入）\n  %s   （私钥，务必离线保管，不要提交）\n", pubFile, keyFile)
	fmt.Printf("\n构建时嵌入公钥：\n  go build -ldflags \"-X github.com/seramys/lanhive/server/internal/api.MinisignPublicKey=%s\"\n",
		strings.ReplaceAll(pubLine, "\n", ""))
}

// sign writes <file>.minisig using the pre-hashed ("ED") algorithm, which is
// what minisign uses for files.
func sign(args []string) {
	fs := flag.NewFlagSet("sign", flag.ExitOnError)
	keyPath := fs.String("key", "", "secret key file from gen")
	filePath := fs.String("file", "", "file to sign")
	_ = fs.Parse(args)
	if *keyPath == "" || *filePath == "" {
		usage()
	}

	keyText, err := os.ReadFile(*keyPath)
	if err != nil {
		fatal(err)
	}
	var seedB64 string
	for _, l := range strings.Split(string(keyText), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "untrusted comment:") {
			continue
		}
		seedB64 = l
		break
	}
	seed, err := base64.StdEncoding.DecodeString(seedB64)
	if err != nil || len(seed) != ed25519.SeedSize {
		fatal(fmt.Errorf("私钥文件无效"))
	}
	priv := ed25519.NewKeyFromSeed(seed)
	pub := priv.Public().(ed25519.PublicKey)

	// The key id is in the .pub file; read it so signatures match the key.
	id, err := keyIDFromPub(strings.TrimSuffix(*keyPath, filepath.Ext(*keyPath)) + ".pub")
	if err != nil {
		fatal(err)
	}

	data, err := os.ReadFile(*filePath)
	if err != nil {
		fatal(err)
	}
	h := blake2b.Sum512(data)
	sig := ed25519.Sign(priv, h[:])
	trusted := fmt.Sprintf("file:%s", filepath.Base(*filePath))
	global := ed25519.Sign(priv, append(append([]byte(nil), sig...), []byte(trusted)...))

	raw := append(append([]byte("ED"), id[:]...), sig...)
	text := strings.Join([]string{
		"untrusted comment: signature from minisign secret key",
		base64.StdEncoding.EncodeToString(raw),
		"trusted comment: " + trusted,
		base64.StdEncoding.EncodeToString(global),
		"",
	}, "\n")

	out := *filePath + ".minisig"
	if err := os.WriteFile(out, []byte(text), 0o644); err != nil {
		fatal(err)
	}
	fmt.Printf("已签名：%s\n（公钥指纹 %X，与构建时嵌入的公钥一致）\n", out, id)
	_ = pub
}

// keyIDFromPub reads the 8-byte key id from a public key file.
func keyIDFromPub(path string) ([8]byte, error) {
	var id [8]byte
	b, err := os.ReadFile(path)
	if err != nil {
		return id, err
	}
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "untrusted comment:") {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(l)
		if err != nil || len(raw) != 42 {
			return id, fmt.Errorf("公钥文件无效")
		}
		copy(id[:], raw[2:10])
		return id, nil
	}
	return id, fmt.Errorf("公钥文件里没有密钥")
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "错误:", err)
	os.Exit(1)
}

// verify checks a signed file against a public key, so a release can be
// confirmed before it is uploaded rather than after a user fails to install it.
func verify(args []string) {
	fs := flag.NewFlagSet("verify", flag.ExitOnError)
	pubPath := fs.String("key", "", "public key file")
	filePath := fs.String("file", "", "file to verify")
	_ = fs.Parse(args)
	if *pubPath == "" || *filePath == "" {
		usage()
	}
	pubText, err := os.ReadFile(*pubPath)
	if err != nil {
		fatal(err)
	}
	data, err := os.ReadFile(*filePath)
	if err != nil {
		fatal(err)
	}
	sigText, err := os.ReadFile(*filePath + ".minisig")
	if err != nil {
		fatal(err)
	}
	pk, err := minisign.ParsePublicKey(string(pubText))
	if err != nil {
		fatal(err)
	}
	sig, err := minisign.ParseSignature(string(sigText))
	if err != nil {
		fatal(err)
	}
	if err := pk.Verify(data, sig); err != nil {
		fatal(err)
	}
	fmt.Printf("签名有效：%s（公钥指纹 %X）\n", filepath.Base(*filePath), pk.KeyID)
}
