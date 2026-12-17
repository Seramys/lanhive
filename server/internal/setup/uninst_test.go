package setup

import (
	"os"
	"path/filepath"
	"testing"
)

// RemoveInstallDir must delete the whole folder, including nested files and the
// uninstaller itself. A running exe cannot be deleted but can be renamed, which
// is what makes this possible in-process.
func TestRemoveInstallDirDeletesEverything(t *testing.T) {
	dir := t.TempDir()
	// Give it the shape of a real install: an app, an uninstaller and a
	// nested models folder.
	if err := os.MkdirAll(filepath.Join(dir, "models", "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"Lanhive.exe", "uninstall.exe", "extra.dll", "models/a.gguf", "models/nested/b.gguf"} {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(f)), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if err := RemoveInstallDir(dir); err != nil {
		t.Fatalf("RemoveInstallDir: %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		leftovers, _ := os.ReadDir(dir)
		var names []string
		for _, e := range leftovers {
			names = append(names, e.Name())
		}
		t.Fatalf("directory should be gone, still has %v", names)
	}
}

// A directory that does not look like ours is refused: a wrong path must not
// take out a user's disk.
func TestRemoveInstallDirRefusesForeignDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "important.txt"), []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := RemoveInstallDir(dir); err == nil {
		t.Fatal("a folder with no Lanhive files in it must be refused")
	}
	if _, err := os.Stat(filepath.Join(dir, "important.txt")); err != nil {
		t.Fatal("the refused directory must be left untouched")
	}
}
