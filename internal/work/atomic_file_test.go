package work

import (
	"os"
	"testing"
)

func TestAtomicWriteCleansFailedRename(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.Mkdir("target", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeRootFileAtomic(root, "target", []byte("private"), 0o600); err == nil {
		t.Fatal("rename over directory succeeded")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 || !entries[0].IsDir() {
		t.Fatalf("unexpected files after failed rename: %v, %v", entries, err)
	}
}
