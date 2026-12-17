package api

import (
	"os"
	"testing"

	"github.com/seramys/lanhive/server/internal/minisign"
)

// Verifies the real build artifacts against the embedded key. This is the exact
// path the updater takes, run against the files this build produced.
func TestRealArtifactsVerifyWithEmbeddedKey(t *testing.T) {
	pk, err := minisign.ParsePublicKey("untrusted comment: k\n" + MinisignPublicKey + "\n")
	if err != nil {
		t.Fatalf("embedded key is not valid: %v", err)
	}
	for _, base := range []string{"../..//bin/Lanhive-Setup.exe", "../../bin/Lanhive.exe"} {
		file := base
		if _, err := os.Stat(file); err != nil {
			t.Skipf("%s not built", file)
		}
		if err := pk.VerifyFile(file, file+".minisig"); err != nil {
			t.Fatalf("%s does not verify: %v", file, err)
		}
		t.Logf("verified %s", file)
	}
}

// A single flipped byte must be rejected.
func TestTamperedArtifactFails(t *testing.T) {
	src := "../../bin/Lanhive-Setup.exe"
	if _, err := os.Stat(src); err != nil {
		t.Skip("not built")
	}
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	// Flip a byte in the middle, far from any header.
	mid := len(data) / 2
	data[mid] ^= 0xff
	tmp := t.TempDir() + "/tampered.exe"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		t.Fatal(err)
	}
	pk, err := minisign.ParsePublicKey("untrusted comment: k\n" + MinisignPublicKey + "\n")
	if err != nil {
		t.Fatal(err)
	}
	if err := pk.VerifyFile(tmp, src+".minisig"); err == nil {
		t.Fatal("a tampered installer must not verify")
	} else {
		t.Logf("correctly rejected: %v", err)
	}
}
